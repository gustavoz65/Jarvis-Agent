package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/config"
	"github.com/gustavoz65/jarvis-agent/internal/identity"
	"github.com/gustavoz65/jarvis-agent/internal/repository/postgres"
	"github.com/gustavoz65/jarvis-agent/internal/tools/code"
	"github.com/gustavoz65/jarvis-agent/internal/tools/media"
	terminalTool "github.com/gustavoz65/jarvis-agent/internal/tools/terminal"
)

// part is something of the configuration that can be seen, tested and changed alone.
type part struct {
	name   string
	words  []string                                           // how `jarvis setup WORD` names it, besides the name
	now    func() (state string, on bool)                     // what is configured
	check  func(ctx context.Context) (more string, err error) // nil when there is nothing to test
	change func(ctx context.Context) error                    // asks about it
	permit bool                                               // the user may need a permission for it
}

// finding is what the test of a part showed.
type finding struct {
	state, more string
	on, tested  bool
	err         error
}

// testLimit is how long a part has to answer. A model that takes longer is slow in the conversation too.
const testLimit = 30 * time.Second

var (
	errUntested = errors.New("this cannot be tested")
	errLeft     = errors.New("setup was left")
)

// value is what counts here: the environment wins over what is stored.
func (w *wizard) value(name string) string { v, _ := w.effective(name); return v }

func (w *wizard) effective(name string) (string, bool) {
	if v, ok := w.env.settings.env(name); ok {
		return v, true
	}
	v, ok := w.set[name]
	return v, ok
}

// with tests something that needs the whole configuration.
func (w *wizard) with(f func(ctx context.Context, c config.Config) error) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		c, err := configWithoutDatabase(environment{lookup: w.effective})
		if err == nil {
			err = f(ctx, c)
		}
		return "", explained(err)
	}
}

func (w *wizard) parts() []part {
	on := func(name string) func() (string, bool) {
		return func() (string, bool) { return tr("on", "ligado"), w.value(name) == "true" }
	}
	voice := part{name: tr("Voice", "Voz"), words: []string{"voice", "voz"}, now: w.voiceNow, check: w.testVoice, change: w.speech, permit: true}
	ear := part{name: tr("Microphone", "Microfone"), words: []string{"microphone", "microfone", "mic"}, now: w.microphoneNow, check: w.testMicrophone, change: w.hearing}
	if w.set["JARVIS_URL"] != "" {
		voice.permit = false // the server has its own
		return []part{{
			name: tr("Server", "Servidor"), words: []string{"server", "servidor"}, change: w.server,
			now: func() (string, bool) { return w.value("JARVIS_URL"), true },
			check: func(ctx context.Context) (string, error) {
				r, err := connect(w.effective)
				if err != nil {
					return "", err
				}
				var me identity.User
				err = r.call(ctx, "GET", "/v1/me", nil, &me)
				return me.Name, err
			},
		}, voice, ear}
	}
	all := []part{
		{name: tr("Database", "Banco de dados"), words: []string{"database", "banco"}, now: w.databaseNow, check: w.testDatabase, change: w.place},
		{name: tr("Model", "Modelo"), words: []string{"model", "modelo"}, change: w.keepingReserve(w.modelAgain),
			now: func() (string, bool) {
				return vendorName(w.value("JARVIS_LLM_PROVIDER")) + " · " + w.value("JARVIS_LLM_MODEL"), w.value("JARVIS_LLM_MODEL") != ""
			},
			check: w.awake(modelContainer, w.with(func(ctx context.Context, c config.Config) error { return app.CheckModel(ctx, c.LLM, c.LLM.Primary) }))},
		{name: tr("Reserve model", "Modelo reserva"), words: []string{"reserve", "reserva"}, now: w.reserveNow, check: w.testReserve, change: w.reserve},
		{name: tr("Files", "Arquivos"), words: []string{"files", "arquivos", "pasta"}, change: w.folder,
			now: func() (string, bool) { return w.value("JARVIS_WORKSPACE"), w.value("JARVIS_WORKSPACE") != "" },
			check: func(context.Context) (string, error) {
				info, err := os.Stat(w.value("JARVIS_WORKSPACE"))
				if err == nil && !info.IsDir() {
					err = errors.New(tr("it is not a folder", "não é uma pasta"))
				}
				return "", err
			}},
		{name: tr("Commands", "Comandos"), words: []string{"commands", "comandos"}, change: w.commands, permit: true,
			now: func() (string, bool) {
				state := tr("on, without your logins of git and gh", "ligado, sem os seus logins do git e do gh")
				if w.value("JARVIS_TERMINAL_LOGINS") == "true" {
					state = tr("on, with your logins of git and gh", "ligado, com os seus logins do git e do gh")
				}
				return state, w.value("JARVIS_TERMINAL_ENABLED") == "true"
			},
			check: func(context.Context) (string, error) {
				if shell, _ := terminalTool.FindShell(); shell == "" {
					return "", errors.New(tr("there is no shell; on Windows, Git brings one", "não achei um shell; no Windows, o Git traz um"))
				}
				return "", nil
			}},
		{name: tr("Python scripts", "Scripts Python"), words: []string{"scripts", "python"}, change: w.sandbox, permit: true,
			now: func() (string, bool) {
				return fmt.Sprintf(tr("isolated with %s", "isolados com %s"), w.value("JARVIS_CODE_SANDBOX")), w.value("JARVIS_CODE_SANDBOX") != ""
			},
			check: w.with(testSandbox)},
		{name: tr("Web search", "Busca na web"), words: []string{"search", "busca", "web"}, change: w.search,
			now: func() (string, bool) {
				p := w.value("JARVIS_SEARCH_PROVIDER")
				return map[string]string{"searxng": "SearXNG", "brave": "Brave Search", "tavily": "Tavily"}[p], p != ""
			},
			check: w.awake(searchContainer, func(ctx context.Context) (string, error) { return "", findSomething(ctx, w.value) })},
		{name: tr("Browser", "Navegador"), words: []string{"browser", "navegador"}, change: w.browser, permit: true, now: on("JARVIS_BROWSER_ENABLED"),
			check: w.with(func(ctx context.Context, c config.Config) error {
				err := app.CheckBrowser(ctx, c)
				if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
					err = errors.New(tr("neither Chrome nor Chromium is installed", "não achei o Chrome nem o Chromium instalado"))
				}
				return err
			})},
	}
	if runtime.GOOS == "windows" {
		all = append(all, part{name: tr("Programs on the screen", "Programas na tela"), words: []string{"screen", "tela"}, change: w.programs, permit: true, now: on("JARVIS_SCREEN_ENABLED")})
	}
	return append(all,
		part{name: tr("See pictures", "Ver imagens"), words: []string{"vision", "visao", "visão"}, change: w.vision, permit: true,
			now: func() (string, bool) {
				provider, model, ok := strings.Cut(w.value("JARVIS_VISION_MODELS"), ":")
				return vendorName(provider) + " · " + model, ok
			},
			check: w.awake(modelContainer, w.with(func(ctx context.Context, c config.Config) error { _, err := app.CheckVision(ctx, c); return err }))},
		part{name: tr("Make pictures", "Criar imagens"), words: []string{"pictures", "imagens"}, change: w.paint, permit: true,
			now: func() (string, bool) {
				p := w.value("JARVIS_IMAGE_PROVIDER")
				return vendorName(p) + " · " + w.value("JARVIS_IMAGE_MODEL"), p != ""
			},
			check: w.with(func(ctx context.Context, c config.Config) error {
				if c.Tools.Workspace == "" {
					return errors.New(tr("it needs a folder, to save them", "precisa de uma pasta, para salvar as imagens"))
				}
				if c.Tools.Media.Image.Provider != "nvidia" {
					return errUntested // the others charge for each picture
				}
				return app.CheckPainter(ctx, c)
			})},
		voice, ear,
		part{name: tr("Backup", "Cópia de segurança"), words: []string{"backup", "backups", "copia", "cópia"}, now: w.backupNow, check: w.testBackup, change: w.backup},
		part{name: tr("You", "Você"), words: []string{"you", "voce", "perfil", "profile"}, now: func() (string, bool) { return "", true }, check: w.testUser,
			change: func(ctx context.Context) error { return w.identify(ctx, true) }},
	)
}

func vendorName(provider string) string {
	return cmp.Or(map[string]string{"nvidia": "NVIDIA", "ollama": "Ollama", "openai": tr("another service", "outro serviço")}[provider], provider)
}

func (w *wizard) databaseNow() (string, bool) {
	address := w.value("DATABASE_URL")
	if w.keepsData() {
		return tr("on this machine, in Docker", "nesta máquina, no Docker"), true
	}
	if u, err := url.Parse(address); err == nil && u.Host != "" {
		return u.Host, true // never the password
	}
	return "PostgreSQL", address != ""
}

func (w *wizard) testDatabase(ctx context.Context) (string, error) {
	if err := w.asleep[databaseContainer]; err != nil {
		return "", err
	}
	if w.keepsData() { // it may have started right now
		if err := waitDatabase(ctx, w.value("DATABASE_URL")); err != nil {
			return "", err
		}
	}
	pool, err := postgres.Open(ctx, w.value("DATABASE_URL"), 1)
	if err != nil {
		return "", fmt.Errorf(tr("it did not accept the connection: %w", "ele não aceitou a conexão: %w"), err)
	}
	defer pool.Close()
	if err := app.Migrate(ctx, postgres.New(pool), slog.New(slog.DiscardHandler)); err != nil { // as every start does
		return "", fmt.Errorf(tr("this version of Jarvis cannot use it: %w", "esta versão do Jarvis não consegue usar este banco: %w"), err)
	}
	return "", nil
}

func (w *wizard) testUser(ctx context.Context) (string, error) {
	if _, err := w.testDatabase(ctx); err != nil {
		return "", errors.New(tr("this is in the database, which has a problem", "isso fica no banco de dados, que está com problema"))
	}
	about := ""
	err := w.withDatabase(ctx, func(s *postgres.Store) error {
		u, err := w.me(ctx, s)
		about = u.Name
		for _, more := range []string{u.Preferences[identity.Called], u.Preferences[identity.Place]} {
			if more != "" && more != u.Name {
				about += " · " + more
			}
		}
		return err
	})
	return about, err
}

// me is who talks from this machine.
func (w *wizard) me(ctx context.Context, s *postgres.Store) (identity.User, error) {
	if id, err := uuid.Parse(w.value("JARVIS_USER")); err == nil {
		return s.User(ctx, id)
	}
	users, err := s.Users(ctx)
	if err == nil && len(users) != 1 {
		err = errors.New(tr("it is not known who you are", "não sei qual usuário é você"))
	}
	if err != nil {
		return identity.User{}, err
	}
	return users[0], nil
}

func testSandbox(ctx context.Context, c config.Config) error {
	if c.Tools.CodeSandbox == code.Docker {
		if err := dockerReady(ctx); err != nil {
			return err
		}
		if !exists(ctx, "image", c.Tools.CodeImage) {
			return fmt.Errorf(tr("the image %s is not on this machine", "a imagem %s não está nesta máquina"), c.Tools.CodeImage)
		}
	}
	_, err := code.New(c.Tools.CodeSandbox, c.Tools.CodeImage)
	return err
}

func (w *wizard) voiceNow() (string, bool) {
	provider, name := w.value("JARVIS_SPEECH_PROVIDER"), w.value("JARVIS_SPEECH_VOICE")
	if provider == "system" {
		return strings.TrimSuffix(tr("of this computer", "deste computador")+" · "+name, " · "), true
	}
	for _, s := range voiceServices() {
		if s.provider == provider {
			provider = s.name
		}
	}
	return vendorName(provider), provider != ""
}

// testVoice asks the service about the voice and the credit. It does not speak, which costs.
func (w *wizard) testVoice(ctx context.Context) (string, error) {
	c, err := configWithoutDatabase(environment{lookup: w.effective})
	if err != nil {
		return "", err
	}
	switch c.Tools.Media.Speech.Provider {
	case "system":
		if voices, err := media.Voices(ctx); err != nil || len(voices) > 0 {
			return "", err
		}
		return "", errors.New(tr("this computer has no voice", "este computador não tem uma voz"))
	case "openai":
		return "", errUntested
	}
	about, _, err := app.AboutVoice(ctx, c)
	if err != nil && strings.Contains(err.Error(), "missing the permission") { // to read; it may still speak
		return tr("the key may not read about the voice", "a chave não pode ler os dados da voz"), errUntested
	}
	if err != nil {
		return "", voiceProblem(err)
	}
	about, _, _ = strings.Cut(about, " · ")
	if left, limit, err := app.VoiceCredits(ctx, c); err == nil && limit > 0 {
		if left == 0 {
			return about, errors.New(tr("there is no credit left in this period", "acabou o crédito deste período"))
		}
		about = fmt.Sprintf(tr("%s of %s credits left", "restam %s de %s créditos"), thousands(left), thousands(limit)) + " · " + about
	}
	return about, nil // the key may not read about the credit, and that is fine
}

// awake is a test of something that may run in a container of this machine.
func (w *wizard) awake(container string, check func(context.Context) (string, error)) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		if err := w.asleep[container]; err != nil {
			return "", err
		}
		return check(ctx)
	}
}

// wake starts the containers of this installation, and keeps why some did not start.
func (w *wizard) wake(ctx context.Context) {
	w.asleep = map[string]error{}
	names := strings.FieldsFunc(w.value("JARVIS_CONTAINERS"), func(r rune) bool { return r == ',' })
	if len(names) == 0 {
		return
	}
	ready := dockerReady(ctx)
	for _, name := range names {
		if w.asleep[name] = ready; ready == nil {
			w.asleep[name] = startContainer(ctx, name)
		}
	}
}

// examine tests some of the parts, all at the same time.
func (w *wizard) examine(ctx context.Context, parts []part, found []finding, which func(int) bool) {
	ctx, skip := context.WithCancel(ctx)
	defer skip()
	w.skip.Store(&skip)
	defer w.skip.Store(nil)
	w.busy(tr("testing what is on. Ctrl-C skips", "testando o que está ligado. Ctrl-C pula"))
	defer w.rest()
	w.wake(ctx)
	limit := cmp.Or(w.limit, testLimit)
	var all sync.WaitGroup
	for i, p := range parts {
		if !which(i) {
			continue
		}
		found[i] = finding{}
		found[i].state, found[i].on = p.now()
		if !found[i].on || p.check == nil {
			continue
		}
		all.Go(func() {
			limited, done := context.WithTimeout(ctx, limit)
			defer done()
			more, err := p.check(limited)
			switch {
			case errors.Is(err, errUntested) || err != nil && ctx.Err() != nil: // it was skipped
				found[i].more = more
				return
			case err != nil && limited.Err() != nil:
				err = fmt.Errorf(tr("it did not answer in %d seconds", "não respondeu em %d segundos"), int(limit.Seconds()))
			}
			found[i].more, found[i].err, found[i].tested = more, err, true
		})
	}
	all.Wait()
}

// draw shows the parts, and what is wrong with those that do not work.
func (w *wizard) draw(parts []part, found []finding) {
	w.heading(tr("What is configured", "O que está configurado"))
	widest := 0
	for _, p := range parts {
		widest = max(widest, lipgloss.Width(p.name))
	}
	works, wrong, untested, off := soft.Render("✓"), failed.Render("✗"), warn.Render("●"), dim.Render("–")
	for i, p := range parts {
		f := found[i]
		mark, text := untested, printable(strings.Trim(f.state+" · "+f.more, " ·"))
		switch {
		case !f.on:
			mark, text = off, dim.Render(tr("off", "desligado"))
		case f.err != nil:
			mark = wrong
		case f.tested:
			mark = works
		}
		line := fmt.Sprintf("  %s %s %s  %s", accent.Render(fmt.Sprintf("%2d", i+1)), mark, soft.Render(p.name+strings.Repeat(" ", widest-lipgloss.Width(p.name))), text)
		if w.rich {
			line = ansi.Truncate(line, w.size()-1, "…")
		}
		if !f.on || f.err == nil {
			w.printf("%s\n", line)
			continue
		}
		reason := printable(strings.Join(strings.Fields(f.err.Error()), " "))
		if w.rich {
			reason = ansi.Wrap(reason, max(20, w.width()-widest-9), "")
		}
		indent := strings.Repeat(" ", widest+9)
		for i, l := range strings.Split(reason, "\n") {
			if i > 0 || text != "" {
				line += "\n" + indent
			}
			line += warn.Bold(false).Render(l)
		}
		w.printf("%s\n", line)
	}
	if over := w.overridden(); len(over) > 0 {
		w.say(tr("\n  The environment has these variables, which win over the setup: %s", "\n  O ambiente tem estas variáveis, que valem mais que o setup: %s"), strings.Join(over, ", "))
	}
	w.printf("\n  %s %s   %s %s   %s %s   %s %s\n", works, muted.Render(tr("works", "funciona")), wrong, muted.Render(tr("has a problem", "com problema")),
		untested, muted.Render(tr("on, not tested", "ligado, sem teste")), off, muted.Render(tr("off", "desligado")))
}

// overridden are the settings that the environment replaces, so that changing them here does nothing.
func (w *wizard) overridden() (names []string) {
	for _, name := range slices.Sorted(maps.Keys(w.set)) {
		if v, ok := w.env.settings.env(name); ok && v != w.set[name] {
			names = append(names, name)
		}
	}
	return names
}

// panel shows what works and changes one part at a time. It returns true when the user wants to go through
// everything instead.
func (w *wizard) panel(ctx context.Context) (all bool, err error) {
	parts := w.parts()
	found := make([]finding, len(parts))
	w.examine(ctx, parts, found, func(int) bool { return true })
	w.draw(parts, found)
	for {
		w.say("\n  %s", tr("A number changes only that part. `test` tests again, `all` goes through everything.", "Um número muda só aquela parte. `testar` testa de novo, `tudo` passa por tudo."))
		answer, err := w.ask(ctx, "  "+tr("Which one? Enter leaves: ", "Qual? Enter sai: "))
		if answer = strings.ToLower(answer); answer == "" || err != nil {
			if errors.Is(err, io.EOF) || ctx.Err() != nil { // nothing is pending here
				err = nil
			}
			return false, err
		}
		switch answer {
		case "all", "tudo":
			return true, nil
		case "test", "testar":
			w.examine(ctx, parts, found, func(int) bool { return true })
			w.draw(parts, found)
			continue
		}
		i := slices.IndexFunc(parts, func(p part) bool { return p.called(answer) })
		if n, err := strconv.Atoi(answer); err == nil {
			i = n - 1
		}
		if i < 0 || i >= len(parts) {
			w.say(tr("Answer a number from 1 to %d.", "Responda um número de 1 a %d."), len(parts))
			continue
		}
		w.space()
		if err := w.changePart(ctx, parts[i]); errors.Is(err, errLeft) {
			if !w.interactive() || ctx.Err() != nil {
				return false, halted()
			}
			w.console = newConsole(w.env) // the editor would read the same Ctrl-C again
			w.say("\n  %s", tr("This part stays as it was.", "Esta parte ficou como estava."))
			continue
		} else if err != nil {
			w.failed(err)
			continue
		}
		data := i == 0 || parts[i].called("backup") // what the others show may come from it
		w.examine(ctx, parts, found, func(j int) bool {
			state, on := parts[j].now()
			return j == i || data || found[j].err != nil || state != found[j].state || on != found[j].on
		})
		w.draw(parts, found)
	}
}

func halted() error {
	return errors.New(tr("setup was left; this part stays as it was", "a configuração foi interrompida; esta parte ficou como estava"))
}

func (p part) called(word string) bool {
	return strings.EqualFold(p.name, word) || slices.Contains(p.words, strings.ToLower(word))
}

// changeOne changes the part with that name, as in `jarvis setup voice`.
func (w *wizard) changeOne(ctx context.Context, word string) error {
	var names []string
	for _, p := range w.parts() {
		if p.called(word) {
			err := w.changePart(ctx, p)
			if errors.Is(err, errLeft) {
				return halted()
			}
			return err
		}
		names = append(names, strings.ToLower(p.name))
	}
	return fmt.Errorf(tr("there is no part %q in the setup; there is: %s", "não existe a parte %q na configuração; existem: %s"), word, strings.Join(names, ", "))
}

// changePart asks about a part and stores the answer. If it fails, or the user leaves, it stays as it was.
func (w *wizard) changePart(ctx context.Context, p part) error {
	before := maps.Clone(w.set)
	if err := p.change(ctx); err != nil {
		w.set = before
		if ctx.Err() != nil || errors.Is(err, io.EOF) {
			return errLeft
		}
		return err
	}
	if p.permit {
		err := w.withDatabase(ctx, func(s *postgres.Store) error {
			u, err := w.me(ctx, s)
			if err != nil {
				return err
			}
			return w.permit(ctx, s, u)
		})
		if err != nil {
			w.say(tr("The database did not answer, so your user may still lack the permission for this. Change it again when it works. (%v)",
				"O banco não respondeu, então talvez falte ao seu usuário a permissão para isso. Mude de novo quando ele funcionar. (%v)"), printable(err.Error()))
		}
	}
	if maps.Equal(w.set, before) {
		return nil // there is nothing new to store
	}
	return w.store()
}

// place asks where the data is.
func (w *wizard) place(ctx context.Context) error {
	w.say("%s", tr("Another database has other memories and conversations. The present one stays as it is.", "Outro banco tem outra memória e outras conversas. O de agora fica como está."))
	w.options([]string{
		tr("On this machine, in Docker.", "Nesta máquina, no Docker."),
		tr("In a service: you paste the connection.", "Em um serviço: você cola a conexão."),
	})
	here := w.keepsData()
	choice, err := w.choose(ctx, tr("Which one?", "Qual?"), map[bool]string{true: "1", false: "2"}[here], "1", "2")
	if err != nil {
		return err
	}
	if choice == "1" {
		if err := dockerReady(ctx); err != nil {
			return err
		}
		if !here {
			w.set["JARVIS_CONTAINERS"] = strings.Trim(databaseContainer+","+w.set["JARVIS_CONTAINERS"], ",")
		}
		return inOrder(ctx, w.localDatabase, w.user)
	}
	if here {
		w.forgetContainer(databaseContainer)
		delete(w.set, "DATABASE_URL")
	}
	return inOrder(ctx, w.database, w.user)
}

// paint asks about making pictures, and first for what that needs.
func (w *wizard) paint(ctx context.Context) error {
	if w.set["JARVIS_WORKSPACE"] == "" {
		return errors.New(tr("it needs a folder to save the pictures; choose one in Files", "ele precisa de uma pasta para salvar as imagens; escolha uma em Arquivos"))
	}
	if w.set["NVIDIA_API_KEY"] == "" {
		if err := w.credential(ctx, "NVIDIA_API_KEY", tr("Key of build.nvidia.com:", "Chave de build.nvidia.com:")); err != nil {
			return err
		}
	}
	return w.painter(ctx)
}
