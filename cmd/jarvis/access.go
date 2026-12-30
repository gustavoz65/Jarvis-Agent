package main

import (
	"context"
	"maps"
	"net/http"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
)

// fullAccessSetting says that the actions the user would be asked about run without asking. The
// destructive ones still ask every time, and the agent's questions are still the user's to answer.
const fullAccessSetting = "JARVIS_FULL_ACCESS"

// autoApproves says whether full access answers an approval for this tool. A tool whose effect
// cannot be learned is taken as destructive, so it asks.
func (c *chatter) autoApproves(ctx context.Context, tool string) bool {
	if !c.fullAccess {
		return false
	}
	if c.effects == nil {
		var found struct {
			Data []struct {
				ID     string
				Effect permissions.Effect
			}
		}
		if err := c.api.call(ctx, http.MethodGet, "/v1/tools", nil, &found); err != nil {
			return false
		}
		c.effects = map[string]permissions.Effect{}
		for _, t := range found.Data {
			c.effects[t.ID] = t.Effect
		}
	}
	effect, ok := c.effects[tool]
	return ok && effect != permissions.Destructive
}

// toggleFullAccess turns full access on or off, also for the next conversations.
func (c *chatter) toggleFullAccess(context.Context) error {
	values := maps.Clone(c.env.settings.values)
	if c.fullAccess = !c.fullAccess; c.fullAccess {
		values[fullAccessSetting] = "true"
		c.printf("%s\n", tr("  Full access: actions run without asking, except destructive ones. /full turns it off.",
			"  Acesso total: as ações rodam sem perguntar, menos as destrutivas. /acesso desliga."))
	} else {
		delete(values, fullAccessSetting)
		c.printf("%s\n", tr("  Full access is off: actions that change something ask again.",
			"  Acesso total desligado: as ações que mudam algo voltam a perguntar."))
	}
	c.showStatus(0)
	err := c.env.settings.locked // then the choice is only for this conversation
	if err == nil {
		_, err = c.env.settings.save(values)
	}
	if err == nil {
		c.env.settings.values = values
	}
	return err
}
