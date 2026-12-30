package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
)

func rulePath(rule string) string { return "/v1/tools/" + url.PathEscape(rule) + "/policy" }

// rulesCommand shows what the user decided once and for all, and takes it back.
func rulesCommand(ctx context.Context, env environment, args []string) error {
	r, err := reach(ctx, env)
	if err != nil {
		return err
	}
	defer r.close()
	s := newConsole(env).screen
	switch {
	case len(args) == 0:
	case len(args) > 1 && (args[0] == "remove" || args[0] == "remover"):
		return r.call(ctx, http.MethodDelete, rulePath(strings.Join(args[1:], " ")), nil, nil)
	default:
		return errors.New(tr("\nrules                the rules you made\nrules remove RULE    go back to asking", "\nrules                 as regras que você criou\nrules remover REGRA   volta a perguntar"))
	}
	var found struct{ Data []permissions.Rule }
	if err := r.call(ctx, http.MethodGet, "/v1/policies", nil, &found); err != nil {
		return err
	}
	if len(found.Data) == 0 {
		s.printf("%s\n", tr("  No rule. Answer \"always\" when the agent asks to make one.", "  Nenhuma regra. Responda \"sempre\" quando o agente perguntar para criar uma."))
	}
	verdicts := map[permissions.Verdict]string{permissions.Allow: tr("runs without asking", "roda sem perguntar"), permissions.Ask: tr("asks", "pergunta"), permissions.Deny: tr("never runs", "nunca roda")}
	for _, rule := range found.Data {
		tool, _, _ := strings.Cut(rule.ToolID, ":") // what follows is what the rule is for, such as a device
		s.printf("  %s  %s\n", accent.Render(printable(rule.ToolID)), muted.Render(toolName(tool)+" · "+verdicts[rule.Verdict]))
	}
	return nil
}
