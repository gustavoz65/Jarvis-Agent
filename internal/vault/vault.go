// Package vault keeps the logins that the agent may use without knowing them. The model sees the name
// and the user name of a login; the browser tool alone receives the password, for the site it is for.
package vault

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
	"github.com/gustavoz65/jarvis-agent/internal/security"
)

// Login is what everybody may see of a login.
type Login struct {
	Name      string    `json:"name"`
	Origin    string    `json:"origin"` // such as https://github.com
	Username  string    `json:"username"`
	HasCode   bool      `json:"has_code"` // it also makes the codes of an authenticator app
	UpdatedAt time.Time `json:"updated_at"`
}

// Secret is the part of a login that never reaches the model.
type Secret struct {
	Password string `json:"password"`
	CodeKey  string `json:"code_key,omitempty"`
}

// Request saves a login. One with the same name is replaced.
type Request struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Username string `json:"username"`
	Secret
}

// Store keeps logins, with the secret encrypted.
type Store interface {
	SaveLogin(ctx context.Context, user uuid.UUID, l Login, sealed []byte) (Login, error)
	Logins(ctx context.Context, user uuid.UUID) ([]Login, error)
	LoginSecret(ctx context.Context, user uuid.UUID, name string) (Login, []byte, error)
	DeleteLogin(ctx context.Context, user uuid.UUID, name string) error
}

// Service is the vault. Without a Box it stays closed.
type Service struct {
	Store Store
	Box   *security.Box
}

const (
	maxName   = 100
	maxSecret = 1000
)

// Origin returns the scheme, host and port of an address. A password is only for encrypted pages.
func Origin(address string) (string, error) {
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.User != nil {
		return "", apperr.Invalidf("%q is not the address of a site", address)
	}
	if u.Scheme != "https" {
		return "", apperr.Invalidf("a login needs an https address, since other pages can be read on the way")
	}
	return "https://" + strings.ToLower(strings.TrimSuffix(u.Host, ":443")), nil
}

func place(user uuid.UUID, l Login) string {
	return strings.Join([]string{"login", user.String(), l.Name, l.Origin}, "\n")
}

// Save stores a login.
func (s *Service) Save(ctx context.Context, user uuid.UUID, r Request) (Login, error) {
	if s.Box == nil {
		return Login{}, apperr.Unavailablef("logins are encrypted with JARVIS_VAULT_KEY, which is not set where the agent runs. Create one with `openssl rand -base64 32`, or on your own machine with `jarvis setup`")
	}
	origin, err := Origin(strings.TrimSpace(r.URL))
	if err != nil {
		return Login{}, err
	}
	l := Login{Name: strings.TrimSpace(r.Name), Origin: origin, Username: strings.TrimSpace(r.Username), HasCode: r.CodeKey != ""}
	switch {
	case l.Name == "" || len(l.Name) > maxName || strings.ContainsAny(l.Name, "\r\n\"") || len(l.Username) > 300:
		return Login{}, apperr.Invalidf("a login needs a name of up to %d letters on one line", maxName)
	case r.Password == "" && r.CodeKey == "":
		return Login{}, apperr.Invalidf("a login needs a password or the key of an authenticator")
	case len(r.Password) > maxSecret || len(r.CodeKey) > maxSecret:
		return Login{}, apperr.Invalidf("the password or the key is too long")
	}
	if r.CodeKey != "" {
		if _, err := Code(r.CodeKey, time.Now()); err != nil {
			return Login{}, err
		}
	}
	raw, err := json.Marshal(r.Secret) //nolint:gosec // it is encrypted in the next step
	if err != nil {
		return Login{}, err
	}
	return s.Store.SaveLogin(ctx, user, l, s.Box.Seal(raw, place(user, l)))
}

// List returns the logins of a user.
func (s *Service) List(ctx context.Context, user uuid.UUID) ([]Login, error) {
	return s.Store.Logins(ctx, user)
}

// Delete forgets a login.
func (s *Service) Delete(ctx context.Context, user uuid.UUID, name string) error {
	return s.Store.DeleteLogin(ctx, user, name)
}

// Open returns a login with its secret. The caller must only use it on pages of its origin.
func (s *Service) Open(ctx context.Context, user uuid.UUID, name string) (Login, Secret, error) {
	if s.Box == nil {
		return Login{}, Secret{}, apperr.Unavailablef("the vault is closed, since JARVIS_VAULT_KEY is not set")
	}
	l, sealed, err := s.Store.LoginSecret(ctx, user, name)
	if err != nil {
		return l, Secret{}, err
	}
	raw, err := s.Box.Open(sealed, place(user, l))
	if err != nil {
		return l, Secret{}, apperr.Unavailablef("%v", err)
	}
	var secret Secret
	return l, secret, json.Unmarshal(raw, &secret)
}
