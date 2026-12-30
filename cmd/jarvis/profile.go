package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
	"github.com/gustavoz65/jarvis-agent/internal/identity"
	"github.com/gustavoz65/jarvis-agent/internal/weather"
)

// profile asks how to treat the user and where they live. at looks a city up.
func (c *console) profile(ctx context.Context, before map[string]string, at func(ctx context.Context, city string) (weather.Report, error)) (map[string]string, error) {
	prefs := maps.Clone(before)
	if prefs == nil {
		prefs = map[string]string{}
	}
	question := func(text, now string) (string, error) {
		if now != "" {
			text += " [" + printable(now) + "]"
		}
		if c.rich {
			text = "\n  " + text
		}
		a, err := c.ask(ctx, text+" ")
		if a == "" {
			a = now
		}
		return a, err
	}
	called := prefs[identity.Called]
	if called == "" {
		called = tr("sir", "senhor")
	}
	called, err := question(tr("How should it address you? (sir, madam, your name)", "Como ele deve tratar você? (senhor, senhora, seu nome)"), called)
	if err != nil {
		return nil, err
	}
	prefs[identity.Called] = called
	for {
		city, err := question(tr("Your city, for the time and the weather (from open-meteo.com)? Enter leaves it out.", "Sua cidade, para a hora e o clima (de open-meteo.com)? Enter pula."), prefs[identity.Place])
		if err != nil || city == "" {
			return prefs, err
		}
		r, err := at(ctx, city)
		if err != nil {
			c.printf(tr("  That did not work: %v\n", "  Não funcionou: %v\n"), printable(err.Error()))
			if !errors.Is(err, apperr.ErrNotFound) && !c.interactive() {
				return prefs, nil
			}
			delete(prefs, identity.Place)
			continue
		}
		prefs[identity.Place], prefs[identity.TimeZone] = r.Place, r.TimeZone
		c.printf("  %s. %s\n", printable(r.Place), sky(r))
		return prefs, nil
	}
}

// profile changes the preferences of the user during a conversation.
func (c *chatter) changeProfile(ctx context.Context) error {
	var me identity.User
	if err := c.api.call(ctx, http.MethodGet, "/v1/me", nil, &me); err != nil {
		return err
	}
	prefs, err := c.profile(ctx, me.Preferences, c.api.weather)
	if err != nil {
		return err
	}
	if err := c.api.call(ctx, http.MethodPut, "/v1/me/preferences", map[string]any{"preferences": prefs}, nil); err != nil {
		return err
	}
	c.session = "" // the instructions of this one are already written
	c.printf("%s\n", fmt.Sprintf(tr("  Noted, %s. It counts from now on, in a new conversation.", "  Anotado, %s. Vale a partir de agora, em uma conversa nova."), printable(prefs[identity.Called])))
	return nil
}

func (r *remote) weather(ctx context.Context, city string) (weather.Report, error) {
	var out weather.Report
	return out, r.call(ctx, http.MethodGet, "/v1/weather?place="+url.QueryEscape(city), nil, &out)
}
