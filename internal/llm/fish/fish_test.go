package fish

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/llm"
	"github.com/gustavoz65/jarvis-agent/internal/llm/openaicompat"
)

// The format is that of the official libraries of the service.
func TestSpeaker(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("%s without the key", r.URL)
		}
		if r.Method == http.MethodGet && r.URL.Path == "/model/abc" {
			_, _ = w.Write([]byte(`{"_id":"abc","title":"Dora","tags":["calm"],"languages":["pt"],"author":{"_id":"1","nickname":"ana"}}`))
			return
		}
		var sent map[string]any
		_ = json.NewDecoder(r.Body).Decode(&sent)
		if r.URL.Path != "/v1/tts" || r.Header.Get("Model") != "m" || sent["reference_id"] != "abc" || sent["format"] != "wav" {
			t.Errorf("%s %v %v", r.URL, r.Header, sent)
		}
		if sent["text"] == "too much" {
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"status":402,"message":"Insufficient balance"}`))
			return
		}
		_, _ = w.Write([]byte("sound"))
	}))
	defer srv.Close()
	s := NewSpeaker(openaicompat.Options{BaseURL: srv.URL, APIKey: "k", Model: "m", Idle: time.Second, Total: time.Second}, "abc")
	if got, err := s.Speak(t.Context(), "olá", "wav"); err != nil || string(got) != "sound" {
		t.Errorf("%q %v", got, err)
	}
	var e *llm.Error
	if _, err := s.Speak(t.Context(), "too much", "wav"); !errors.As(err, &e) || e.Kind != llm.ErrBilling || !strings.Contains(err.Error(), "Insufficient balance") {
		t.Errorf("no credit: %v", err)
	}
	if v, err := s.About(t.Context()); err != nil || v.Title != "Dora" || v.Author.Nickname != "ana" {
		t.Errorf("%+v %v", v, err)
	}
}
