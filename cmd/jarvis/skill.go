package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/gustavoz65/jarvis-agent/internal/skills"
)

// skillCommand shows the procedures that the agent wrote, which it only uses after the user agrees.
func skillCommand(ctx context.Context, env environment, args []string) error {
	verb, name := "", strings.Join(args, " ")
	verbs := map[string]string{"approve": "approve", "aprovar": "approve", "reject": "reject", "recusar": "reject", "remove": "remove", "remover": "remove"}
	if len(args) > 0 && verbs[args[0]] != "" {
		if verb, name = verbs[args[0]], strings.Join(args[1:], " "); name == "" {
			return errors.New(tr("\nskill                 the procedures it wrote\nskill NAME            read one\nskill approve NAME    let it use one\nskill reject NAME     or not\nskill remove NAME     stop using one",
				"\nskill                 os procedimentos que ele escreveu\nskill NOME            lê um\nskill aprovar NOME    deixa ele usar\nskill recusar NOME    ou não\nskill remover NOME    para de usar"))
		}
	}
	r, err := reach(ctx, env)
	if err != nil {
		return err
	}
	defer r.close()
	w := &wizard{env: env, console: newConsole(env)}
	var found struct{ Data []skills.Version }
	if err := r.call(ctx, http.MethodGet, "/v1/skills/versions", nil, &found); err != nil {
		return err
	}
	found.Data = slices.DeleteFunc(found.Data, func(v skills.Version) bool { return v.Status != skills.Draft && v.Status != skills.Active })
	if name == "" {
		if len(found.Data) == 0 {
			w.say("%s", tr("  It wrote none yet. When it learns something worth repeating, it proposes one, and you review it here.", "  Ele ainda não escreveu nenhum. Quando aprende algo que vale repetir, ele propõe, e você revisa aqui."))
		}
		for _, v := range found.Data {
			state := tr("in use", "em uso")
			if v.Status == skills.Draft {
				state = tr("waits for your review", "espera a sua revisão")
			}
			w.say("  %s  %s  %s", accent.Render(printable(v.Name)), printable(v.Description), muted.Render(state))
		}
		return nil
	}
	i := slices.IndexFunc(found.Data, func(v skills.Version) bool { // the newest comes first
		return v.Name == name && (verb == "" || (v.Status == skills.Draft) == (verb != "remove"))
	})
	if i < 0 {
		return fmt.Errorf(tr("there is no %q to do that with. `jarvis skill` lists what there is", "não há %q para isso. `jarvis skill` lista o que existe"), name)
	}
	v := found.Data[i]
	if verb == "remove" {
		return r.call(ctx, http.MethodDelete, "/v1/skills/"+v.SkillID.String(), nil, nil)
	}
	path := fmt.Sprintf("/v1/skills/%s/versions/%d", v.SkillID, v.Number)
	if verb != "reject" { // nobody agrees with a text without seeing it
		if err := r.call(ctx, http.MethodGet, path, nil, &v); err != nil {
			return err
		}
		w.say("%s  %s", accent.Render(printable(v.Name)), printable(v.Description))
		if v.Reason != "" {
			w.say("%s", muted.Render(printable(v.Reason)))
		}
		w.say("\n%s\n", printable(v.Content))
	}
	switch verb {
	case "":
		if v.Status == skills.Draft {
			w.say(tr("To let it use this: jarvis skill approve %s", "Para deixar ele usar: jarvis skill aprovar %s"), printable(v.Name))
		}
		return nil
	case "approve":
		if yes, err := w.yes(ctx, tr("Let the agent follow this?", "Deixar o agente seguir isso?"), false); err != nil || !yes {
			return err
		}
	}
	return r.call(ctx, http.MethodPost, path, map[string]string{"decision": verb}, nil)
}
