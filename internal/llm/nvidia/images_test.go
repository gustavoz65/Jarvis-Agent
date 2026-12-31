package nvidia

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/llm"
	"github.com/gustavoz65/jarvis-agent/internal/llm/openaicompat"
)

// The format is that of the public documentation of the hosted FLUX models.
func TestPainter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var sent struct {
			Prompt        string
			Width, Height int
		}
		_ = json.NewDecoder(r.Body).Decode(&sent)
		if r.URL.Path != "/some/model" || r.Header.Get("Authorization") != "Bearer k" || sent.Width != 1344 || sent.Height != 768 {
			t.Errorf("%s %+v", r.URL, sent)
		}
		finish := "SUCCESS"
		if sent.Prompt == "bad" {
			finish = "CONTENT_FILTERED"
		}
		_, _ = w.Write([]byte(`{"artifacts":[{"base64":"YWJj","finishReason":"` + finish + `","seed":1}]}`))
	}))
	defer srv.Close()
	p := NewPainter(openaicompat.Options{BaseURL: srv.URL, APIKey: "k", Model: "some/model", Total: time.Second})
	if got, err := p.Paint(t.Context(), "good", "wide"); err != nil || string(got) != "abc" {
		t.Errorf("%q %v", got, err)
	}
	if _, err := p.Paint(t.Context(), "bad", "wide"); llm.KindOf(err) != llm.ErrContentPolicy || !strings.Contains(err.Error(), "CONTENT_FILTERED") {
		t.Errorf("a filtered picture: %v", err)
	}
}
