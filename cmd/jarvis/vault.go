package main

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"strings"

	"github.com/gustavoz65/jarvis-agent/internal/security"
	"github.com/gustavoz65/jarvis-agent/internal/vault"
)

const vaultKey = "JARVIS_VAULT_KEY"

func vaultCommand(ctx context.Context, env environment, args []string) error {
	f := newFlags(env, "vault")
	if err := f.Parse(args); err != nil {
		return err
	}
	args = f.Args()
	verb := ""
	if len(args) > 0 {
		verb = args[0]
	}
	adding := verb == "add" || verb == "novo"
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
	switch c := newConsole(env); {
	case len(args) == 0:
		return listLogins(ctx, r, c.screen)
	case adding && len(args) == 1:
		return addLogin(ctx, r, c)
	case (verb == "remove" || verb == "remover") && len(args) > 1:
		return r.call(ctx, http.MethodDelete, "/v1/logins/"+url.PathEscape(strings.Join(args[1:], " ")), nil, nil)
	}
	return errors.New(tr("\nvault                the saved logins\nvault add            save one\nvault remove NAME    forget one", "\nvault                 os logins guardados\nvault novo            guarda um\nvault remover NOME    esquece um"))
}

// ensureVaultKey creates the key of a machine that was configured before there was a vault.
func ensureVaultKey(env environment) error {
	if server, _ := env.lookup("JARVIS_URL"); server != "" {
		return nil // the key is that of the server
	}
	if key, _ := env.lookup(vaultKey); key != "" {
		return nil
	}
	if env.settings.locked != nil {
		return env.settings.locked
	}
	values := maps.Clone(env.settings.values)
	values[vaultKey] = security.NewKey()
	if _, err := env.settings.save(values); err != nil {
		return err
	}
	env.settings.values[vaultKey] = values[vaultKey]
	return nil
}

func listLogins(ctx context.Context, r *remote, s *screen) error {
	var found struct{ Data []vault.Login }
	if err := r.call(ctx, http.MethodGet, "/v1/logins", nil, &found); err != nil {
		return err
	}
	if len(found.Data) == 0 {
		s.printf("%s\n", tr("  No login is saved. Use vault add.", "  Nenhum login guardado. Use vault novo."))
	}
	for _, l := range found.Data {
		s.printf("  %s  %s  %s\n", accent.Render(printable(l.Name)), printable(l.Origin), muted.Render(printable(l.Username)))
	}
	return nil
}

func addLogin(ctx context.Context, r *remote, c *console) error {
	c.printf("%s\n\n", tr("  The agent will be able to fill this login on its site, with your approval. It never sees the password.", "  O agente vai poder preencher este login no site dele, com a sua aprovação. Ele nunca vê a senha."))
	var n vault.Request
	for _, q := range []struct {
		text string
		to   *string
		ask  func(context.Context, string) (string, error)
	}{
		{tr("Site, such as github.com: ", "Site, como github.com: "), &n.URL, c.ask},
		{tr("User name or e-mail: ", "Usuário ou e-mail: "), &n.Username, c.ask},
		{tr("Password: ", "Senha: "), &n.Password, c.secret},
		{tr("Key of the authenticator app, if the site uses one [none]: ", "Chave do aplicativo autenticador, se o site usar [nenhuma]: "), &n.CodeKey, c.secret},
		{tr("Name for this login [the site]: ", "Nome para este login [o site]: "), &n.Name, c.ask},
	} {
		answer, err := q.ask(ctx, q.text)
		if err != nil {
			return err
		}
		*q.to = answer
	}
	if n.Name == "" {
		n.Name = strings.TrimPrefix(n.URL, "https://")
	}
	var saved vault.Login
	if err := r.call(ctx, http.MethodPost, "/v1/logins", n, &saved); err != nil {
		return err
	}
	c.printf(tr("  Saved %s, for %s.\n", "  %s guardado, para %s.\n"), printable(saved.Name), printable(saved.Origin))
	return nil
}
