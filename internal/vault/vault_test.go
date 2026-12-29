package vault

import (
	"context"
	"encoding/base32"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/security"
)

// The vectors of RFC 6238, appendix B.
func TestCodesAreThoseOfTheStandard(t *testing.T) {
	key := func(n int, name string) string {
		raw := strings.Repeat("1234567890", 7)[:n]
		return "otpauth://totp/Site:ana?digits=8&algorithm=" + name + "&secret=" + strings.TrimRight(base32.StdEncoding.EncodeToString([]byte(raw)), "=")
	}
	for _, c := range []struct {
		at   int64
		key  string
		want string
	}{
		{59, key(20, "SHA1"), "94287082"}, {59, key(32, "SHA256"), "46119246"}, {59, key(64, "SHA512"), "90693936"},
		{20000000000, key(20, "SHA1"), "65353130"}, {1111111109, "gezd gnbv gy3t qojq gezd gnbv gy3t qojq", "081804"},
	} {
		if got, err := Code(c.key, time.Unix(c.at, 0)); got != c.want || err != nil {
			t.Errorf("at %d: %s, %v; want %s", c.at, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "not base32!", "ABCD", "otpauth://hotp/x?secret=GEZDGNBVGY3TQOJQ", key(20, "MD5"), "otpauth://totp/x?period=0&secret=GEZDGNBVGY3TQOJQ"} {
		if got, err := Code(bad, time.Now()); err == nil {
			t.Errorf("%q gave %s", bad, got)
		}
	}
}

func TestOrigin(t *testing.T) {
	for in, want := range map[string]string{"GitHub.com/login?x=1": "https://github.com", "https://a.test:8443/x": "https://a.test:8443", "https://a.test:443": "https://a.test",
		"http://a.test": "", "https://user:pass@a.test": "", "ftp://a.test": "", "": "", "javascript://a": ""} {
		if got, _ := Origin(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

type memory struct {
	Store
	login  Login
	sealed []byte
}

func (m *memory) SaveLogin(_ context.Context, _ uuid.UUID, l Login, sealed []byte) (Login, error) {
	m.login, m.sealed = l, sealed
	return l, nil
}

func (m *memory) LoginSecret(context.Context, uuid.UUID, string) (Login, []byte, error) {
	return m.login, m.sealed, nil
}

func TestASecretOpensOnlyInItsPlace(t *testing.T) {
	box, err := security.NewBox(security.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	m := &memory{}
	s, user := &Service{Store: m, Box: box}, uuid.New()
	if _, err := s.Save(t.Context(), user, Request{Name: "Shop", URL: "shop.test", Username: "ana", Secret: Secret{Password: "correct horse"}}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(m.sealed), "horse") {
		t.Error("the password is stored as it is")
	}
	if _, got, err := s.Open(t.Context(), user, "Shop"); err != nil || got.Password != "correct horse" {
		t.Errorf("%v %v", got, err)
	}
	if _, _, err := s.Open(t.Context(), uuid.New(), "Shop"); err == nil {
		t.Error("another user opened it")
	}
	m.login.Origin = "https://evil.test"
	if _, _, err := s.Open(t.Context(), user, "Shop"); err == nil {
		t.Error("it opened for another site")
	}
	m.login.Origin = "https://shop.test"
	other, _ := security.NewBox(security.NewKey())
	if _, _, err := (&Service{Store: m, Box: other}).Open(t.Context(), user, "Shop"); err == nil || !strings.Contains(err.Error(), "JARVIS_VAULT_KEY") {
		t.Errorf("another key: %v", err)
	}
	for _, bad := range []string{"", "short", strings.Repeat("A", 44)} {
		if _, err := security.NewBox(bad); err == nil {
			t.Errorf("the key %q was accepted", bad)
		}
	}
}
