package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/identity"
	"github.com/gustavoz65/jarvis-agent/internal/llm"
	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/repository/postgres"
	"github.com/gustavoz65/jarvis-agent/internal/security"
	"github.com/gustavoz65/jarvis-agent/internal/tools/code"
	terminalTool "github.com/gustavoz65/jarvis-agent/internal/tools/terminal"
	"github.com/gustavoz65/jarvis-agent/internal/weather"
)

// wizard asks what this machine needs to run the agent, and checks every answer before storing it.
type wizard struct {
	env environment
	*console
	set  map[string]string
	skip atomic.Pointer[context.CancelFunc] // what Ctrl-C ends instead of the setup, while it is set

	asleep map[string]error // the containers that did not start, and why
	limit  time.Duration    // of a test; zero is testLimit
}

func setup(ctx context.Context, env environment, args []string) error {
	ctx, leave := context.WithCancel(ctx)
	defer leave()
	w := &wizard{env: env, console: newConsole(env), set: maps.Clone(env.settings.values)}
	defer w.rest() // gives the cursor back, however this ends
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-interrupts:
				if skip := w.skip.Load(); skip != nil {
					(*skip)()
				} else {
					leave()
				}
			}
		}
	}()
	w.screen.start(app.Version)
	err := w.run(ctx, args)
	if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
		return errors.New(tr("setup was left; nothing was stored", "a configuração foi interrompida; nada foi gravado"))
	}
	return err
}

func (w *wizard) say(format string, a ...any) { w.printf(format+"\n", a...) }

// run goes through everything the first time. After that it shows what there is, to change one part.
func (w *wizard) run(ctx context.Context, words []string) error {
	if locked := w.env.settings.locked; locked != nil {
		w.failed(locked)
	}
	_, configured := w.set["DATABASE_URL"]
	if len(words) > 0 && w.value("DATABASE_URL") != "" { // a server has its settings in the environment
		configured = true
	}
	if configured || w.set["JARVIS_URL"] != "" {
		if len(words) > 0 {
			return w.changeOne(ctx, strings.Join(words, " "))
		}
		if all, err := w.panel(ctx); err != nil || !all {
			return err
		}
	}
	w.say(tr("This configures Jarvis on this machine. Enter accepts what is in brackets.\n", "Vamos configurar o Jarvis nesta máquina. Enter aceita o que está entre colchetes.\n"))
	step, err := w.start(ctx)
	if err != nil {
		return err
	}
	if err := step(ctx); err != nil {
		return err
	}
	if err := w.store(); err != nil {
		return err
	}
	w.say(tr("Type `jarvis` to talk, or `jarvis` and what you want.", "Digite `jarvis` para conversar, ou `jarvis` e o que você quer."))
	w.say(tr("`jarvis setup` again shows what works, and changes one part at a time.", "`jarvis setup` de novo mostra o que funciona, e muda uma parte de cada vez."))
	w.say(tr("`jarvis device add` connects a computer or a device of your home.", "`jarvis device add` conecta um computador ou um aparelho da sua casa."))
	return nil
}

// store writes the settings, and tells where they are.
func (w *wizard) store() error {
	exposed, err := w.env.settings.save(maps.Clone(w.set))
	if err != nil {
		return err
	}
	w.say(tr("\nStored in %s", "\nGravado em %s"), w.env.settings.path)
	if len(exposed) > 0 {
		w.say(tr("This system has no keychain, so these credentials are in that file, which only you can read: %s", "Este sistema não tem um cofre de senhas, então estas credenciais ficaram nesse arquivo, que só você pode ler: %s"), strings.Join(exposed, ", "))
	}
	return nil
}

// start asks where the processing and the data will be.
func (w *wizard) start(ctx context.Context) (func(context.Context) error, error) {
	w.options([]string{
		tr("Your own services: you paste the database connection and the key of the model.", "Seus serviços: você cola a conexão do banco e a chave do modelo."),
		tr("All on this machine: Docker runs the database, and the model too if you want.", "Tudo nesta máquina: o Docker roda o banco, e também o modelo se você quiser."),
		tr("A Jarvis server that is already running.", "Um servidor Jarvis que já está no ar."),
	})
	def := "1"
	if w.keepsData() {
		def = "2"
	} else if w.set["JARVIS_URL"] != "" {
		def = "3"
	}
	for {
		choice, err := w.choose(ctx, tr("Which one?", "Qual?"), def, "1", "2", "3")
		if err != nil {
			return nil, err
		}
		switch choice {
		case "1":
			return w.services, nil
		case "3":
			return w.server, nil
		}
		if err = w.docker(ctx); err == nil {
			return w.allLocal, nil
		}
		w.failed(err)
	}
}

func (w *wizard) failed(err error) {
	w.say(tr("That did not work: %v", "Não funcionou: %v"), printable(err.Error()))
}

func (w *wizard) choose(ctx context.Context, question, def string, options ...string) (string, error) {
	for {
		a, err := w.ask(ctx, fmt.Sprintf("%s [%s] ", question, def))
		if err != nil {
			return "", err
		}
		if a == "" {
			a = def
		}
		if slices.Contains(options, a) {
			return a, nil
		}
		w.say(tr("Answer one of: %s", "Responda uma destas: %s"), strings.Join(options, ", "))
	}
}

// text asks for some words. A yes accepts what is in brackets, as Enter does.
func (w *wizard) text(ctx context.Context, question, def string) (string, error) {
	if def != "" {
		question += " [" + def + "]"
	}
	a, err := w.ask(ctx, question+" ")
	if a == "" || def != "" && isYes(a) {
		a = def
	}
	return a, err
}

func (w *wizard) yes(ctx context.Context, question string, def bool) (bool, error) {
	hint := tr(" [y/N] ", " [s/N] ")
	if def {
		hint = tr(" [Y/n] ", " [S/n] ")
	}
	a, err := w.ask(ctx, question+hint)
	if a == "" {
		return def, err
	}
	return isYes(a), err
}

func isYes(s string) bool {
	return slices.Contains([]string{"y", "yes", "s", "sim"}, strings.ToLower(s))
}

// credential asks for a secret and keeps the stored one when the answer is empty.
func (w *wizard) credential(ctx context.Context, name, question string) error {
	if w.set[name] != "" {
		question += tr(" [keep the stored one]", " [manter a gravada]")
	}
	a, err := w.secret(ctx, question+" ")
	if a != "" {
		w.set[name] = a
		if w.interactive() { // nothing was shown while it was typed or pasted
			w.say(tr("  received, %d characters", "  recebido, %d caracteres"), utf8.RuneCountInString(a))
		}
	}
	return err
}

func (w *wizard) server(ctx context.Context) error {
	delete(w.set, "DATABASE_URL")
	delete(w.set, "JARVIS_CONTAINERS")
	for {
		base, err := w.text(ctx, tr("Address of the server:", "Endereço do servidor:"), w.set["JARVIS_URL"])
		if err != nil {
			return err
		}
		if err := w.credential(ctx, "JARVIS_TOKEN", tr("Token, from `jarvis token issue` on the server:", "Token, criado com `jarvis token issue` no servidor:")); err != nil {
			return err
		}
		w.set["JARVIS_URL"] = base
		if u, err := url.Parse(base); err == nil && u.Scheme == "http" && !loopback(u.Hostname()) {
			w.say(tr("Careful: with http the token and the conversation travel unprotected.", "Cuidado: com http o token e a conversa trafegam sem proteção."))
		}
		r, err := connect(func(name string) (string, bool) { v, ok := w.set[name]; return v, ok })
		if err == nil {
			var me identity.User
			if err = r.call(ctx, "GET", "/v1/me", nil, &me); err == nil {
				w.say(tr("Connected as %s.", "Conectado como %s."), printable(me.Name))
				return nil
			}
		}
		w.failed(err)
	}
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

// services uses a database and a model that run elsewhere.
func (w *wizard) services(ctx context.Context) error {
	delete(w.set, "JARVIS_CONTAINERS")
	return w.here(ctx, w.database, func(ctx context.Context) error {
		return inOrder(ctx, w.keepingReserve(w.model), w.reserveOfService)
	})
}

// allLocal keeps the data on this machine, and the processing too when the user wants.
func (w *wizard) allLocal(ctx context.Context) error {
	w.set["JARVIS_CONTAINERS"] = databaseContainer
	return w.here(ctx, w.localDatabase, func(ctx context.Context) error {
		return inOrder(ctx, w.keepingReserve(w.localModel), w.reserveOfService)
	})
}

func (w *wizard) here(ctx context.Context, database, model func(context.Context) error) error {
	delete(w.set, "JARVIS_URL")
	delete(w.set, "JARVIS_TOKEN")
	return inOrder(ctx, database, model, w.tools, w.media, w.user)
}

func inOrder(ctx context.Context, steps ...func(context.Context) error) error {
	for _, step := range steps {
		if err := step(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (w *wizard) modelAgain(ctx context.Context) error {
	if !w.keepsData() {
		return w.model(ctx)
	}
	if !strings.HasPrefix(w.set[visionSetting], "ollama:") {
		w.forgetContainer(modelContainer)
	}
	return w.localModel(ctx)
}

// keepsData tells that the database is in a container of this machine.
func (w *wizard) keepsData() bool { return w.starts(databaseContainer) }

// starts tells that a container starts with Jarvis.
func (w *wizard) starts(container string) bool {
	return slices.Contains(strings.Split(w.set["JARVIS_CONTAINERS"], ","), container)
}

func (w *wizard) database(ctx context.Context) error {
	w.heading(tr("Database", "Banco de dados"))
	w.say("%s", tr("Machines that use the same one share the memory and the conversations.", "Máquinas que usam o mesmo banco compartilham a memória e as conversas."))
	w.say("%s", tr("neon.tech has a free plan; copy its connection string.", "O neon.tech tem um plano gratuito; copie de lá a string de conexão."))
	for {
		before := w.set["DATABASE_URL"]
		if err := w.credential(ctx, "DATABASE_URL", tr("PostgreSQL connection string:", "String de conexão do PostgreSQL:")); err != nil {
			return err
		}
		err := w.prepare(ctx)
		if err == nil {
			return w.recover(ctx)
		}
		w.failed(err)
		w.set["DATABASE_URL"] = before
	}
}

// prepare creates the tables of Jarvis, which also proves that the database is usable.
func (w *wizard) prepare(ctx context.Context) error {
	w.busy(tr("preparing the database", "preparando o banco"))
	defer w.rest()
	err := w.withDatabase(ctx, func(s *postgres.Store) error { return app.Migrate(ctx, s, slog.New(slog.DiscardHandler)) })
	if err == nil {
		w.say("%s", tr("The database is ready.", "O banco está pronto."))
	}
	return err
}

func (w *wizard) localDatabase(ctx context.Context) error {
	w.heading(tr("Database", "Banco de dados"))
	if err := download(ctx, databaseImage, w.interactive()); err != nil {
		return err
	}
	w.busy(tr("starting the database", "subindo o banco"))
	address, err := ensureDatabase(ctx)
	w.rest()
	if err != nil {
		return err
	}
	w.set["DATABASE_URL"] = address
	return inOrder(ctx, w.prepare, w.recover)
}

func (w *wizard) localModel(ctx context.Context) error {
	w.heading(tr("Model", "Modelo"))
	w.options([]string{
		tr("On this machine, with Ollama. Nothing leaves it, but it needs memory, is slower without a graphics card, and downloads about 10 GB.",
			"Nesta máquina, com o Ollama. Nada sai dela, mas precisa de memória, é mais lento sem placa de vídeo e baixa uns 10 GB."),
		tr("From a service, with a key. Only the data stays here.", "De um serviço, com uma chave. Só os dados ficam aqui."),
	})
	def, stored := "1", "qwen3:8b"
	switch w.set["JARVIS_LLM_PROVIDER"] {
	case "":
	case "ollama":
		stored = or(w.set["JARVIS_LLM_MODEL"], stored)
	default:
		def = "2"
	}
	choice, err := w.choose(ctx, tr("Which one?", "Qual?"), def, "1", "2")
	if err != nil {
		return err
	}
	if choice == "2" {
		return w.model(ctx)
	}
	if err := download(ctx, modelImage, w.interactive()); err != nil {
		return err
	}
	w.busy(tr("starting Ollama", "subindo o Ollama"))
	address, err := ensureOllama(ctx)
	w.rest()
	if err != nil {
		return err
	}
	w.useContainer(modelContainer)
	w.set["JARVIS_LLM_PROVIDER"], w.set["OLLAMA_BASE_URL"] = "ollama", address
	w.set["JARVIS_LLM_CONTEXT_WINDOW"], w.set["JARVIS_LLM_MAX_OUTPUT_TOKENS"] = strconv.Itoa(localWindow), "8192"
	for {
		w.say("%s", tr("qwen3:8b takes 5 GB of disk and about 10 GB of memory; qwen3:4b, about half. Others are in ollama.com/library; it must support tools.",
			"O qwen3:8b ocupa 5 GB de disco e uns 10 GB de memória; o qwen3:4b, cerca de metade. Outros estão em ollama.com/library; precisa aceitar ferramentas (tools)."))
		name, err := w.text(ctx, tr("Model:", "Modelo:"), stored)
		if err != nil {
			return err
		}
		w.set["JARVIS_LLM_MODEL"] = name
		if err = pullModel(ctx, name, w.interactive()); err == nil {
			err = w.testModel(ctx, false)
		}
		if err == nil || errors.Is(err, errSkipped) {
			return nil
		}
		w.failed(explained(err))
	}
}

// errSkipped tells that the user did not wait for the end of the test.
var errSkipped = errors.New("skipped")

// watch does something that may take long, and that Ctrl-C skips.
func (w *wizard) watch(ctx context.Context, doing, slowly string, do func(context.Context) error) error {
	watched, skip := context.WithCancel(ctx)
	defer skip()
	w.skip.Store(&skip)
	defer w.skip.Store(nil)
	w.busy(doing)
	slow := time.AfterFunc(8*time.Second, func() { w.relabel(slowly) })
	err := do(watched)
	slow.Stop()
	w.rest()
	if watched.Err() != nil && ctx.Err() == nil {
		return errSkipped
	}
	return err
}

// docker makes Docker ready to be used.
func (w *wizard) docker(ctx context.Context) error {
	err := w.watch(ctx, tr("looking for Docker", "procurando o Docker"), tr("waiting for Docker. Ctrl-C gives up", "esperando o Docker. Ctrl-C desiste"), func(ctx context.Context) error {
		return wakeDocker(ctx, func() {
			w.say("%s", tr("Docker is closed. I am opening it; it may take two minutes.", "O Docker está fechado. Estou abrindo; pode levar dois minutos."))
		})
	})
	if errors.Is(err, errSkipped) {
		return asleep{err}
	}
	return err
}

// testModel sends one short message with the answers so far.
func (w *wizard) testModel(ctx context.Context, reserve bool) error {
	cfg, err := localConfig(environment{lookup: w.lookup})
	if err != nil {
		return err
	}
	route := cfg.LLM.Primary
	if reserve {
		route = cfg.LLM.Fallbacks[0]
	}
	err = w.watch(ctx, tr("waiting for the model", "esperando o modelo"),
		tr("still waiting: a big model may take a minute to start. Ctrl-C skips the test", "ainda esperando: um modelo grande pode levar um minuto para começar. Ctrl-C pula o teste"),
		func(ctx context.Context) error { return app.CheckModel(ctx, cfg.LLM, route) })
	switch {
	case errors.Is(err, errSkipped):
		w.say("%s", tr("Test skipped.", "Teste pulado."))
	case err == nil:
		w.say("%s", tr("The model answered.", "O modelo respondeu."))
	}
	return err
}

// explained says what the failure of a model means.
func explained(err error) error {
	var e *llm.Error
	if !errors.As(err, &e) {
		return err
	}
	detail := e.Message
	if e.Status != 0 {
		detail = strings.TrimSuffix(fmt.Sprintf("HTTP %d: %s", e.Status, e.Message), ": ")
	}
	return modelProblem(e.Kind, detail)
}

// suggested is the stored model, or the first suggestion that did not fail yet. It is empty when there is
// no other.
func suggested(stored string, suggestions, failed []string) string {
	for _, m := range append([]string{stored}, suggestions...) {
		if m != "" && !slices.Contains(failed, m) {
			return m
		}
	}
	return ""
}

func (w *wizard) withDatabase(ctx context.Context, f func(*postgres.Store) error) error {
	return w.within(ctx, 2*time.Minute, func(_ context.Context, s *postgres.Store) error { return f(s) })
}

func (w *wizard) model(ctx context.Context) error {
	w.heading(tr("Model", "Modelo"))
	delete(w.set, "JARVIS_LLM_CONTEXT_WINDOW") // the default is that of the first option
	delete(w.set, "JARVIS_LLM_MAX_OUTPUT_TOKENS")
	w.options([]string{
		tr("NVIDIA. Create a key at build.nvidia.com. Its endpoints are for prototyping: read the terms before sending personal data.",
			"NVIDIA. Crie uma chave em build.nvidia.com. Os endpoints são para prototipagem: leia os termos antes de enviar dado pessoal."),
		tr("Ollama on this machine. Nothing leaves it.", "Ollama nesta máquina. Nada sai dela."),
		tr("Another service compatible with the OpenAI API.", "Outro serviço compatível com a API da OpenAI."),
	})
	providers := []string{"nvidia", "ollama", "openai"}
	var failed []string
	for {
		before, stored := w.set["JARVIS_LLM_PROVIDER"], w.set["JARVIS_LLM_MODEL"]
		def := strconv.Itoa(max(slices.Index(providers, before), 0) + 1)
		choice, err := w.choose(ctx, tr("Which one?", "Qual?"), def, "1", "2", "3")
		if err != nil {
			return err
		}
		if choice != def || before == "" {
			stored = ""
		}
		var suggestions []string
		switch choice {
		case "1":
			w.set["JARVIS_LLM_PROVIDER"] = "nvidia"
			suggestions = []string{"nvidia/nemotron-3-ultra-550b-a55b", "moonshotai/kimi-k3.1-pro", "z-ai/glm-5.3-flash"}
			w.say("%s", tr("Every model of build.nvidia.com/models works here by its name. The big ones think longer; the flash ones answer sooner.", "Qualquer modelo de build.nvidia.com/models serve, pelo nome. Os grandes pensam mais; os flash respondem antes."))
			err = w.credential(ctx, "NVIDIA_API_KEY", tr("Key:", "Chave:"))
		case "2":
			w.set["JARVIS_LLM_PROVIDER"] = "ollama"
			suggestions = []string{"qwen3:8b"}
			w.set["JARVIS_LLM_CONTEXT_WINDOW"], w.set["JARVIS_LLM_MAX_OUTPUT_TOKENS"] = strconv.Itoa(localWindow), "8192"
			w.say(tr("Start it with OLLAMA_CONTEXT_LENGTH=%d; its default is too small for an agent.", "Inicie o Ollama com OLLAMA_CONTEXT_LENGTH=%d; o padrão dele é pequeno demais para um agente."), localWindow)
			w.set["OLLAMA_BASE_URL"], err = w.text(ctx, tr("Address:", "Endereço:"), or(w.set["OLLAMA_BASE_URL"], "http://localhost:11434/v1"))
		case "3":
			w.set["JARVIS_LLM_PROVIDER"] = "openai"
			if w.set["OPENAI_COMPAT_BASE_URL"], err = w.text(ctx, tr("Address, ending in /v1 for most services:", "Endereço, que termina em /v1 na maioria dos serviços:"), w.set["OPENAI_COMPAT_BASE_URL"]); err == nil {
				err = w.credential(ctx, "OPENAI_COMPAT_API_KEY", tr("Key:", "Chave:"))
			}
		}
		if err != nil {
			return err
		}
		if w.set["JARVIS_LLM_MODEL"], err = w.text(ctx, tr("Model:", "Modelo:"), or(suggested(stored, suggestions, failed), stored)); err != nil {
			return err
		}
		test, err := w.yes(ctx, tr("Send one short message to test it?", "Mandar uma mensagem curta para testar?"), true)
		if err != nil || !test {
			return err
		}
		question := tr("Change the answers?", "Mudar as respostas?")
		if err = w.testModel(ctx, false); err == nil {
			return nil
		} else if errors.Is(err, errSkipped) {
			question = tr("A model that is slow here is slow in the conversation too. Choose another?", "Um modelo que demora aqui demora também na conversa. Escolher outro?")
		} else {
			w.failed(explained(err))
		}
		if llm.KindOf(err) != llm.ErrAuth { // that is about the key
			failed = append(failed, w.set["JARVIS_LLM_MODEL"])
		}
		if again, err := w.yes(ctx, question, true); err != nil || !again {
			return err
		}
	}
}

func (w *wizard) lookup(name string) (string, bool) {
	if v, ok := w.set[name]; ok {
		return v, true
	}
	return w.env.settings.env(name)
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (w *wizard) tools(ctx context.Context) error {
	w.heading(tr("Tools", "Ferramentas"))
	w.say(tr("Whatever changes something asks you first, showing exactly what it will do.", "O que muda alguma coisa pede a sua permissão antes, mostrando exatamente o que vai fazer."))
	if err := inOrder(ctx, w.folder, w.commands, w.sandbox, w.search, w.browser, w.programs); err != nil {
		return err
	}
	if w.set[vaultKey] == "" {
		w.set[vaultKey] = security.NewKey()
	}
	return nil
}

func (w *wizard) folder(ctx context.Context) error {
	dir := w.set["JARVIS_WORKSPACE"]
	if home, err := os.UserHomeDir(); err == nil && dir == "" {
		dir = filepath.Join(home, "jarvis")
	}
	dir, err := w.text(ctx, tr("Folder where it may read and write files, `none` for no files:", "Pasta onde ele pode ler e escrever arquivos, `nenhuma` para nenhuma:"), dir)
	if err != nil {
		return err
	}
	delete(w.set, "JARVIS_WORKSPACE")
	if isNoName(dir) {
		w.set["JARVIS_TERMINAL_ENABLED"], w.set["JARVIS_TERMINAL_LOGINS"] = "false", "false"
		return nil
	}
	typed := dir
	if dir, err = filepath.Abs(expandHome(dir)); err == nil {
		err = os.MkdirAll(dir, 0o750)
	}
	if w.set["JARVIS_WORKSPACE"] = dir; dir != typed {
		w.say(tr("The folder is %s.", "A pasta é %s."), printable(dir))
	}
	return err
}

func (w *wizard) commands(ctx context.Context) error {
	had, logins := w.set["JARVIS_TERMINAL_ENABLED"] == "true", w.set["JARVIS_TERMINAL_LOGINS"] == "true"
	w.set["JARVIS_TERMINAL_ENABLED"], w.set["JARVIS_TERMINAL_LOGINS"] = "false", "false"
	if w.set["JARVIS_WORKSPACE"] == "" {
		w.say("%s", tr("Without a folder it does not run commands.", "Sem uma pasta ele não roda comandos."))
		return nil
	}
	if shell, _ := terminalTool.FindShell(); shell == "" {
		w.say("%s", tr("To run commands it needs Git for Windows, which brings the shell: winget install --id Git.Git -e. Then run jarvis setup again.",
			"Para rodar comandos ele precisa do Git for Windows, que traz o shell: winget install --id Git.Git -e. Depois rode jarvis setup de novo."))
		return nil
	}
	yes, err := w.yes(ctx, tr("May it run commands? They run as you, with your access to this machine.", "Ele pode rodar comandos? Eles rodam como você, com o seu acesso a esta máquina."), had)
	if err != nil || !yes {
		return err
	}
	logins, err = w.yes(ctx, tr("May those commands use your logins of git, gh and other programs? It needs that to send code to GitHub. You still approve each command.",
		"Esses comandos podem usar os seus logins do git, do gh e de outros programas? Ele precisa disso para enviar código ao GitHub. Você continua aprovando cada comando."), logins)
	w.set["JARVIS_TERMINAL_ENABLED"], w.set["JARVIS_TERMINAL_LOGINS"] = "true", strconv.FormatBool(logins)
	return err
}

func (w *wizard) browser(ctx context.Context) error {
	yes, err := w.yes(ctx, tr("May it use a browser? Needs Chrome or Chromium installed.", "Ele pode usar um navegador? Precisa do Chrome ou Chromium instalado."), w.set["JARVIS_BROWSER_ENABLED"] == "true")
	if err == nil {
		w.set["JARVIS_BROWSER_ENABLED"] = strconv.FormatBool(yes)
	}
	return err
}

// programs asks about those on the screen, which only Windows lets it use.
func (w *wizard) programs(ctx context.Context) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	yes, err := w.yes(ctx, tr("May it use the programs on the screen? What a window shows then goes to the model. It asks before clicking or typing.",
		"Ele pode usar os programas na tela? O que uma janela mostra vai então para o modelo. Ele pergunta antes de clicar ou digitar."), w.set["JARVIS_SCREEN_ENABLED"] == "true")
	if err == nil {
		w.set["JARVIS_SCREEN_ENABLED"] = strconv.FormatBool(yes)
	}
	return err
}

// sandbox offers scripts when this machine can isolate them.
func (w *wizard) sandbox(ctx context.Context) error {
	chosen, had := "", w.set["JARVIS_CODE_SANDBOX"] != ""
	if dockerReady(ctx) == nil {
		chosen = code.Docker
	} else if _, err := exec.LookPath(code.Bubblewrap); err == nil {
		chosen = code.Bubblewrap
	}
	delete(w.set, "JARVIS_CODE_SANDBOX")
	if chosen == "" {
		w.say("%s", tr("Scripts of its own need Docker running, to isolate them.", "Para rodar scripts próprios ele precisa do Docker aberto, que os isola."))
		return nil
	}
	yes, err := w.yes(ctx, tr("May it run Python scripts of its own? They run isolated, without network or your files.", "Ele pode rodar scripts Python próprios? Eles rodam isolados, sem rede e sem os seus arquivos."), had)
	if err != nil || !yes {
		return err
	}
	if chosen == code.Docker {
		cfg, err := localConfig(environment{lookup: w.lookup})
		if err == nil {
			err = download(ctx, cfg.Tools.CodeImage, w.interactive())
		}
		if err != nil {
			w.failed(err)
			return nil
		}
	}
	w.set["JARVIS_CODE_SANDBOX"] = chosen
	return nil
}

func expandHome(p string) string {
	if home, err := os.UserHomeDir(); err == nil && (p == "~" || strings.HasPrefix(p, "~/")) {
		return filepath.Join(home, p[1:])
	}
	return p
}

// user picks who talks from this machine, and lets that user use the tools chosen above.
func (w *wizard) user(ctx context.Context) error { return w.identify(ctx, false) }

// identify is user. With again it also asks how to treat a user who already said it.
func (w *wizard) identify(ctx context.Context, again bool) error {
	return w.withDatabase(ctx, func(s *postgres.Store) error {
		users, err := s.Users(ctx)
		if err != nil {
			return err
		}
		if len(users) == 0 {
			name := ""
			if u, err := user.Current(); err == nil {
				name = u.Username[strings.LastIndex(u.Username, `\`)+1:] // Windows puts the computer before it
			}
			if name, err = w.text(ctx, tr("\nWhat is your name?", "\nQual é o seu nome?"), name); err != nil {
				return err
			}
			u, err := identity.NewService(s).CreateUser(ctx, name, w.wanted())
			if err != nil {
				return err
			}
			w.set["JARVIS_USER"] = u.ID.String()
			return w.manners(ctx, s, u)
		}
		chosen := users[0]
		if len(users) > 1 {
			w.say(tr("The database has these users:", "O banco tem estes usuários:"))
			options, def := make([]string, len(users)), "1"
			for i, u := range users {
				options[i] = strconv.Itoa(i + 1)
				w.say("  %d. %s", i+1, printable(u.Name))
				if id, _ := uuid.Parse(w.set["JARVIS_USER"]); id == u.ID {
					def = options[i]
				}
			}
			n, err := w.choose(ctx, tr("Which one are you?", "Qual é você?"), def, options...)
			if err != nil {
				return err
			}
			i, _ := strconv.Atoi(n)
			chosen = users[i-1]
		}
		w.set["JARVIS_USER"] = chosen.ID.String()
		w.say(tr("You are %s.", "Você é %s."), printable(chosen.Name))
		if err := w.permit(ctx, s, chosen); err != nil {
			return err
		}
		if !again && chosen.Preferences[identity.Called] != "" {
			return nil // asked before; /profile changes it
		}
		return w.manners(ctx, s, chosen)
	})
}

// wanted are the permissions for what is turned on here.
func (w *wizard) wanted() []string {
	want := permissions.Defaults()
	if w.set["JARVIS_TERMINAL_ENABLED"] == "true" {
		want = append(want, permissions.TerminalExec)
	}
	if w.set["JARVIS_CODE_SANDBOX"] != "" {
		want = append(want, permissions.CodeRun)
	}
	if w.set["JARVIS_BROWSER_ENABLED"] == "true" {
		want = append(want, permissions.BrowserUse)
	}
	if w.set["JARVIS_SCREEN_ENABLED"] == "true" {
		want = append(want, permissions.ScreenControl)
	}
	return want
}

// permit lets the user use what is turned on here. The permissions belong to the user, on every machine;
// the settings of each machine still say which tools exist there.
func (w *wizard) permit(ctx context.Context, s *postgres.Store, u identity.User) error {
	want, had := w.wanted(), len(u.Permissions)
	for _, p := range []string{permissions.TerminalExec, permissions.CodeRun, permissions.BrowserUse, permissions.ScreenControl, permissions.MediaUse} {
		if slices.Contains(want, p) && !slices.Contains(u.Permissions, p) {
			u.Permissions = append(u.Permissions, p)
		}
	}
	if len(u.Permissions) == had {
		return nil
	}
	return s.SetUserPermissions(ctx, u.ID, u.Permissions)
}

// manners asks how to treat the user, and where they are.
func (w *wizard) manners(ctx context.Context, s *postgres.Store, u identity.User) error {
	prefs, err := w.profile(ctx, u.Preferences, (&weather.Service{HTTP: &http.Client{}, Base: w.env.value("JARVIS_WEATHER_URL")}).At)
	if err != nil {
		return err
	}
	return s.SetPreferences(ctx, u.ID, prefs)
}
