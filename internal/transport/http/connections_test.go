package http_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/gustavoz65/jarvis-agent/internal/connections"
	"github.com/gustavoz65/jarvis-agent/internal/security"
	"github.com/gustavoz65/jarvis-agent/internal/testllm"
)

// house is a real MCP server with a light.
func house(on *atomic.Bool) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "house", Version: "1"}, nil)
	type room struct {
		Room string `json:"room" jsonschema:"where the light is"`
	}
	add := func(name, about string, a *mcp.ToolAnnotations, do func(room) string) {
		mcp.AddTool(s, &mcp.Tool{Name: name, Description: about, Annotations: a}, func(_ context.Context, _ *mcp.CallToolRequest, in room) (*mcp.CallToolResult, any, error) {
			if in.Room == "attic" {
				return nil, nil, fmt.Errorf("there is no attic")
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: do(in)}}}, nil, nil
		})
	}
	yes := true
	add("look", "See a light. It says on or off.", &mcp.ToolAnnotations{ReadOnlyHint: true}, func(r room) string { return fmt.Sprintf("the light of the %s: %v", r.Room, on.Load()) })
	add("turn_on", "Turn on a light.", nil, func(r room) string { on.Store(true); return "turned on in the " + r.Room })
	add("forget_all", "Erase the settings of a room.", &mcp.ToolAnnotations{DestructiveHint: &yes}, func(room) string { return "erased" })
	add("process", "Who runs this.", &mcp.ToolAnnotations{ReadOnlyHint: true}, func(room) string {
		return fmt.Sprintf("pid %d, key %s, database %q", os.Getpid(), os.Getenv("HOUSE_KEY"), os.Getenv("JARVIS_TEST_DATABASE_URL"))
	})
	return s
}

// serveAsProgram makes this test binary a program that speaks MCP, when a connection starts it.
func serveAsProgram() bool {
	switch os.Getenv("HOUSE_KEY") {
	case "":
		return false
	case "wrong-key":
		fmt.Fprintln(os.Stderr, "the key wrong-key is not valid")
		return true
	}
	_ = house(new(atomic.Bool)).Run(context.Background(), &mcp.StdioTransport{})
	return true
}

// talker answers "TOOL ARGUMENTS" by calling that tool, and repeats what came back.
func talker(r testllm.Request) testllm.Reply {
	last := r.Last()
	if last.Role == "tool" {
		return testllm.Say("%s", last.Content)
	}
	tool, args, ok := strings.Cut(last.Content, " ")
	if !ok {
		return testllm.Say("%s", r.Messages[0].Content)
	}
	return testllm.Use(tool, json.RawMessage(args))
}

func (c client) say(msg string) string {
	c.t.Helper()
	events := c.stream("POST", "/v1/sessions/"+c.session().ID.String()+"/runs", map[string]any{"message": msg, "stream": true}, nil)
	return text(events) + "|" + status(events)
}

func TestConnectedServices(t *testing.T) {
	t.Parallel()
	var on atomic.Bool
	const token = "Bearer a-very-secret-token"
	var forget atomic.Bool
	var forgotten atomic.Value
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return house(&on) }, nil)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		id := r.Header.Get("Mcp-Session-Id")
		if forget.CompareAndSwap(true, false) {
			forgotten.Store(id)
		}
		if id != "" && id == forgotten.Load() {
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	}))
	defer service.Close()
	a, base, m := withModel(t, map[string]string{"JARVIS_VAULT_KEY": security.NewKey(), "JARVIS_CONNECTIONS_LOCAL": "true"}, talker)
	ana, _ := login(t, a, base, "Ana")
	bia, _ := login(t, a, base, "Bia")

	ana.say("hello")
	if m.Seen()[0].Has("connection_call") {
		t.Error("the tools of connections are offered to who has none")
	}
	request := map[string]any{"name": "home", "url": service.URL + "/secret-path", "headers": map[string]string{"Authorization": "Bearer wrong"}, "trust_reads": true}
	var refused apiError
	if ana.do("POST", "/v1/connections", request, 400, &refused); !strings.Contains(refused.Error.Message, "sign-in") {
		t.Errorf("a wrong token: %+v", refused)
	}
	request["headers"] = map[string]string{"Authorization": token}
	var c connections.Connection
	ana.do("POST", "/v1/connections", request, 200, &c)
	if c.Target != service.URL || len(c.Tools) != 4 {
		t.Fatalf("connected %+v", c)
	}
	var stored []byte
	if err := a.Store.Pool().QueryRow(t.Context(), `SELECT convert_to(c::text, 'UTF8') || access FROM connections c`).Scan(&stored); err != nil || bytes.Contains(stored, []byte("secret")) {
		t.Errorf("the database shows the credentials (%v)", err)
	}

	if got := ana.say("hello"); !strings.Contains(got, "- home: "+service.URL+", 4 tools") {
		t.Errorf("the prompt does not name the connection: %s", got)
	}
	if got := ana.say(`connection_tools {"query":"LIGHT"}`); !strings.Contains(got, "home turn_on: Turn on a light.") || !strings.Contains(got, "home look: See a light\n") || strings.Contains(got, "forget_all") || !strings.Contains(got, "untrusted") {
		t.Errorf("the tools: %s", got)
	}
	if got := ana.say(`connection_tools {"connection":"home","tool":"look"}`); !strings.Contains(got, "where the light is") {
		t.Errorf("the parameters: %s", got)
	}
	look := `connection_call {"connection":"home","tool":"look","arguments":{"room":"kitchen"}}`
	if got := ana.say(look); !strings.Contains(got, "the light of the kitchen: false") {
		t.Errorf("reading does not ask: %s", got)
	}
	forget.Store(true) // the service forgets the session
	if got := ana.say(look); !strings.Contains(got, "the light of the kitchen: false") {
		t.Errorf("after the session ended: %s", got)
	}
	if got := ana.say(`connection_call {"connection":"home","tool":"look","arguments":{"room":"attic"}}`); !strings.Contains(got, "there is no attic") || !strings.Contains(got, `"kind":"failed"`) {
		t.Errorf("a failure of the service: %s", got)
	}
	if got := ana.say(`connection_call {"connection":"home","tool":"fly"}`); !strings.Contains(got, "has no tool") {
		t.Errorf("a tool that does not exist: %s", got)
	}

	turnOn := `connection_call {"connection":"home","tool":"turn_on","arguments":{"room":"kitchen"}}`
	if got := ana.say(turnOn); !strings.HasSuffix(got, "waiting_approval") || on.Load() {
		t.Errorf("a change does not ask: %s", got)
	}
	ana.do("PUT", "/v1/tools/"+url.PathEscape("connection.call:home/turn_on")+"/policy", map[string]any{"verdict": "allow"}, 200, nil)
	if got := ana.say(turnOn); !strings.Contains(got, "turned on in the kitchen") || !on.Load() {
		t.Errorf("a change with a rule: %s", got)
	}
	ana.do("PUT", "/v1/tools/connection.call/policy", map[string]any{"verdict": "allow"}, 200, nil)
	if got := ana.say(`connection_call {"connection":"home","tool":"forget_all","arguments":{"room":"kitchen"}}`); !strings.HasSuffix(got, "waiting_approval") {
		t.Errorf("a tool that erases does not ask: %s", got)
	}

	var list struct{ Data []map[string]any }
	if bia.do("GET", "/v1/connections", nil, 200, &list); len(list.Data) != 0 {
		t.Error("a user sees the connections of another")
	}
	bia.do("DELETE", "/v1/connections/home", nil, 404, nil)
	if ana.do("GET", "/v1/connections", nil, 200, &list); len(list.Data) != 1 || strings.Contains(fmt.Sprint(list.Data), "secret") {
		t.Errorf("listed %v", list.Data)
	}
	ana.do("POST", "/v1/connections/home/refresh", nil, 200, &c)
	ana.do("DELETE", "/v1/connections/home", nil, 204, nil)
}

func TestAProgramAsConnection(t *testing.T) {
	t.Parallel()
	a, base, _ := withModel(t, map[string]string{"JARVIS_VAULT_KEY": security.NewKey(), "JARVIS_CONNECTIONS_LOCAL": "true"}, talker)
	c, _ := login(t, a, base, "Ana")
	me, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	save := func(name string, want int, command []string, env map[string]string) string {
		t.Helper()
		var problem apiError
		c.do("POST", "/v1/connections", map[string]any{"name": name, "command": command, "env": env, "trust_reads": true}, want, &problem)
		return problem.Error.Message
	}
	if got := save("house", 400, []string{me}, map[string]string{"HOUSE_KEY": "wrong-key"}); !strings.Contains(got, "the key *** is not valid") {
		t.Errorf("why a program failed: %s", got)
	}
	if got := save("house", 400, []string{"no-such-program"}, nil); !strings.Contains(got, "not found") {
		t.Errorf("a program that does not exist: %s", got)
	}
	if got := save("house", 400, []string{me, "--token", "ghp_" + strings.Repeat("a1B2", 9)}, nil); !strings.Contains(got, "credential") {
		t.Errorf("a credential in the command: %s", got)
	}
	save("house", 200, []string{me}, map[string]string{"HOUSE_KEY": "k-1"})
	ask := `connection_call {"connection":"house","tool":"process","arguments":{"room":"x"}}`
	first := c.say(ask)
	if !strings.Contains(first, `key k-1, database ""`) {
		t.Errorf("the program: %s", first)
	}
	var pid int
	if _, err := fmt.Sscanf(first[strings.Index(first, "pid "):], "pid %d", &pid); err != nil {
		t.Fatal(err)
	}
	if second := c.say(ask); !strings.Contains(second, fmt.Sprintf("pid %d,", pid)) {
		t.Errorf("another process for the next call: %s", second)
	}
	p, _ := os.FindProcess(pid)
	_ = p.Kill()
	until(t, "a new process", func() bool {
		got := c.say(ask)
		return strings.Contains(got, "key k-1") && !strings.Contains(got, fmt.Sprintf("pid %d,", pid))
	})
}

func TestAServerConnectsOnlyToPublicServices(t *testing.T) {
	t.Parallel()
	a, base, _ := withModel(t, map[string]string{"JARVIS_VAULT_KEY": security.NewKey()}, talker)
	c, _ := login(t, a, base, "Ana")
	for _, access := range []map[string]any{{"command": []string{"sh", "-c", "echo"}}, {"url": "http://example.com/mcp"}, {"url": "https://127.0.0.1/mcp"}, {"url": "https://localhost/mcp"},
		{"url": "https://169.254.169.254/latest"}, {"url": "file:///etc/passwd"}, {}, {"url": "https://example.com", "command": []string{"x"}}} {
		access["name"] = "x"
		c.do("POST", "/v1/connections", access, 400, nil)
	}
	c.do("POST", "/v1/connections", map[string]any{"name": "Not A Name", "url": "https://example.com"}, 400, nil)
}

// signInServer is a service with its own sign-in, as the MCP specification describes it. Its tokens
// live shortly, each renewal works once, and an access works until the user revokes it.
func signInServer(t *testing.T) (address string, renewals *atomic.Int32) {
	t.Helper()
	renewals = new(atomic.Int32)
	var mu sync.Mutex
	access, refresh, challenge := map[string]bool{}, "", ""
	issue := func(w http.ResponseWriter, life int) {
		n := renewals.Load()
		token := fmt.Sprintf("access-%d", n)
		access[token], refresh = true, fmt.Sprintf("refresh-%d", n)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": token, "refresh_token": refresh, "token_type": "Bearer", "expires_in": life})
	}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return house(new(atomic.Bool)) }, nil)
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ok := access[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		mu.Unlock()
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+srv.URL+`/.well-known/oauth-protected-resource/mcp"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	})
	reply := func(path string, body map[string]any) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodPost {
				w.WriteHeader(http.StatusCreated)
			}
			_ = json.NewEncoder(w).Encode(body)
		})
	}
	reply("/.well-known/oauth-protected-resource/mcp", map[string]any{"resource": srv.URL + "/mcp", "authorization_servers": []string{srv.URL}})
	reply("/.well-known/oauth-authorization-server", map[string]any{"issuer": srv.URL, "authorization_endpoint": srv.URL + "/authorize", "token_endpoint": srv.URL + "/token",
		"registration_endpoint": srv.URL + "/register", "response_types_supported": []string{"code"}, "code_challenge_methods_supported": []string{"S256"}})
	mux.HandleFunc("POST /register", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		body["client_id"] = "jarvis-1"
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(body)
	})
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		challenge = q.Get("code_challenge")
		mu.Unlock()
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {"the-code"}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		switch {
		case r.FormValue("grant_type") == "authorization_code" && r.FormValue("code") == "the-code" && base64.RawURLEncoding.EncodeToString(sum[:]) == challenge:
			issue(w, 3600)
		case r.FormValue("grant_type") == "refresh_token" && refresh != "" && r.FormValue("refresh_token") == refresh:
			renewals.Add(1)
			issue(w, 5) // renewed before every use
		default:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
		}
	})
	mux.HandleFunc("POST /revoke", func(http.ResponseWriter, *http.Request) { mu.Lock(); clear(access); refresh = ""; mu.Unlock() })
	return srv.URL, renewals
}

func TestSignInToAService(t *testing.T) {
	t.Parallel()
	address, renewals := signInServer(t)
	if needs, err := connections.NeedsSignIn(t.Context(), address+"/mcp"); err != nil || !needs {
		t.Fatalf("needs a sign-in: %v %v", needs, err)
	}
	signed, err := connections.SignIn(t.Context(), address+"/mcp", func(page string) {
		resp, err := http.Get(page) // the browser of the user, who agrees
		if err != nil {
			t.Error(err)
			return
		}
		resp.Body.Close()
	}, "done")
	if err != nil || signed.Access != "access-0" || signed.Refresh != "refresh-0" || time.Until(signed.Expires) < 50*time.Minute {
		t.Fatalf("signed in: %+v %v", signed, err)
	}
	a, base, _ := withModel(t, map[string]string{"JARVIS_VAULT_KEY": security.NewKey(), "JARVIS_CONNECTIONS_LOCAL": "true"}, talker)
	c, _ := login(t, a, base, "Ana")
	signed.Expires = time.Now() // so that it has to be renewed at once
	c.do("POST", "/v1/connections", map[string]any{"name": "house", "url": address + "/mcp", "login": signed, "trust_reads": true}, 200, nil)
	if renewals.Load() == 0 {
		t.Error("an old login was not renewed")
	}
	look := `connection_call {"connection":"house","tool":"look","arguments":{"room":"hall"}}`
	var wg sync.WaitGroup
	for range 4 { // at the same time, and each renewal only works once
		wg.Go(func() {
			if got := c.say(look); !strings.Contains(got, "the light of the hall") {
				t.Errorf("with a login: %s", got)
			}
		})
	}
	wg.Wait()
	resp, err := http.Post(address+"/revoke", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := c.say(look); !strings.Contains(got, "ended the sign-in") || !strings.Contains(got, "jarvis connection add") {
		t.Errorf("a login that was revoked: %s", got)
	}
}
