package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"mvdan.cc/sh/v3/shell"

	"github.com/gustavoz65/jarvis-agent/internal/connections"
)

// slow is the limit for the first contact: a program may have to be downloaded.
const slow = 150 * time.Second

func connectionCommand(ctx context.Context, env environment, args []string) error {
	verb := ""
	if len(args) > 0 {
		verb, args = args[0], args[1:]
	}
	adding := verb == "add" || verb == "nova"
	if adding {
		if err := ensureVaultKey(env); err != nil {
			return err
		}
	}
	r, err := reach(ctx, env)
	if err != nil {
		return err
	}
	defer r.close()
	w := &wizard{env: env, console: newConsole(env)}
	path := "/v1/connections/" + url.PathEscape(strings.Join(args, " "))
	switch {
	case adding:
		return w.connect(ctx, r, args)
	case verb == "":
		return listConnections(ctx, r, w.screen)
	case len(args) == 0:
	case verb == "remove" || verb == "remover":
		return r.call(ctx, http.MethodDelete, path, nil, nil)
	case verb == "refresh" || verb == "atualizar":
		var c connections.Connection
		if err := r.callWithin(ctx, slow, http.MethodPost, path+"/refresh", nil, &c); err != nil {
			return err
		}
		w.offered(c)
		return nil
	}
	return errors.New(tr("\nconnection                     the connected services\nconnection add [ADDRESS|COMMAND]  connect one\nconnection refresh NAME        look again at what it does\nconnection remove NAME         forget it and its credentials",
		"\nconnection                        os serviços conectados\nconnection nova [ENDEREÇO|COMANDO]  conecta um\nconnection atualizar NOME         olha de novo o que ele faz\nconnection remover NOME           esquece o serviço e as credenciais"))
}

func listConnections(ctx context.Context, r *remote, s *screen) error {
	var found struct{ Data []connections.Connection }
	if err := r.call(ctx, http.MethodGet, "/v1/connections", nil, &found); err != nil {
		return err
	}
	if len(found.Data) == 0 {
		s.printf("%s\n", tr("  No service is connected. Use connection add.", "  Nenhum serviço conectado. Use connection nova."))
	}
	for _, c := range found.Data {
		s.printf("  %s  %s  %s\n", accent.Render(c.Name), printable(c.Target), muted.Render(fmt.Sprintf(tr("%d tools", "%d ferramentas"), len(c.Tools))))
	}
	return nil
}

// connect asks for a service that speaks MCP and its credentials, tries it and stores it.
func (w *wizard) connect(ctx context.Context, r *remote, args []string) (err error) {
	target := strings.Join(args, " ")
	if target == "" {
		w.say("%s", tr("Any service that speaks MCP: Home Assistant, GitHub, Notion and many others. Its documentation gives an address or a command.",
			"Qualquer serviço que fale MCP: Home Assistant, GitHub, Notion e muitos outros. A documentação dele dá um endereço ou um comando."))
		if target, err = w.text(ctx, tr("Address or command:", "Endereço ou comando:"), ""); err != nil {
			return err
		}
	}
	var n connections.Request
	switch {
	case strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://"):
		n.URL = target
		err = w.credentials(ctx, &n)
	case len(args) > 1:
		n.Command = args
		err = w.variables(ctx, &n)
	default:
		if n.Command, err = shell.Fields(target, func(string) string { return "" }); err == nil {
			err = w.variables(ctx, &n)
		}
	}
	if err != nil {
		return err
	}
	for !connections.ValidName(n.Name) {
		if n.Name != "" {
			w.say("%s", tr("Only letters without accents, numbers, - and _.", "Só letras sem acento, números, - e _."))
		}
		if n.Name, err = w.text(ctx, tr("Name for it, as you will call it:", "Nome para ele, como você vai chamar:"), suggestedName(n.Access)); err != nil {
			return err
		}
		n.Name = strings.ToLower(n.Name)
	}
	if n.TrustReads, err = w.yes(ctx, tr("Let the agent read from it without asking? The service itself says which of its actions only read. The others ask.",
		"Deixar o agente consultar sem perguntar? É o próprio serviço que diz quais ações dele só leem. As outras perguntam."), true); err != nil {
		return err
	}
	w.busy(tr("connecting", "conectando"))
	var c connections.Connection
	err = r.callWithin(ctx, slow, http.MethodPost, "/v1/connections", n, &c)
	w.rest()
	if err != nil {
		return err
	}
	w.offered(c)
	w.say("%s", tr("Open a new conversation and ask.", "Abra uma conversa nova e peça."))
	return nil
}

func (w *wizard) offered(c connections.Connection) {
	w.say(tr("%s is connected, with %d tools:", "%s está conectado, com %d ferramentas:"), accent.Render(c.Name), len(c.Tools))
	const shown = 12
	for i, t := range c.Tools {
		if i == shown {
			w.say("  %s", muted.Render(fmt.Sprintf(tr("and %d more", "e mais %d"), len(c.Tools)-shown)))
			break
		}
		kind := tr("asks first", "pergunta antes")
		if t.Reads && c.TrustReads {
			kind = tr("only reads", "só consulta")
		}
		w.say("  %s  %s", printable(t.Name), muted.Render(kind))
	}
}

// credentials asks how to sign in to an address, when it needs that.
func (w *wizard) credentials(ctx context.Context, n *connections.Request) error {
	def := "3"
	if needs, err := connections.NeedsSignIn(ctx, n.URL); err != nil {
		w.failed(err)
	} else if needs {
		def = "1"
	}
	w.options([]string{
		tr("Sign in with the browser.", "Entrar pelo navegador."),
		tr("Paste a token that you created there.", "Colar um token que você criou lá."),
		tr("It needs no sign-in.", "Ele não pede login."),
	})
	for {
		choice, err := w.choose(ctx, tr("How does it know that it is you?", "Como ele sabe que é você?"), def, "1", "2", "3")
		if err != nil || choice == "3" {
			return err
		}
		if choice == "2" {
			token, err := w.secret(ctx, "Token: ")
			n.Headers = map[string]string{"Authorization": "Bearer " + strings.TrimSpace(token)}
			return err
		}
		login, err := w.signIn(ctx, n.URL)
		if err == nil {
			n.Login = &login
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		w.failed(err)
		def = "2" // some services only accept programs that they know
	}
}

func (w *wizard) signIn(ctx context.Context, address string) (connections.Login, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	defer w.rest()
	return connections.SignIn(ctx, address, func(page string) {
		w.say(tr("Opening the browser. If nothing opens, go to:\n%s", "Abrindo o navegador. Se nada abrir, acesse:\n%s"), printable(page))
		_ = openPage(ctx, page)
		w.busy(tr("waiting for the browser", "esperando o navegador"))
	}, tr("Done. You can close this page and go back to the terminal.", "Pronto. Pode fechar esta página e voltar ao terminal."))
}

// openPage shows a page in the browser of the user.
func openPage(ctx context.Context, page string) error {
	if u, err := url.Parse(page); err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("not a page") // it came from outside, and could name a program
	}
	open := map[string][]string{"windows": {"rundll32", "url.dll,FileProtocolHandler"}, "darwin": {"open"}}[runtime.GOOS]
	if open == nil {
		open = []string{"xdg-open"}
	}
	cmd := exec.CommandContext(context.WithoutCancel(ctx), open[0], append(open[1:], page)...) //nolint:gosec // an address, checked above
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }() // it may be the browser itself, which stays open
	return nil
}

var variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// variables asks for the credentials of a program, which it reads from its environment.
func (w *wizard) variables(ctx context.Context, n *connections.Request) error {
	n.Env = map[string]string{}
	for {
		name, err := w.text(ctx, tr("Variable with a key that it needs, such as GITHUB_TOKEN:", "Variável com uma chave de que ele precisa, como GITHUB_TOKEN:"), tr("none", "nenhuma"))
		if err != nil || name == tr("none", "nenhuma") {
			return err
		}
		if !variableName.MatchString(name) {
			w.say("%s", tr("Only the name of the variable. Its value comes next.", "Só o nome da variável. O valor vem em seguida."))
			continue
		}
		if n.Env[name], err = w.secret(ctx, name+": "); err != nil {
			return err
		}
	}
}

// suggestedName is the most telling word of an address or a command.
func suggestedName(a connections.Access) string {
	words := a.Command
	if a.URL != "" {
		u, _ := url.Parse(a.URL)
		words = strings.Split(u.Hostname(), ".")
	}
	name := "service"
	found := ""
	for _, word := range words {
		word = strings.ToLower(word[strings.LastIndexAny(word, "/@")+1:])
		if len(word) > len(found) && regexp.MustCompile(`^[a-z][a-z0-9_-]*$`).MatchString(word) {
			name, found = word, word
		}
	}
	return name
}
