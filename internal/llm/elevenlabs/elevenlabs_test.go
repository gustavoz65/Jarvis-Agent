package elevenlabs

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/llm"
	"github.com/gustavoz65/jarvis-agent/internal/llm/openaicompat"
)

// The format is that of the official library of the service.
func TestSpeaker(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Xi-Api-Key") != "k" || r.Header.Get("Authorization") != "" {
			t.Errorf("%s with the headers %v", r.URL, r.Header)
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/voices/abc" {
			_, _ = w.Write([]byte(`{"voice_id":"abc","name":"Dora","category":"professional","labels":{"language":"pt"},"samples":null}`))
			return
		}
		var sent map[string]any
		_ = json.NewDecoder(r.Body).Decode(&sent)
		if r.URL.Path != "/v1/text-to-speech/abc" || r.URL.Query().Get("output_format") != "wav_24000" || sent["model_id"] != "m" {
			t.Errorf("%s %v", r.URL, sent)
		}
		if sent["text"] == "too much" {
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"detail":{"type":"payment_required","code":"insufficient_credits","message":"You have no credits left."}}`))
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
	if _, err := s.Speak(t.Context(), "too much", "wav"); !errors.As(err, &e) || e.Kind != llm.ErrBilling || e.Message != "You have no credits left." {
		t.Errorf("no credit: %v", err)
	}
	if v, err := s.About(t.Context()); err != nil || v.Name != "Dora" || v.Category != "professional" || v.Labels["language"] != "pt" {
		t.Errorf("%+v %v", v, err)
	}
	ear := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file, _, err := r.FormFile("file")
		if err != nil || r.URL.Path != "/v1/speech-to-text" || r.Header.Get("Xi-Api-Key") != "k" || r.FormValue("model_id") != "m" || r.FormValue("language_code") != "pt" || r.FormValue("file_format") != "pcm_s16le_16" {
			t.Errorf("%s %v %v", r.URL, r.Form, err)
			return
		}
		sent, _ := io.ReadAll(file)
		_, _ = w.Write([]byte(`{"language_code":"por","text":"` + string(sent) + `","words":[]}`))
	}))
	defer ear.Close()
	if got, err := NewTranscriber(openaicompat.Options{BaseURL: ear.URL, APIKey: "k", Model: "m", Idle: time.Second, Total: time.Second}).Transcribe(t.Context(), []byte("bom dia"), "pt"); err != nil || got != "bom dia" {
		t.Errorf("%q %v", got, err)
	}
	for _, f := range s.Formats() {
		if formats[f] == "" {
			t.Errorf("the service has no name for %s", f)
		}
	}
}
