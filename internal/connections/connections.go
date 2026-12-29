// Package connections lets the agent use services that speak MCP, the Model Context Protocol. The user
// connects a service and its credentials; the agent sees what the service offers and calls it.
package connections

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
	"github.com/gustavoz65/jarvis-agent/internal/security"
)

// Connection is what everybody may see of a connected service.
type Connection struct {
	Name string `json:"name"`
	// Target is the site or the program, without anything secret.
	Target string `json:"target"`
	// TrustReads lets the tools that the service calls read-only run without asking.
	TrustReads bool `json:"trust_reads"`
	// Tools are the ones the service had when the user connected it. The agent calls no other, so a
	// service cannot change what the user agreed to.
	Tools     []Tool    `json:"tools"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Tool is something a service does. What it says of itself is only a claim.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
	Reads       bool            `json:"reads,omitempty"`  // changes nothing
	Erases      bool            `json:"erases,omitempty"` // may destroy something
}

// Access is how to reach a service: an address, or a program of this machine. It is stored encrypted.
type Access struct {
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Login   *Login            `json:"login,omitempty"`

	Command []string          `json:"command,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// Login is what a sign-in in the browser gave. It renews itself.
type Login struct {
	ClientID     string           `json:"client_id"`
	ClientSecret string           `json:"client_secret,omitempty"`
	TokenURL     string           `json:"token_url"`
	AuthStyle    oauth2.AuthStyle `json:"auth_style"`
	Access       string           `json:"access"`
	Refresh      string           `json:"refresh,omitempty"`
	Expires      time.Time        `json:"expires"`
}

// Request connects a service. One with the same name is replaced.
type Request struct {
	Name       string `json:"name"`
	TrustReads bool   `json:"trust_reads"`
	Access
}

// Store keeps connections, with the access encrypted.
type Store interface {
	SaveConnection(ctx context.Context, user uuid.UUID, c Connection, sealed []byte) (Connection, error)
	Connections(ctx context.Context, user uuid.UUID) ([]Connection, error)
	Connection(ctx context.Context, user uuid.UUID, name string) (Connection, []byte, error)
	// ChangeAccess replaces the encrypted access while nobody else can, on any machine.
	ChangeAccess(ctx context.Context, user uuid.UUID, name string, change func(sealed []byte) ([]byte, error)) error
	DeleteConnection(ctx context.Context, user uuid.UUID, name string) error
}

// Options configure a Service.
type Options struct {
	Store Store
	Box   *security.Box // without it nothing can be connected
	// Local lets connections run programs and reach the network of this machine.
	Local   bool
	Version string
	Log     *slog.Logger
}

// Service manages connections and keeps the ones in use open.
type Service struct {
	Options
	mu   sync.Mutex
	open map[key]*session
}

// New returns a Service. Close ends the open connections.
func New(o Options) *Service { return &Service{Options: o, open: map[key]*session{}} }

const maxTools = 500

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,49}$`)

// ValidName reports whether a connection can have this name.
func ValidName(name string) bool { return namePattern.MatchString(name) }

func place(user uuid.UUID, name string) string {
	return strings.Join([]string{"connection", user.String(), name}, "\n")
}

// check validates how to reach a service and returns what may be shown of it.
func (s *Service) check(a Access) (target string, err error) {
	switch {
	case (a.URL == "") == (len(a.Command) == 0):
		return "", apperr.Invalidf("a connection needs either an address or a command")
	case a.URL != "":
		u, err := url.Parse(a.URL)
		if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
			return "", apperr.Invalidf("this is not the address of a service")
		}
		if !s.Local {
			if u.Scheme != "https" {
				return "", apperr.Invalidf("the address must start with https, since the rest can be read on the way")
			}
			if _, err := security.CheckURL(a.URL); err != nil {
				return "", apperr.Invalidf("%v. A server only connects to public addresses, unless JARVIS_CONNECTIONS_LOCAL is on", err)
			}
		}
		for name, value := range a.Headers {
			if name == "" || strings.ContainsAny(name+value, "\r\n") {
				return "", apperr.Invalidf("a header has a line break or no name")
			}
		}
		return u.Scheme + "://" + u.Host, nil
	case !s.Local:
		return "", apperr.Invalidf("this server does not run programs for a connection. Who runs it can allow that with JARVIS_CONNECTIONS_LOCAL")
	case security.HasSecret(strings.Join(a.Command, " ")):
		return "", apperr.Invalidf("the command has what looks like a credential, which every program of the machine could read. Pass it as a variable")
	}
	return filepath.Base(a.Command[0]), nil
}

// Save tries a connection and stores it with the tools it offers.
func (s *Service) Save(ctx context.Context, user uuid.UUID, r Request) (Connection, error) {
	if s.Box == nil {
		return Connection{}, apperr.Unavailablef("connections are encrypted with JARVIS_VAULT_KEY, which is not set where the agent runs. Create one with `openssl rand -base64 32`, or on your own machine with `jarvis setup`")
	}
	if !ValidName(r.Name) {
		return Connection{}, apperr.Invalidf("the name must have up to 50 small letters, numbers, - and _")
	}
	target, err := s.check(r.Access)
	if err != nil {
		return Connection{}, err
	}
	c := Connection{Name: r.Name, Target: target, TrustReads: r.TrustReads}
	l := &live{access: r.Access, renew: func(ctx context.Context, used Login) (Login, error) { return s.renew(ctx, used) }}
	if c.Tools, err = s.offers(ctx, l); err != nil {
		return Connection{}, apperr.Invalidf("%s did not work: %v", target, err)
	}
	raw, err := json.Marshal(l.current()) //nolint:gosec // it is encrypted in the next step
	if err != nil {
		return Connection{}, err
	}
	s.forget(key{user, r.Name})
	return s.Store.SaveConnection(ctx, user, c, s.Box.Seal(raw, place(user, r.Name)))
}

// Refresh asks a service again what it offers.
func (s *Service) Refresh(ctx context.Context, user uuid.UUID, name string) (Connection, error) {
	c, l, err := s.stored(ctx, user, name)
	if err != nil {
		return Connection{}, err
	}
	if c.Tools, err = s.offers(ctx, l); err != nil {
		return Connection{}, apperr.Unavailablef("%s did not work: %v", c.Target, err)
	}
	raw, err := json.Marshal(l.current()) //nolint:gosec // it is encrypted in the next step
	if err != nil {
		return Connection{}, err
	}
	s.forget(key{user, name})
	return s.Store.SaveConnection(ctx, user, c, s.Box.Seal(raw, place(user, name)))
}

// List returns the connections of a user.
func (s *Service) List(ctx context.Context, user uuid.UUID) ([]Connection, error) {
	return s.Store.Connections(ctx, user)
}

// Delete forgets a connection and its credentials.
func (s *Service) Delete(ctx context.Context, user uuid.UUID, name string) error {
	s.forget(key{user, name})
	return s.Store.DeleteConnection(ctx, user, name)
}

// stored opens the access of a connection. Renewing its login also stores it.
func (s *Service) stored(ctx context.Context, user uuid.UUID, name string) (Connection, *live, error) {
	if s.Box == nil {
		return Connection{}, nil, apperr.Unavailablef("the connections are closed without JARVIS_VAULT_KEY")
	}
	c, sealed, err := s.Store.Connection(ctx, user, name)
	if err != nil {
		return Connection{}, nil, err
	}
	a, err := s.unseal(user, name, sealed)
	if err != nil {
		return Connection{}, nil, err
	}
	if _, err := s.check(a); err != nil { // the rules may have changed since
		return Connection{}, nil, err
	}
	return c, &live{access: a, renew: func(ctx context.Context, used Login) (fresh Login, err error) {
		err = s.Store.ChangeAccess(ctx, user, name, func(sealed []byte) ([]byte, error) {
			now, err := s.unseal(user, name, sealed)
			if err != nil {
				return nil, err
			}
			if now.Login == nil || now.Login.Access != used.Access { // another process was faster
				if now.Login != nil {
					fresh = *now.Login
				}
				return sealed, nil
			}
			if fresh, err = s.renew(ctx, used); err != nil {
				return nil, err
			}
			now.Login = &fresh
			raw, err := json.Marshal(now) //nolint:gosec // it is encrypted in the next step
			return s.Box.Seal(raw, place(user, name)), err
		})
		return fresh, err
	}}, nil
}

func (s *Service) unseal(user uuid.UUID, name string, sealed []byte) (a Access, err error) {
	raw, err := s.Box.Open(sealed, place(user, name))
	if err != nil {
		return a, err
	}
	return a, json.Unmarshal(raw, &a)
}
