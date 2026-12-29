package browser

import (
	"context"

	"github.com/chromedp/chromedp"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// Eyes answers questions about pictures.
type Eyes interface {
	Look(ctx context.Context, picture []byte, question string) (string, error)
	Private() bool // pictures leave this machine, so the user decides
}

type sight struct{ b *Browser }

func (*sight) Definition() tools.Definition {
	return definition("browser.look", permissions.Read,
		"Take a picture of the open page and answer a question about it. For what the text of the page does not say: charts, images, layout.",
		`{"type":"object","additionalProperties":false,"required":["question"],"properties":{"question":{"type":"string","minLength":1,"maxLength":4000}}}`)
}

// Assess implements tools.Assessor.
func (s *sight) Assess(context.Context, tools.Call) tools.Assessment {
	if s.b.Eyes.Private() {
		return tools.Assessment{Verdict: permissions.Ask, Reason: "a picture of the page is sent as it is to the service of the model"}
	}
	return tools.Assessment{}
}

func (s *sight) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	var a struct{ Question string }
	if err := c.Bind(&a); err != nil {
		return tools.Result{}, err
	}
	t, err := s.b.tab(c.Principal.SessionID, false)
	if err != nil {
		return tools.Result{}, explain(err)
	}
	defer t.mu.Unlock()
	picture, err := run(ctx, t, actionTime, chromedp.CaptureScreenshot())
	answer := ""
	if err == nil {
		answer, err = s.b.Eyes.Look(ctx, picture, a.Question)
	}
	return t.result(err, func() string { return answer })
}
