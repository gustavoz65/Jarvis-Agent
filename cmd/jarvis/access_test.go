package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeAgent answers what approve asks the server, and keeps the decisions it was sent.
func fakeAgent(t *testing.T) (*httptest.Server, map[string]string) {
	t.Helper()
	var mu sync.Mutex
	decided := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/tools":
			_, _ = io.WriteString(w, `{"data":[{"id":"screen.act","effect":"write"},{"id":"fs.delete","effect":"destructive"}]}`)
		case r.URL.Path == "/v1/approvals":
			_, _ = io.WriteString(w, `{"data":[`+
				`{"id":"00000000-0000-0000-0000-000000000001","kind":"action","run_id":"00000000-0000-0000-0000-0000000000aa","tool":"screen.act","arguments":{"action":"click"},"reason":"clica","status":"pending"},`+
				`{"id":"00000000-0000-0000-0000-000000000002","kind":"action","run_id":"00000000-0000-0000-0000-0000000000aa","tool":"fs.delete","arguments":{"path":"a"},"reason":"apaga","status":"pending"},`+
				`{"id":"00000000-0000-0000-0000-000000000003","kind":"action","run_id":"00000000-0000-0000-0000-0000000000aa","tool":"new.tool","arguments":{},"reason":"novo","status":"pending"},`+
				`{"id":"00000000-0000-0000-0000-000000000004","kind":"action","run_id":"00000000-0000-0000-0000-0000000000aa","tool":"screen.act","arguments":{},"reason":"deletes a directory tree","destroys":true,"status":"pending"}]}`)
		case strings.HasPrefix(r.URL.Path, "/v1/approvals/"):
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			decided[strings.TrimPrefix(r.URL.Path, "/v1/approvals/")] = body["decision"]
			mu.Unlock()
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, decided
}

func approver(srv *httptest.Server, input string, full bool) (*chatter, *bytes.Buffer) {
	var out bytes.Buffer
	c := &chatter{
		console:    &console{screen: newScreen(&out), in: strings.NewReader(input)},
		api:        &remote{base: srv.URL, token: "t", http: srv.Client(), log: slog.New(slog.DiscardHandler), close: func() {}},
		fullAccess: full,
	}
	return c, &out
}

// With full access, what is not destructive runs without asking; destructive and unknown tools ask.
func TestFullAccessApprovesWhatIsNotDestructive(t *testing.T) {
	srv, decided := fakeAgent(t)
	c, out := approver(srv, "n\nn\nn\n", true)
	if err := c.approve(t.Context(), "00000000-0000-0000-0000-0000000000aa"); err != nil {
		t.Fatal(err)
	}
	if decided["00000000-0000-0000-0000-000000000001"] != "approve" {
		t.Errorf("screen.act = %q, want approve without asking", decided["00000000-0000-0000-0000-000000000001"])
	}
	for _, id := range []string{"00000000-0000-0000-0000-000000000002", "00000000-0000-0000-0000-000000000003", "00000000-0000-0000-0000-000000000004"} {
		if decided[id] != "deny" {
			t.Errorf("%s = %q, want the user's answer (deny)", id, decided[id])
		}
	}
	if got := strings.Count(out.String(), "Allow?"); got != 3 {
		t.Errorf("asked %d times, want 3:\n%s", got, out.String())
	}
	if !strings.Contains(out.String(), "approved by full access") {
		t.Errorf("the automatic approval is not shown:\n%s", out.String())
	}
}

// Without full access everything is asked, as before.
func TestWithoutFullAccessEverythingAsks(t *testing.T) {
	srv, decided := fakeAgent(t)
	c, out := approver(srv, "y\nn\nn\nn\n", false)
	if err := c.approve(t.Context(), "00000000-0000-0000-0000-0000000000aa"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(out.String(), "Allow?"); got != 4 || decided["00000000-0000-0000-0000-000000000001"] != "approve" {
		t.Errorf("asked %d times, decisions %v", got, decided)
	}
}
