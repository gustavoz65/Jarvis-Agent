package openaicompat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/gustavoz65/jarvis-agent/internal/llm"
)

func TestPicturesTravelInsideTheMessage(t *testing.T) {
	c := New(Options{Model: "m"})
	raw, err := json.Marshal(c.body(llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "what is it?", Images: []llm.Image{{MIME: "image/jpeg", Data: []byte("abc")}}}}}).Messages)
	if want := `[{"role":"user","content":[{"text":"what is it?","type":"text"},{"image_url":{"url":"data:image/jpeg;base64,YWJj"},"type":"image_url"}]}]`; err != nil || string(raw) != want {
		t.Errorf("%v\n%s\n%s", err, raw, want)
	}
}

func TestMakingPicturesAndSpeech(t *testing.T) {
	var sent map[string]any
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/audio/transcriptions" {
			file, h, err := r.FormFile("file")
			if err != nil || r.Header.Get("Authorization") != "Bearer k" || h.Filename != "speech.wav" || r.FormValue("model") == "" || r.FormValue("language") != "pt" {
				t.Errorf("%v %v", r.Form, err)
				return
			}
			raw, _ := io.ReadAll(file)
			_ = json.NewEncoder(w).Encode(map[string]string{"text": string(raw)})
			return
		}
		sent = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&sent)
		if r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("%s without the key", r.URL)
		}
		prompt, _ := sent["prompt"].(string)
		switch {
		case r.URL.Path == "/audio/speech":
			_, _ = w.Write([]byte("sound"))
		case r.URL.Path == "/files/1.png" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte("from here"))
		case prompt == "here":
			_, _ = w.Write([]byte(`{"data":[{"url":"http://` + r.Host + `/files/1.png"}]}`))
		case prompt == "elsewhere":
			_, _ = w.Write([]byte(`{"data":[{"url":"https://cdn.example/1.png"}]}`))
		case prompt == "none":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case prompt == "refused":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"not allowed"}}`))
		default:
			_, _ = w.Write([]byte(`{"data":[{"b64_json":"aW5saW5l"}]}`))
		}
	})
	p := &Painter{c, func(_ context.Context, address string, _ int64) (string, []byte, error) {
		return "", []byte(address), nil
	}}
	for prompt, want := range map[string]string{"inline": "inline", "here": "from here", "elsewhere": "https://cdn.example/1.png"} {
		if got, err := p.Paint(t.Context(), prompt, "wide"); err != nil || string(got) != want {
			t.Errorf("%s: %q %v", prompt, got, err)
		}
	}
	if _, err := p.Paint(t.Context(), "none", ""); err == nil {
		t.Error("an answer without a picture was accepted")
	}
	var e *llm.Error
	if _, err := p.Paint(t.Context(), "refused", "tall"); !errors.As(err, &e) || !strings.Contains(err.Error(), "not allowed") || sent["size"] != "1024x1536" {
		t.Errorf("%v %v", err, sent)
	}
	// JSON has no byte 0x80, which is the first one of 16000.
	header := "RIFF\x28\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\ufffd\x3e\x00\x00\x00\x7d\x00\x00\x02\x00\x10\x00data\x04\x00\x00\x00"
	if got, err := (&Transcriber{c}).Transcribe(t.Context(), []byte("1234"), "pt"); err != nil || got != header+"1234" {
		t.Errorf("%q %v", got, err)
	}
	if got, err := (&Speaker{c, "dora"}).Speak(t.Context(), "olá", "mp3"); err != nil || string(got) != "sound" || sent["voice"] != "dora" || sent["input"] != "olá" || sent["response_format"] != "mp3" {
		t.Errorf("%q %v %v", got, err, sent)
	}
}
