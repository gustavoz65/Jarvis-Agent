package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/backup"
	"github.com/gustavoz65/jarvis-agent/internal/config"
	"github.com/gustavoz65/jarvis-agent/internal/repository/postgres"
	"github.com/gustavoz65/jarvis-agent/migrations"
)

const (
	backupSetting = "JARVIS_BACKUP_DIR"
	backupLimit   = time.Hour // of making or restoring a copy
	backupsShown  = 9
)

// backupFolder is where the copies are, also while no new ones are made.
func (w *wizard) backupFolder() string {
	if dir := w.value(backupSetting); dir != config.NoBackup && dir != "" {
		return dir
	}
	return w.env.settings.backups()
}

func (w *wizard) backupNow() (string, bool) {
	return tr("every day", "todo dia"), w.value(backupSetting) != config.NoBackup && w.backupFolder() != ""
}

func (w *wizard) testBackup(context.Context) (string, error) {
	dir := w.backupFolder()
	copies, err := backup.List(dir)
	if err == nil {
		err = writable(dir)
	}
	if err != nil {
		return dir, err
	}
	if len(copies) == 0 {
		return tr("the first is made when you open Jarvis", "a primeira sai quando você abrir o Jarvis") + " · " + dir, nil
	}
	return fmt.Sprintf(tr("last one %s · %d in all · %s", "última em %s · %d no total · %s"), moment(copies[0].At), len(copies), dir), nil
}

// writable tells what would keep a copy from being stored in the folder, which may not exist yet.
func writable(dir string) error {
	probe := dir
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		probe = filepath.Dir(dir)
	}
	f, err := os.CreateTemp(probe, ".jarvis-*")
	if errors.Is(err, fs.ErrNotExist) {
		return errors.New(tr("this folder is not there; if it is on another disk, plug it in", "esta pasta não está aí; se ela fica em outro disco, conecte o disco"))
	}
	if err != nil {
		return err
	}
	return errors.Join(f.Close(), os.Remove(f.Name()))
}

func moment(t time.Time) string { return t.Format(tr("Jan 2, 2006, 15:04", "02/01/2006 às 15:04")) }

func megabytes(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%d KB", (n+1023)>>10)
	}
	return strings.Replace(fmt.Sprintf("%.1f MB", float64(n)/(1<<20)), ".", tr(".", ","), 1)
}

// backup makes a copy, brings one back, or changes where they go.
func (w *wizard) backup(ctx context.Context) error {
	dir := w.backupFolder()
	w.say("%s", tr("Once a day, everything that Jarvis knows goes to a file: memories, conversations, routines and board. The last seven days stay. The settings and the keys are not in it.",
		"Uma vez por dia, tudo o que o Jarvis sabe vai para um arquivo: memórias, conversas, rotinas e quadro. Ficam os sete últimos dias. A configuração e as chaves não vão junto."))
	w.say("%s", tr("Whoever opens the file reads all of it, so keep it where only you can.", "Quem abrir o arquivo lê tudo, então deixe onde só você abre."))
	w.say(tr("Folder: %s", "Pasta: %s"), dir)
	_, on := w.backupNow()
	first := tr("Make a copy now.", "Fazer uma cópia agora.")
	last := tr("Turn it off. The copies already made stay.", "Desligar. As cópias já feitas ficam.")
	if !on {
		first = tr("Turn it on, and make a copy now.", "Ligar, e fazer uma cópia agora.")
	}
	texts, options := []string{first, tr("Bring back what is in a copy.", "Trazer de volta o que está em uma cópia."),
		tr("Use another folder. In another disk, or in one that goes to the cloud, the copies survive this computer.", "Usar outra pasta. Em outro disco, ou em uma que vai para a nuvem, as cópias sobrevivem a este computador.")}, []string{"1", "2", "3"}
	if on {
		texts, options = append(texts, last), append(options, "4")
	}
	if w.set["DATABASE_URL"] == "" { // a server: its folder comes from the environment too
		texts, options = texts[:2], options[:2]
	}
	w.options(texts)
	choice, err := w.choose(ctx, tr("Which one?", "Qual?"), "1", options...)
	if err != nil {
		return err
	}
	switch choice {
	case "2":
		return w.pickCopy(ctx, dir)
	case "4":
		w.set[backupSetting] = config.NoBackup
		return nil
	case "3":
		if dir, err = w.askBackupFolder(ctx, dir); err != nil {
			return err
		}
		w.set[backupSetting] = dir
	default:
		if !on {
			delete(w.set, backupSetting)
		}
	}
	return w.within(ctx, backupLimit, func(ctx context.Context, s *postgres.Store) error { return w.copyNow(ctx, s, dir) })
}

func (w *wizard) askBackupFolder(ctx context.Context, before string) (string, error) {
	for {
		dir, err := w.text(ctx, tr("Folder for the copies:", "Pasta para as cópias:"), before)
		if err != nil {
			return "", err
		}
		if dir, err = filepath.Abs(expandHome(dir)); err == nil {
			err = os.MkdirAll(dir, 0o700)
		}
		if err == nil {
			err = writable(dir)
		}
		if files := w.value("JARVIS_WORKSPACE"); err == nil && files != "" {
			if inside, relErr := filepath.Rel(files, dir); relErr == nil && filepath.IsLocal(inside) {
				err = errors.New(tr("Jarvis reads and writes the files of that folder, so it could change the copies", "o Jarvis lê e escreve nos arquivos dessa pasta, então poderia mudar as cópias"))
			}
		}
		if err == nil {
			return dir, nil
		}
		w.failed(err)
		if !w.interactive() {
			return "", err
		}
	}
}

func (w *wizard) copyNow(ctx context.Context, s *postgres.Store, dir string) error {
	w.busy(tr("making the copy", "fazendo a cópia"))
	made, err := (&backup.Folder{Dir: dir, Data: s, Now: time.Now}).Save(ctx)
	if w.rest(); err != nil {
		return err
	}
	w.say(tr("Copied: %s (%s)", "Copiado: %s (%s)"), made.Path, megabytes(made.Size))
	return nil
}

// pickCopy asks which copy comes back.
func (w *wizard) pickCopy(ctx context.Context, dir string) error {
	copies, err := backup.List(dir)
	if err != nil {
		return err
	}
	var texts, options []string
	for i, c := range copies[:min(len(copies), backupsShown)] {
		texts, options = append(texts, fmt.Sprintf("%s · %s", moment(c.At), megabytes(c.Size))), append(options, strconv.Itoa(i+1))
	}
	other := strconv.Itoa(len(options) + 1)
	texts, options = append(texts, tr("A file of another place, such as the copy of another computer.", "Um arquivo de outro lugar, como a cópia de outro computador.")), append(options, other)
	w.options(texts)
	choice, err := w.choose(ctx, tr("Which one comes back?", "Qual volta?"), "1", options...)
	if err != nil {
		return err
	}
	path := ""
	if choice == other {
		if path, err = w.text(ctx, tr("Path of the file:", "Caminho do arquivo:"), ""); err != nil {
			return err
		}
		path = expandHome(strings.Trim(path, `"' `)) // as Windows copies a path
	} else {
		i, _ := strconv.Atoi(choice)
		path = copies[i-1].Path
	}
	return w.within(ctx, backupLimit, func(ctx context.Context, s *postgres.Store) error {
		if err := app.Migrate(ctx, s, slog.New(slog.DiscardHandler)); err != nil {
			return err
		}
		has, err := s.Holds(ctx)
		if err != nil {
			return err
		}
		if has != (backup.Contents{}) {
			w.say(tr("The database now has %d memories and %d conversations. What is in the copy takes their place.", "O banco tem agora %d memórias e %d conversas. O que está na cópia entra no lugar."), has.Memories, has.Conversations)
			if yes, err := w.yes(ctx, tr("Go on? A copy of what there is now is made first.", "Continuar? Antes, faço uma cópia do que tem agora."), false); err != nil || !yes {
				return err
			}
			if err := w.copyNow(ctx, s, dir); err != nil {
				return err
			}
		}
		return w.bringBack(ctx, s, path)
	})
}

// bringBack replaces the data with that of a copy.
func (w *wizard) bringBack(ctx context.Context, s *postgres.Store, path string) error {
	w.busy(tr("bringing it back", "trazendo de volta"))
	err := backup.Read(path, func(r io.Reader) error { return s.Restore(ctx, r, migrations.FS) })
	w.rest()
	if err != nil {
		return backupProblem(err)
	}
	has, err := s.Holds(ctx)
	if err != nil {
		return err
	}
	w.say(tr("Back: %d memories and %d conversations.", "Voltaram: %d memórias e %d conversas."), has.Memories, has.Conversations)
	users, err := s.Users(ctx)
	if err != nil {
		return err
	}
	if len(users) == 1 && w.value("JARVIS_USER") != "" { // the copy may have another
		w.set["JARVIS_USER"] = users[0].ID.String()
	}
	logins := 0
	for _, u := range users {
		list, err := s.Logins(ctx, u.ID)
		if err != nil {
			return err
		}
		services, err := s.Connections(ctx, u.ID)
		if err != nil {
			return err
		}
		logins += len(list) + len(services)
	}
	if logins > 0 {
		w.say("%s", tr("The logins of the vault and the connections only open with the key of the computer that stored them. If this is another one, add them again.",
			"As senhas do cofre e as conexões só abrem com a chave do computador que as gravou. Se este é outro, cadastre-as de novo."))
	}
	return nil
}

func backupProblem(err error) error {
	switch {
	case errors.Is(err, backup.ErrNewer):
		return errors.New(tr("a newer version of Jarvis made this copy; run `jarvis update` first", "uma versão mais nova do Jarvis fez esta cópia; rode `jarvis update` antes"))
	case errors.Is(err, backup.ErrNotOne):
		return errors.New(tr("this file is not a backup of Jarvis, or it is damaged. Nothing was changed", "este arquivo não é uma cópia de segurança do Jarvis, ou está danificado. Nada foi mudado"))
	case errors.Is(err, backup.ErrBusy):
		return errors.New(tr("another Jarvis is using the database; close it and try again. Nothing was changed", "outro Jarvis está usando o banco; feche e tente de novo. Nada foi mudado"))
	}
	return err
}

// recover offers the last copy when the database is new: the other one may have been lost.
func (w *wizard) recover(ctx context.Context) error {
	copies, err := backup.List(w.backupFolder())
	if err != nil || len(copies) == 0 {
		return nil //nolint:nilerr // the panel tells what is wrong with the folder
	}
	return w.within(ctx, backupLimit, func(ctx context.Context, s *postgres.Store) error {
		if has, err := s.Holds(ctx); err != nil || has != (backup.Contents{}) {
			return err
		}
		yes, err := w.yes(ctx, fmt.Sprintf(tr("This database is empty, and there is a backup of %s. Bring it back?", "Este banco está vazio, e existe uma cópia de segurança de %s. Trazer de volta?"), moment(copies[0].At)), true)
		if err != nil || !yes {
			return err
		}
		if err := w.bringBack(ctx, s, copies[0].Path); err != nil {
			w.failed(err) // an empty database works too
		}
		return nil
	})
}

// within opens the database for something that may take that long.
func (w *wizard) within(ctx context.Context, limit time.Duration, f func(context.Context, *postgres.Store) error) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	pool, err := postgres.Open(ctx, cmp.Or(w.set["DATABASE_URL"], w.value("DATABASE_URL")), 2)
	if err != nil {
		return err
	}
	defer pool.Close()
	return f(ctx, postgres.New(pool))
}
