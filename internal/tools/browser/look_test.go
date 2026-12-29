package browser

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
)

// eyes sees the colour in the middle of a picture.
type eyes struct{ private bool }

func (e eyes) Private() bool { return e.private }
func (eyes) Look(_ context.Context, picture []byte, question string) (string, error) {
	p, err := png.Decode(bytes.NewReader(picture))
	if err != nil {
		return "", err
	}
	b := p.Bounds()
	r, g, _, _ := p.At(b.Dx()/2, b.Dy()/2).RGBA()
	return fmt.Sprintf("%s red %d green %d", question, r>>8, g>>8), nil
}

func TestLookingAtThePage(t *testing.T) {
	t.Parallel()
	path := chrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<title>L</title><body style="background:rgb(250,10,0)">`)
	}))
	defer site.Close()
	b := New(path, func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, site.Listener.Addr().String())
	}, nil, slog.New(slog.DiscardHandler))
	defer b.Close()
	b.Eyes = eyes{private: true}
	u := newUser(t, b)
	u.must("browser.navigate", map[string]any{"url": "http://l.test/"})
	args := map[string]any{"question": "colour?"}
	if out := u.must("browser.look", args); !strings.Contains(out, "colour? red 250 green 10") {
		t.Error(out)
	}
	if got := u.assess("browser.look", args).Verdict; got != permissions.Ask {
		t.Errorf("a picture of the page leaves without asking: %q", got)
	}
}
