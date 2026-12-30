package weather

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// Tool lets the agent ask for the weather.
type Tool struct {
	Service *Service
	Home    func(ctx context.Context, user uuid.UUID) (string, error) // the city of the user, or nothing
}

// Definition implements tools.Tool.
func (*Tool) Definition() tools.Definition {
	return tools.Definition{ID: "weather.now", Effect: permissions.Read, Location: tools.Remote, Concurrency: tools.Shared, Idempotent: true, Untrusted: true, Timeout: 40 * time.Second,
		Permissions: []string{permissions.NetFetch},
		Description: "The weather of a city now and in the next days. Without a place, it is the city of the user.",
		Parameters: `{"type":"object","additionalProperties":false,"properties":{
			"place":{"type":"string","maxLength":200,"description":"City, and its state or country when there are others with the name: Paris, Texas"},
			"days":{"type":"integer","minimum":1,"maximum":7,"description":"Of forecast, with today. Default 2"}}}`}
}

// Execute implements tools.Tool.
func (t *Tool) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	a := struct {
		Place string
		Days  int
	}{Days: 2}
	if err := c.Bind(&a); err != nil {
		return tools.Result{}, err
	}
	if a.Place == "" {
		home, err := t.Home(ctx, c.Principal.UserID)
		if err != nil {
			return tools.Result{}, err
		}
		if a.Place = home; home == "" {
			return tools.Result{}, tools.Failf(tools.KindInvalidArguments, "the user did not say their city yet; ask which one, or tell them that `/profile` in the conversation keeps it")
		}
	}
	r, err := t.Service.At(ctx, a.Place)
	if err != nil {
		return tools.Result{}, err
	}
	r.Days = r.Days[:min(len(r.Days), a.Days)]
	return tools.JSON(r), nil
}
