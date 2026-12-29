package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/security"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// dialog answers a question of the page.
type dialog struct{ b *Browser }

func (*dialog) Definition() tools.Definition {
	return definition("browser.dialog", permissions.Internal,
		"Answer a dialog of the page, which stays stopped until then. Dismissing it is always allowed; accepting it needs approval.",
		`{"type":"object","additionalProperties":false,"required":["dialog","accept"],"properties":{
			"dialog":{"type":"string","pattern":"^d[0-9]{1,6}$","description":"Such as d1, from the result that told about it"},
			"accept":{"type":"boolean"},
			"text":{"type":"string","maxLength":5000,"description":"Answer to a prompt"}}}`)
}

type dialogArgs struct {
	Dialog string
	Accept bool
	Text   string
}

func (d *dialog) Assess(_ context.Context, c tools.Call) tools.Assessment {
	var a dialogArgs
	_ = c.Bind(&a) // validated before
	if security.HasSecret(a.Text) {
		return tools.Assessment{Verdict: permissions.Deny, Reason: "the text seems to be a credential"}
	}
	if !a.Accept {
		return tools.Assessment{}
	}
	d.b.mu.Lock()
	t := d.b.tabs[c.Principal.SessionID]
	d.b.mu.Unlock()
	if t != nil {
		if q := t.question(); q != nil && q.id == a.Dialog {
			return tools.Assessment{Verdict: permissions.Ask, Reason: fmt.Sprintf("accept the dialog of the page: %q", q.message)}
		}
	}
	return tools.Assessment{Verdict: permissions.Ask, Reason: "accept a dialog of the page"}
}

func (d *dialog) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	var a dialogArgs
	if err := c.Bind(&a); err != nil {
		return tools.Result{}, err
	}
	t, err := d.b.any(c.Principal.SessionID, false)
	if err != nil {
		return tools.Result{}, explain(err)
	}
	defer t.mu.Unlock()
	t.talk.Lock()
	q := t.asked
	if q != nil && q.id == a.Dialog {
		t.asked = nil // the answer may bring the next question
	}
	t.talk.Unlock()
	if q == nil || q.id != a.Dialog {
		return tools.Result{}, tools.Failf(tools.KindConflict, "the dialog %s is not open", a.Dialog)
	}
	answer, cancel := context.WithTimeout(t.ctx, actionTime)
	defer cancel()
	if _, err := chromedp.Call(answer, page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: a.Accept, PromptText: a.Text}); err != nil {
		return tools.Result{}, explain(err)
	}
	if err = t.settle(ctx); err == nil {
		err = t.look(ctx)
	}
	return t.result(err, d.b.show(ctx, c, t))
}

const onSite = `"origin":{"type":"string","maxLength":300,"description":"Scheme and host of the open page, such as https://example.com. Nothing runs if the page is of another site by then"}`

// at returns the tab when its page is of the site that was approved.
func (b *Browser) at(ctx context.Context, c tools.Call, site string) (*tab, error) {
	t, err := b.tab(c.Principal.SessionID, false)
	if err != nil {
		return nil, err
	}
	now, err := run(ctx, t, actionTime, chromedp.Evaluate[string]("location.href"))
	if err == nil && origin(now) != strings.TrimSuffix(site, "/") {
		err = tools.Failf(tools.KindConflict, "the open page is of %s", origin(now))
	}
	if err != nil {
		t.mu.Unlock()
		return nil, err
	}
	return t, nil
}

// script runs JavaScript in the page.
type script struct{ b *Browser }

func (*script) Definition() tools.Definition {
	return definition("browser.script", permissions.Write,
		"Run JavaScript in the open page and return its value as JSON. It is the body of an async function: use return and await. For what the other browser tools cannot do, such as many steps at once or data that is not visible. The user reads the script before it runs.",
		`{"type":"object","additionalProperties":false,"required":["origin","script"],"properties":{`+onSite+`,"script":{"type":"string","minLength":1,"maxLength":50000}}}`)
}

type scriptArgs struct{ Origin, Script string }

func (*script) Assess(_ context.Context, c tools.Call) tools.Assessment {
	var a scriptArgs
	_ = c.Bind(&a) // validated before
	if security.HasSecret(a.Script) {
		return tools.Assessment{Verdict: permissions.Deny, Reason: "the script seems to carry a credential"}
	}
	return tools.Assessment{Reason: "run a script in the page of " + a.Origin}
}

func (x *script) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	var a scriptArgs
	if err := c.Bind(&a); err != nil {
		return tools.Result{}, err
	}
	t, err := x.b.at(ctx, c, a.Origin)
	if err != nil {
		return tools.Result{}, explain(err)
	}
	defer t.mu.Unlock()
	out, err := run(ctx, t, loadTime, chromedp.Evaluate[string](
		"(async () => {\n"+a.Script+"\n})().then((v) => v === undefined ? \"\" : typeof v === \"string\" ? v : JSON.stringify(v) ?? String(v))",
		func(p *runtime.EvaluateParams) { p.AwaitPromise = new(true) }))
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		err = tools.Failf(tools.KindTimeout, "the script did not end in %s", loadTime)
	}
	return t.result(err, func() string { return t.said() + out })
}

// command sends a command of the DevTools protocol.
type command struct{ b *Browser }

func (*command) Definition() tools.Definition {
	return definition("browser.cdp", permissions.Write,
		"Send a command of the Chrome DevTools Protocol to the open page, for what no other browser tool does: emulate a device, an accessibility tree, real mouse and key events, performance numbers. Commands that reach files, cookies, downloads or other tabs are refused.",
		`{"type":"object","additionalProperties":false,"required":["origin","method"],"properties":{`+onSite+`,
			"method":{"type":"string","pattern":"^[A-Z][A-Za-z]+\\.[a-z][A-Za-z]+$","description":"Such as Emulation.setDeviceMetricsOverride"},
			"params":{"type":"object"}}}`)
}

// commands lists what may be sent: a whole domain, or a method. The rest of the protocol opens files,
// reads the cookies, leaves the tab or changes the filter of the network.
var commands = []string{"Accessibility", "Animation", "Audits", "CSS", "DOMSnapshot", "Emulation", "Performance", "PerformanceTimeline",
	"DOM.describeNode", "DOM.enable", "DOM.disable", "DOM.focus", "DOM.getAttributes", "DOM.getBoxModel", "DOM.getContentQuads", "DOM.getDocument", "DOM.getNodeForLocation", "DOM.getOuterHTML",
	"DOM.performSearch", "DOM.getSearchResults", "DOM.querySelector", "DOM.querySelectorAll", "DOM.requestChildNodes", "DOM.resolveNode", "DOM.scrollIntoViewIfNeeded", "DOM.setAttributeValue", "DOM.setOuterHTML", "DOM.removeNode",
	"Input.dispatchKeyEvent", "Input.dispatchMouseEvent", "Input.dispatchTouchEvent", "Input.insertText", "Input.synthesizeScrollGesture", "Input.synthesizeTapGesture", "Input.synthesizePinchGesture",
	"Network.enable", "Network.disable", "Network.emulateNetworkConditions", "Network.setBlockedURLs", "Network.setCacheDisabled",
	"Page.enable", "Page.disable", "Page.getFrameTree", "Page.getLayoutMetrics", "Page.getNavigationHistory", "Page.getResourceTree", "Page.navigateToHistoryEntry", "Page.reload", "Page.stopLoading", "Page.bringToFront",
	"Runtime.callFunctionOn", "Runtime.evaluate", "Runtime.getProperties", "Runtime.releaseObject", "Runtime.enable", "Runtime.disable", "Runtime.getHeapUsage"}

type commandArgs struct {
	Origin string
	Method string
	Params json.RawMessage
}

func (*command) Assess(_ context.Context, c tools.Call) tools.Assessment {
	var a commandArgs
	_ = c.Bind(&a) // validated before
	domain, _, _ := strings.Cut(a.Method, ".")
	if !slices.Contains(commands, domain) && !slices.Contains(commands, a.Method) {
		return tools.Assessment{Verdict: permissions.Deny, Reason: a.Method + " reaches further than the page"}
	}
	if security.HasSecret(string(a.Params)) {
		return tools.Assessment{Verdict: permissions.Deny, Reason: "the command seems to carry a credential"}
	}
	return tools.Assessment{Reason: "send " + a.Method + " to the page of " + a.Origin}
}

func (m *command) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	var a commandArgs
	if err := c.Bind(&a); err != nil {
		return tools.Result{}, err
	}
	t, err := m.b.at(ctx, c, a.Origin)
	if err != nil {
		return tools.Result{}, explain(err)
	}
	defer t.mu.Unlock()
	if len(a.Params) == 0 {
		a.Params = json.RawMessage("{}")
	}
	out, err := run(ctx, t, loadTime, func(ctx context.Context, target *chromedp.Target) (json.RawMessage, error) {
		var out json.RawMessage
		err := target.Call(ctx, a.Method, a.Params, &out)
		return out, err
	})
	return t.result(err, func() string { return t.said() + string(out) })
}
