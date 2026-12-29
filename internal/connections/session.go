package connections

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"

	"github.com/gustavoz65/jarvis-agent/internal/security"
)

const (
	dialTimeout = time.Minute // a program may be downloaded the first time
	idle        = 10 * time.Minute
	early       = time.Minute // how long before its end a login is renewed
)

var errSignedOut = errors.New("the service does not accept the credentials, or needs a sign-in")

// key names an open connection.
type key struct {
	user uuid.UUID
	name string
}

// session is an open connection. It closes after some time without use.
type session struct {
	*mcp.ClientSession
	version time.Time
	users   int
	timer   *time.Timer
}

// live holds the access of a connection in use. It is the OAuth handler of the MCP client.
type live struct {
	renew  func(ctx context.Context, used Login) (Login, error)
	mu     sync.Mutex
	access Access
}

func (l *live) current() Access {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.access
}

// TokenSource implements auth.OAuthHandler. The client asks before every request.
func (l *live) TokenSource(ctx context.Context) (oauth2.TokenSource, error) {
	a := l.current()
	if a.Login == nil {
		return nil, nil //nolint:nilnil // the interface says that nil means no token
	}
	if !a.Login.Expires.IsZero() && time.Until(a.Login.Expires) < early && a.Login.Refresh != "" {
		if err := l.replace(ctx, *a.Login); err != nil {
			return nil, err
		}
		a = l.current()
	}
	return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: a.Login.Access}), nil
}

// Authorize implements auth.OAuthHandler. The client calls it when the service refused a request.
func (l *live) Authorize(ctx context.Context, _ *http.Request, resp *http.Response) error {
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		return nil // the client repeats it and reports the refusal
	}
	a := l.current()
	if a.Login == nil || a.Login.Refresh == "" {
		return errSignedOut
	}
	return l.replace(ctx, *a.Login)
}

func (l *live) replace(ctx context.Context, used Login) error {
	fresh, err := l.renew(ctx, used)
	if err != nil {
		return fmt.Errorf("%w (%w)", errSignedOut, err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.access.Login = &fresh
	return nil
}

// renew exchanges the refresh token of a login for a new one.
func (s *Service) renew(ctx context.Context, used Login) (Login, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if u, err := url.Parse(used.TokenURL); err != nil || (u.Scheme != "https" && !s.Local) {
		return Login{}, errors.New("the address that renews the login is not https")
	}
	conf := oauth2.Config{ClientID: used.ClientID, ClientSecret: used.ClientSecret, Endpoint: oauth2.Endpoint{TokenURL: used.TokenURL, AuthStyle: used.AuthStyle}}
	client := &http.Client{Transport: s.transport(), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t, err := conf.TokenSource(context.WithValue(ctx, oauth2.HTTPClient, client), &oauth2.Token{RefreshToken: used.Refresh}).Token()
	if err != nil {
		return Login{}, err
	}
	used.Access, used.Refresh, used.Expires = t.AccessToken, t.RefreshToken, t.Expiry
	return used, nil
}

func (s *Service) transport() *http.Transport {
	t := security.PublicTransport(10 * time.Second)
	if s.Local {
		t = http.DefaultTransport.(*http.Transport).Clone()
	}
	t.ResponseHeaderTimeout = 0 // a tool may take its time; the context ends the call
	return t
}

// headers adds the credentials to the requests for the service, and to no other.
type headers struct {
	http.RoundTripper
	site string
	set  map[string]string
}

func (h headers) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme+"://"+r.URL.Host == h.site && len(h.set) > 0 {
		r = r.Clone(r.Context())
		for name, value := range h.set {
			r.Header.Set(name, value)
		}
	}
	return h.RoundTripper.RoundTrip(r)
}

// dial opens a connection.
func (s *Service) dial(ctx context.Context, l *live) (*mcp.ClientSession, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "jarvis", Version: s.Version}, &mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{}})
	a := l.current()
	if a.URL != "" {
		u, err := url.Parse(a.URL)
		if err != nil {
			return nil, err
		}
		return client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: a.URL, OAuthHandler: l, DisableStandaloneSSE: true,
			HTTPClient: &http.Client{Transport: headers{s.transport(), u.Scheme + "://" + u.Host, a.Headers}}}, nil)
	}
	path, err := exec.LookPath(a.Command[0])
	if err != nil {
		return nil, fmt.Errorf("the program %s was not found", a.Command[0])
	}
	cmd := exec.Command(path, a.Command[1:]...) //nolint:gosec,noctx // the user connected this program, and Local allows it; it stays open for the next calls
	cmd.Env = environment(a.Env)
	cmd.Dir, _ = os.UserHomeDir()
	said := &lastWords{}
	cmd.Stderr = said
	apart(cmd)
	c, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd, TerminateDuration: 2 * time.Second}, nil)
	if err != nil {
		words := strings.TrimSpace(said.String())
		for _, secret := range a.Env {
			words = strings.ReplaceAll(words, secret, "***")
		}
		if words != "" {
			err = fmt.Errorf("%w. The program said: %s", err, security.RedactSecrets(words))
		}
	}
	return c, err
}

// environment gives a program what it needs to start, without the credentials of this process.
func environment(extra map[string]string) []string {
	names := []string{"HOME", "LOGNAME", "PATH", "SHELL", "TERM", "USER", "LANG", "TZ", "TMPDIR"}
	if runtime.GOOS == "windows" {
		names = []string{"APPDATA", "COMSPEC", "HOMEDRIVE", "HOMEPATH", "LOCALAPPDATA", "PATH", "PATHEXT", "PROCESSOR_ARCHITECTURE", "PROGRAMDATA", "PROGRAMFILES",
			"SYSTEMDRIVE", "SYSTEMROOT", "TEMP", "TMP", "USERNAME", "USERPROFILE", "WINDIR"}
	}
	var env []string
	for _, name := range names {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	for name, value := range extra {
		env = append(env, name+"="+value)
	}
	return env
}

// offers asks a service for its tools, on a connection of its own.
func (s *Service) offers(ctx context.Context, l *live) ([]Tool, error) {
	c, err := s.dial(ctx, l)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	out := []Tool{}
	for t, err := range c.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		if len(out) == maxTools {
			return nil, fmt.Errorf("it offers more than %d tools", maxTools)
		}
		schema, err := json.Marshal(t.InputSchema)
		if err != nil || len(schema) > 64<<10 {
			return nil, fmt.Errorf("the parameters of the tool %q cannot be used", t.Name)
		}
		n := Tool{Name: t.Name, Description: t.Description, Parameters: schema}
		if a := t.Annotations; a != nil {
			n.Reads = a.ReadOnlyHint
			n.Erases = !a.ReadOnlyHint && a.DestructiveHint != nil && *a.DestructiveHint
		}
		out = append(out, n)
	}
	return out, nil
}

// use runs f with the open connection of a user, opening it if necessary.
func (s *Service) use(ctx context.Context, user uuid.UUID, name string, f func(*mcp.ClientSession) error) error {
	c, l, err := s.stored(ctx, user, name)
	if err != nil {
		return err
	}
	k := key{user, name}
	o := s.take(k, c.UpdatedAt)
	reused := o != nil
	if !reused {
		if o, err = s.dialFor(ctx, k, c.UpdatedAt, l); err != nil {
			return err
		}
	}
	err = f(o.ClientSession)
	s.release(k, o)
	if errors.Is(err, mcp.ErrSessionMissing) { // the service forgot it, so it did nothing
		s.drop(k, o)
		if reused {
			return s.use(ctx, user, name, f)
		}
	}
	return err
}

func (s *Service) take(k key, version time.Time) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.open[k]
	if o == nil || !o.version.Equal(version) {
		return nil
	}
	o.timer.Stop()
	o.users++
	return o
}

func (s *Service) dialFor(ctx context.Context, k key, version time.Time, l *live) (*session, error) {
	c, err := s.dial(ctx, l)
	if err != nil {
		return nil, err
	}
	o := &session{ClientSession: c, version: version, users: 1}
	o.timer = time.AfterFunc(time.Hour, func() { s.expire(k, o) })
	o.timer.Stop()
	s.mu.Lock()
	old := s.open[k]
	s.open[k] = o
	s.mu.Unlock()
	if old != nil {
		s.retire(old)
	}
	go func() { // a program that ended, or a service that closed
		_ = c.Wait()
		s.drop(k, o)
	}()
	return o, nil
}

func (s *Service) release(k key, o *session) {
	s.mu.Lock()
	o.users--
	last, current := o.users == 0, s.open[k] == o
	if last && current {
		o.timer.Reset(idle)
	}
	s.mu.Unlock()
	if last && !current {
		_ = o.Close()
	}
}

func (s *Service) expire(k key, o *session) {
	s.mu.Lock()
	unused := o.users == 0
	s.mu.Unlock()
	if unused {
		s.drop(k, o)
	}
}

// retire closes a session that is no longer in the map when its last user leaves.
func (s *Service) retire(o *session) {
	s.mu.Lock()
	unused := o.users == 0
	o.timer.Stop()
	s.mu.Unlock()
	if unused {
		_ = o.Close()
	}
}

func (s *Service) drop(k key, o *session) {
	s.mu.Lock()
	current := s.open[k] == o
	if current {
		delete(s.open, k)
	}
	s.mu.Unlock()
	if current {
		s.retire(o)
	}
}

func (s *Service) forget(k key) {
	s.mu.Lock()
	o := s.open[k]
	delete(s.open, k)
	s.mu.Unlock()
	if o != nil {
		s.retire(o)
	}
}

// Close ends every connection.
func (s *Service) Close() {
	s.mu.Lock()
	all := s.open
	s.open = map[key]*session{}
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, o := range all {
		wg.Go(func() { _ = o.Close() })
	}
	wg.Wait()
}

// lastWords keeps the end of what a program writes, to explain why it failed.
type lastWords struct {
	mu   sync.Mutex
	text []byte
}

func (w *lastWords) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.text = append(w.text, p...)
	if over := len(w.text) - 2000; over > 0 {
		w.text = append(w.text[:0], w.text[over:]...)
	}
	return len(p), nil
}

func (w *lastWords) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.ToValidUTF8(string(w.text), "")
}
