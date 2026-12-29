package browser

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
	"github.com/gustavoz65/jarvis-agent/internal/vault"
)

// saved is a vault with logins for the sites of the tests, which are not encrypted.
type saved map[string]vault.Login

func (s saved) List(context.Context, uuid.UUID) ([]vault.Login, error) {
	var list []vault.Login
	for _, l := range s {
		list = append(list, l)
	}
	return list, nil
}

func (s saved) Open(_ context.Context, _ uuid.UUID, name string) (vault.Login, vault.Secret, error) {
	l, ok := s[name]
	if !ok {
		return l, vault.Secret{}, apperr.NotFoundf("there is no login named %q", name)
	}
	return l, vault.Secret{Password: "p&ss 'word\" \\ ção", CodeKey: map[bool]string{true: "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"}[l.HasCode]}, nil
}

func open(t *testing.T, logins Logins, handler http.HandlerFunc) user {
	path := chrome(t)
	site := httptest.NewServer(handler)
	t.Cleanup(site.Close)
	b := New(path, func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, site.Listener.Addr().String())
	}, logins, slog.New(slog.DiscardHandler))
	t.Cleanup(b.Close)
	return newUser(t, b)
}

func (u user) assess(id string, args map[string]any) tools.Assessment {
	return u.tools[id].(tools.Assessor).Assess(u.t.Context(), u.call(id, args))
}

func TestDialogsWaitForTheAgent(t *testing.T) {
	t.Parallel()
	u := open(t, nil, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<title>D</title><p id=out>untouched</p>
			<button onclick="out.textContent = confirm('Delete everything?') ? 'deleted' : 'kept'">Delete</button>
			<button onclick="out.textContent = 'hello ' + prompt('Your name?') + (confirm('Sure?') ? ' sure' : ' unsure')">Name</button>`)
		if r.URL.Path == "/greedy" {
			fmt.Fprint(w, `<script>out.textContent = confirm("Stay?") ? "stayed" : "left"</script>`)
		}
	})
	page := u.must("browser.navigate", map[string]any{"url": "http://a.test/"})
	out := u.must("browser.click", map[string]any{"ref": ref(t, page, "Delete")})
	if !strings.Contains(out, "stopped") || !strings.Contains(out, "Delete everything?") || !strings.Contains(out, "d1") {
		t.Fatalf("the question was not reported: %s", out)
	}
	if _, err := u.do("browser.extract", nil); kind(err) != tools.KindConflict || !strings.Contains(err.Error(), "d1") {
		t.Errorf("reading a stopped page: %v", err)
	}
	if a := u.assess("browser.dialog", map[string]any{"dialog": "d1", "accept": true}); a.Verdict != permissions.Ask || !strings.Contains(a.Reason, "Delete everything?") {
		t.Errorf("accepting: %+v", a)
	}
	if a := u.assess("browser.dialog", map[string]any{"dialog": "d1", "accept": false}); a.Verdict != "" {
		t.Errorf("dismissing: %+v", a)
	}
	if _, err := u.do("browser.dialog", map[string]any{"dialog": "d9", "accept": true}); kind(err) != tools.KindConflict {
		t.Errorf("another dialog: %v", err)
	}
	if out = u.must("browser.dialog", map[string]any{"dialog": "d1", "accept": false}); !strings.Contains(out, "kept") {
		t.Errorf("dismissed: %s", out)
	}
	out = u.must("browser.click", map[string]any{"ref": ref(t, page, "Name")})
	if !strings.Contains(out, "Your name?") {
		t.Fatalf("prompt: %s", out)
	}
	if out = u.must("browser.dialog", map[string]any{"dialog": "d2", "accept": true, "text": "Zé"}); !strings.Contains(out, "Sure?") {
		t.Fatalf("the second question: %s", out)
	}
	if out = u.must("browser.dialog", map[string]any{"dialog": "d3", "accept": true}); !strings.Contains(out, "hello Zé sure") {
		t.Errorf("both answered: %s", out)
	}
	if out = u.must("browser.navigate", map[string]any{"url": "http://a.test/greedy"}); !strings.Contains(out, "Stay?") {
		t.Fatalf("a dialog while loading: %s", out)
	}
	if out = u.must("browser.dialog", map[string]any{"dialog": "d4", "accept": true}); !strings.Contains(out, "stayed") {
		t.Errorf("after loading: %s", out)
	}
}

func TestScriptsAndCommands(t *testing.T) {
	t.Parallel()
	u := open(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "secret-cookie", HttpOnly: true})
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<title>S</title><ul><li>1<li>2<li>3</ul><p id=width></p>`)
	})
	const site = "http://a.test"
	u.must("browser.navigate", map[string]any{"url": site})
	script := func(js string) (string, error) {
		return u.do("browser.script", map[string]any{"origin": site, "script": js})
	}
	for js, want := range map[string]string{
		`return [...document.querySelectorAll("li")].map((e) => +e.textContent)`: "[1,2,3]",
		`await new Promise((r) => setTimeout(r, 50)); return "done"`:             "done",
		`document.title = "x"`: "",
		`return null`:          "null",
		`alert("hi"); return {a: document.cookie}`: `{"a":""}`,
	} {
		if out, err := script(js); err != nil || !strings.HasSuffix(out, want) {
			t.Errorf("%s: %q, %v", js, out, err)
		}
	}
	if _, err := script(`return missing.thing`); kind(err) != tools.KindFailed || !strings.Contains(err.Error(), "missing is not defined") {
		t.Errorf("error of the script: %v", err)
	}
	if out, err := script(`return confirm("ok?")`); err != nil || !strings.Contains(out, "ok?") {
		t.Errorf("question of a script: %q %v", out, err)
	}
	u.must("browser.dialog", map[string]any{"dialog": "d1", "accept": false})
	if _, err := u.do("browser.script", map[string]any{"origin": "http://other.test", "script": "return 1"}); kind(err) != tools.KindConflict {
		t.Errorf("a script approved for another site: %v", err)
	}
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("contents-of-the-disk"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _ = script(fmt.Sprintf(`location.href = "file://%s"; await new Promise((r) => setTimeout(r, 300)); return document.body.innerText`, secret))
	if out := u.must("browser.extract", nil); strings.Contains(out, "contents-of-the-disk") {
		t.Error("a script read a file of the machine")
	}

	cdp := func(method string, params any) (string, error) {
		return u.do("browser.cdp", map[string]any{"origin": site, "method": method, "params": params})
	}
	if _, err := cdp("Emulation.setDeviceMetricsOverride", map[string]any{"width": 390, "height": 800, "deviceScaleFactor": 1, "mobile": true}); err != nil {
		t.Error(err)
	}
	if out, _ := script(`return screen.width`); out != "390" {
		t.Errorf("emulated width %s", out)
	}
	if out, err := cdp("Runtime.evaluate", map[string]any{"expression": "6*7"}); err != nil || !strings.Contains(out, "42") {
		t.Errorf("%s %v", out, err)
	}
	if _, err := cdp("Emulation.setDeviceMetricsOverride", map[string]any{"width": "wide"}); kind(err) != tools.KindFailed {
		t.Errorf("wrong parameters: %v", err)
	}
	for _, method := range []string{"Network.getAllCookies", "Network.getCookies", "Storage.getCookies", "Page.navigate", "DOM.setFileInputFiles", "Browser.close", "Target.createTarget", "Page.setDownloadBehavior",
		"Input.dispatchDragEvent", "IO.read", "Network.loadNetworkResource", "Fetch.enable", "Runtime.addBinding", "Tethering.bind", "SystemInfo.getInfo", "DOM", "Emulation"} {
		a := u.assess("browser.cdp", map[string]any{"origin": site, "method": method})
		if domainOnly := !strings.Contains(method, "."); a.Verdict != permissions.Deny && !domainOnly {
			t.Errorf("%s may be sent", method)
		}
	}
}

func TestLoginsStayHidden(t *testing.T) {
	t.Parallel()
	const password = "p&ss 'word\" \\ ção"
	got := make(chan string, 1)
	u := open(t, saved{"Shop": {Name: "Shop", Origin: "http://shop.test", Username: "ana@shop.test", HasCode: true}, "Bank": {Name: "Bank", Origin: "https://bank.test", Username: "ana"}},
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if r.URL.Path == "/in" {
				_ = r.ParseForm()
				got <- r.Form.Get("u") + "|" + r.Form.Get("p") + "|" + r.Form.Get("c")
				fmt.Fprintf(w, "<title>In</title><p>Welcome. You typed %s", strings.NewReplacer("&", "&amp;", "<", "&lt;").Replace(r.Form.Get("p")))
				return
			}
			fmt.Fprint(w, `<title>Log in</title><form action="/in"><input name=u placeholder="E-mail"><input name=p type=password placeholder="Password"><input name=c placeholder="Code"><button>Go</button></form>
				<iframe src="http://ads.test/frame"></iframe><script>let typed = ""; document.querySelector("[name=p]").addEventListener("input", (e) => { typed = e.target.value })</script>`)
		})
	page := u.must("browser.navigate", map[string]any{"url": "http://shop.test/"})
	if !strings.Contains(page, `"Shop" (user "ana@shop.test", with codes)`) || strings.Contains(page, "Bank") {
		t.Errorf("logins offered: %s", page)
	}
	fields := map[string]any{"name": "Shop", "user_ref": ref(t, page, "E-mail"), "password_ref": ref(t, page, "Password"), "code_ref": ref(t, page, "Code")}
	if _, err := u.do("browser.login", map[string]any{"name": "Bank", "password_ref": fields["password_ref"]}); kind(err) != tools.KindDenied {
		t.Errorf("the login of another site: %v", err)
	}
	if _, err := u.do("browser.login", map[string]any{"name": "Shop", "password_ref": fields["user_ref"]}); kind(err) != tools.KindConflict {
		t.Errorf("a password in an ordinary field: %v", err)
	}
	if out := u.must("browser.login", fields); !strings.Contains(out, `"Password" = "(filled)"`) || strings.Contains(out, password) {
		t.Errorf("filled: %s", out)
	}
	if out, err := u.do("browser.script", map[string]any{"origin": "http://shop.test", "script": `return typed + "/" + encodeURIComponent(typed).length`}); err != nil || !strings.HasPrefix(out, "[hidden]/") {
		t.Errorf("a script showed the password: %q %v", out, err)
	}
	if _, err := u.do("browser.script", map[string]any{"origin": "http://shop.test", "script": `throw new Error("it is " + typed)`}); err == nil || strings.Contains(err.Error(), "word") {
		t.Errorf("an error showed the password: %v", err)
	}
	fields["submit"] = true
	out := u.must("browser.login", fields)
	code, _ := vault.Code("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ", time.Now())
	if sent := <-got; sent != "ana@shop.test|"+password+"|"+code {
		t.Errorf("the site received %q", sent)
	}
	if !strings.Contains(out, "You typed [hidden]") || strings.Contains(out, "word") {
		t.Errorf("the page showed the password: %s", out)
	}
}
