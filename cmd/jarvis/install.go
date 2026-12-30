package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/zalando/go-keyring"

	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/backup"
)

const project = "gustavoz65/Jarvis-Agent"

// program is the file of the installed command. It is empty when this one runs from somewhere else,
// such as `go run`.
func program() string {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil || strings.TrimSuffix(filepath.Base(exe), ".exe") != "jarvis" {
		return ""
	}
	return exe
}

// update runs the installer of the project again, over this program.
func update(ctx context.Context, env environment, args []string) error {
	if len(args) > 0 { // words, as in "jarvis update my calendar"
		return chat(ctx, env, []string{"-m", "update " + strings.Join(args, " ")})
	}
	if sameVersion(app.Version, newestVersion(ctx)) {
		fmt.Fprintf(env.out, tr("You already have the newest version, %s.\n", "Você já tem a versão mais nova, %s.\n"), app.Version)
		return nil
	}
	name, shell := "install.sh", []string{"sh"}
	if runtime.GOOS == "windows" {
		name, shell = "install.ps1", []string{"powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File"}
	}
	script, err := installer(ctx, name)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "jarvis-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, script, 0o600); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, shell[0], append(shell[1:], file)...) //nolint:gosec // the installer of the project, as the README runs it
	cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.Env = os.Stdin, env.out, env.err, os.Environ()
	if exe := program(); exe != "" {
		cmd.Env = append(cmd.Env, "JARVIS_INSTALL_DIR="+filepath.Dir(exe))
	}
	return cmd.Run()
}

// sameVersion compares the whole tag of a release, since v0.1.1 also begins v0.1.10. A program compiled by
// the installer has the first digits of its commit.
func sameVersion(installed, newest string) bool {
	return installed == newest || !strings.HasPrefix(newest, "v") && strings.HasPrefix(newest, installed)
}

// newestVersion is the tag of the last release, or the last commit while there is none. It is empty
// when that cannot be found out.
func newestVersion(ctx context.Context) string {
	for _, q := range [][]string{{"releases/latest", ".tag_name"}, {"commits/main", ".sha"}} {
		out, err := exec.CommandContext(ctx, "gh", "api", "repos/"+project+"/"+q[0], "--jq", q[1]).Output() //nolint:gosec // the words of this line
		if v := strings.TrimSpace(string(out)); err == nil && v != "" {
			return v
		}
	}
	return ""
}

func installer(ctx context.Context, name string) ([]byte, error) {
	script, err := exec.CommandContext(ctx, "gh", "api", "repos/"+project+"/contents/"+name, "-H", "Accept: application/vnd.github.raw").Output() //nolint:gosec // one of two names
	if err == nil {
		return script, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://raw.githubusercontent.com/"+project+"/main/"+name, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(tr("the installer is not accessible. The repository may be private: install the GitHub CLI (cli.github.com) and run `gh auth login`",
			"o instalador não está acessível. O repositório pode ser privado: instale o GitHub CLI (cli.github.com) e rode `gh auth login`"))
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

// uninstall removes the command, and what it keeps on this machine if the user wants that too.
func uninstall(ctx context.Context, env environment, args []string) error {
	if len(args) > 0 {
		return chat(ctx, env, []string{"-m", "uninstall " + strings.Join(args, " ")})
	}
	w := &wizard{env: env, console: newConsole(env)}
	containers := ownContainers(env)
	w.say("%s", tr("This removes Jarvis from this machine.", "Isto remove o Jarvis desta máquina."))
	w.options([]string{
		tr("Only the program. Keys, settings, conversations and memory stay for when you install it again.", "Só o programa. Chaves, configuração, conversas e memória ficam para quando você instalar de novo."),
		tr("Everything it keeps on this machine.", "Tudo o que ele guarda nesta máquina."),
	})
	choice, err := w.choose(ctx, tr("Which one?", "Qual?"), "1", "1", "2")
	if err != nil {
		return err
	}
	if choice == "2" {
		if err := w.erase(ctx, containers); err != nil {
			return err
		}
	}
	exe := program()
	if exe == "" {
		w.say("%s", tr("The program itself was not put here by the installer, so it stays.", "O programa em si não foi posto aqui pelo instalador, então ele fica."))
		return nil
	}
	if err := removeProgram(exe); err != nil {
		return err
	}
	w.say(tr("Removed %s.", "Removido: %s."), exe)
	return nil
}

// ownContainers are the ones that the setup created, and no other that has the same name.
func ownContainers(env environment) []string {
	names, _ := env.lookup("JARVIS_CONTAINERS")
	return slices.DeleteFunc(strings.Split(names, ","), func(n string) bool { return images[n] == "" })
}

var images = map[string]string{databaseContainer: databaseImage, modelContainer: modelImage, searchContainer: searchImage}

// erase removes the keys, the settings, the files and the containers of this machine.
func (w *wizard) erase(ctx context.Context, containers []string) error {
	w.say("\n%s", tr("Erased for good:", "Será apagado para sempre:"))
	w.say("  %s", tr("the keys and the settings", "as chaves e a configuração"))
	w.say("  %s", tr("the log and the audio of what was said", "o registro e os áudios do que foi falado"))
	copies, err := backup.List(w.backupFolder())
	if err != nil {
		return err
	}
	if len(copies) > 0 {
		w.say(tr("  the %d backups in %s. To keep one, copy it to another folder first", "  as %d cópias de segurança em %s. Para guardar uma, copie antes para outra pasta"), len(copies), w.backupFolder())
	}
	if len(containers) > 0 {
		w.say(tr("  the containers %s, with all that is in them", "  os contêineres %s, com tudo o que está neles"), strings.Join(containers, ", "))
	}
	if slices.Contains(containers, databaseContainer) {
		w.say("  %s", tr("so also every conversation and memory", "ou seja, também todas as conversas e memórias"))
	} else if host := databaseHost(w.env); host != "" {
		w.say(tr("\nThe conversations and the memory stay in the database at %s. To erase them, cancel and use /forget in the conversation first.",
			"\nAs conversas e a memória ficam no banco em %s. Para apagar, cancele e use antes /esquecer na conversa."), host)
	}
	if files, _ := w.env.lookup("JARVIS_WORKSPACE"); files != "" {
		w.say(tr("Your files in %s stay.", "Os seus arquivos em %s ficam."), files)
	}
	word := tr("ERASE", "APAGAR")
	if a, err := w.ask(ctx, fmt.Sprintf(tr("\nType %s to go on: ", "\nDigite %s para continuar: "), word)); err != nil || !strings.EqualFold(a, word) {
		return errors.Join(err, errors.New(tr("nothing was removed", "nada foi removido")))
	}
	// The settings say which containers there are, so they go last.
	if len(containers) > 0 {
		if err := dockerReady(ctx); err != nil {
			return err
		}
	}
	for _, name := range containers {
		if exists(ctx, "container", name) {
			if _, err := docker(ctx, nil, "rm", "--force", "--volumes", name); err != nil {
				return err
			}
		}
		if exists(ctx, "volume", name) {
			if _, err := docker(ctx, nil, "volume", "rm", name); err != nil {
				return err
			}
		}
		_, _ = docker(ctx, nil, "image", "rm", images[name]) // refused while another container uses it
	}
	if cfg, err := localConfig(w.env); err == nil {
		for _, name := range []string{"jarvis.log", "processes", "said"} {
			if err := os.RemoveAll(filepath.Join(cfg.Tools.StateDir, name)); err != nil {
				return err
			}
		}
		_ = os.Remove(cfg.Tools.StateDir) // only when nothing else is there
	}
	for _, c := range copies {
		if err := os.Remove(c.Path); err != nil {
			return err
		}
	}
	if len(copies) > 0 {
		_ = os.Remove(w.backupFolder()) // only when nothing else is there
	}
	return w.env.settings.erase()
}

func databaseHost(env environment) string {
	address, _ := env.lookup("DATABASE_URL")
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// erase forgets the settings, their credentials and the list of devices next to them.
func (s *settings) erase() error {
	if off, _ := s.env("JARVIS_KEYCHAIN"); off != "off" {
		for _, name := range secrets {
			_ = keyring.Delete(s.service(), name) // most are not there
		}
	}
	devices := filepath.Join(filepath.Dir(s.path), "devices.yaml")
	for _, file := range []string{devices, devices + ".lock", s.path} {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	_ = os.Remove(filepath.Dir(s.path)) // only when nothing else is there
	return nil
}
