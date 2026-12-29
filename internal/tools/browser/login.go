package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
	"github.com/gustavoz65/jarvis-agent/internal/vault"
)

// login fills a form with what the user saved. The model chooses the login and the fields, and never
// sees the password.
type login struct{ b *Browser }

func (*login) Definition() tools.Definition {
	const ref = `{"type":"string","pattern":"^e[0-9]{1,3}$","description":"`
	return definition("browser.login", permissions.Write,
		"Fill a login form with a login the user saved for this site. The page lists the saved ones; you never see the password. Give the refs of the fields that are on the page now: sites often ask for the user name, the password and the code on different pages. "+
			"To save a login the user runs `jarvis vault add`. Never ask for a password in the conversation.",
		`{"type":"object","additionalProperties":false,"required":["name"],"minProperties":2,"properties":{
			"name":{"type":"string","maxLength":100},
			"user_ref":`+ref+`Field of the user name or e-mail"},
			"password_ref":`+ref+`Password field"},
			"code_ref":`+ref+`Field of the code of an authenticator app"},
			"submit":{"type":"boolean","description":"Press Enter afterwards"}}}`)
}

type loginArgs struct {
	Name     string `json:"name"`
	User     string `json:"user_ref"`
	Password string `json:"password_ref"`
	Code     string `json:"code_ref"`
	Submit   bool   `json:"submit"`
}

func (*login) Assess(_ context.Context, c tools.Call) tools.Assessment {
	var a loginArgs
	_ = c.Bind(&a) // validated before
	return tools.Assessment{Reason: fmt.Sprintf("log in with the saved login %q, on the site it was saved for", a.Name)}
}

// fillJS writes into one field and nowhere else, so nothing that takes the focus receives the text.
// Frameworks notice the change through the native setter and the events.
const fillJS = `(origin, selector, password, text) => {
  const e = document.querySelector(selector);
  if (location.origin !== origin || !e || e.tagName !== "INPUT" || (e.type === "password") !== password && password) return false;
  e.focus();
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(e, text);
  e.dispatchEvent(new InputEvent("input", { bubbles: true, inputType: "insertText" }));
  e.dispatchEvent(new Event("change", { bubbles: true }));
  return e.value === text;
}`

func (g *login) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	var a loginArgs
	if err := c.Bind(&a); err != nil {
		return tools.Result{}, err
	}
	t, err := g.b.tab(c.Principal.SessionID, false)
	if err != nil {
		return tools.Result{}, explain(err)
	}
	defer t.mu.Unlock()
	l, secret, err := g.b.logins.Open(ctx, c.Principal.UserID, a.Name)
	if err != nil {
		return tools.Result{}, explain(err)
	}
	if site := origin(t.view.URL); site != l.Origin {
		return tools.Result{}, tools.Failf(tools.KindDenied, "the login %q is for %s, and the open page is of %s", l.Name, l.Origin, site)
	}
	code := ""
	if a.Code != "" {
		if code, err = vault.Code(secret.CodeKey, time.Now()); err != nil {
			return tools.Result{}, tools.Failf(tools.KindNotFound, "the login %q has no key for codes", l.Name)
		}
	}
	return t.result(t.change(ctx, func() error {
		for _, f := range []struct {
			ref, what, text string
			secret          bool
		}{{a.User, "user name", l.Username, false}, {a.Password, "password", secret.Password, true}, {a.Code, "code", code, false}} {
			if f.ref == "" {
				continue
			}
			if f.text == "" {
				return tools.Failf(tools.KindNotFound, "the login %q has no %s", l.Name, f.what)
			}
			selector, err := t.use(ctx, f.ref)
			if err != nil {
				return err
			}
			if len(f.text) >= 4 && f.what != "user name" {
				t.hidden = append(t.hidden, f.text)
			}
			if err := t.fill(ctx, l.Origin, selector, f.text, f.secret); err != nil {
				return err
			}
		}
		if a.Submit {
			return t.do(ctx, chromedp.KeyEvent(kb.Enter))
		}
		return nil
	}), g.b.show(ctx, c, t))
}

func (t *tab) fill(ctx context.Context, origin, selector, text string, password bool) error {
	args, err := json.Marshal([]any{origin, selector, password, text})
	if err != nil {
		return err
	}
	ok, err := run(ctx, t, actionTime, chromedp.Evaluate[bool](fmt.Sprintf("(%s)(...%s)", fillJS, args)))
	if err == nil && !ok {
		field := "the field"
		if password {
			field = "the password field"
		}
		return tools.Failf(tools.KindConflict, "%s did not take the text; read the page again and check the refs", field)
	}
	if err != nil && strings.Contains(err.Error(), text) { // an error of the page may quote the script
		return tools.Failf(tools.KindFailed, "the page refused the text")
	}
	return err
}
