package main

import (
	"bytes"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// machine is a machine that was set up, whose user types the lines.
func machine(t *testing.T, stored map[string]string, lines ...string) (*wizard, *bytes.Buffer) {
	t.Helper()
	w, out := answering(maps.Clone(stored), lines...)
	w.env.settings = &settings{path: filepath.Join(t.TempDir(), "config.env"), values: stored, env: func(name string) (string, bool) { return "off", name == "JARVIS_KEYCHAIN" }}
	return w, out
}

// The panel tells what works, what does not and why, and what is off. A part that is changed leaves the rest.
func TestPanel(t *testing.T) {
	address, _ := models(t, "gone/model")
	voices := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Xi-Api-Key") == "only speaks":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"detail":{"message":"The API key you used is missing the permission voices_read to execute this operation."}}`)
		case r.Method != http.MethodGet:
			t.Error("looking at what works spent credit")
		case r.URL.Path == "/v1/user/subscription":
			_, _ = io.WriteString(w, `{"character_count":1500,"character_limit":40000}`)
		default:
			_, _ = io.WriteString(w, `{"name":"Dora","category":"generated","labels":{"accent":"brazilian"}}`)
		}
	}))
	defer voices.Close()
	folder := t.TempDir()
	stored := map[string]string{
		"DATABASE_URL": "postgres://ana:the-password@127.0.0.1:1/jarvis", "NVIDIA_BASE_URL": address, "NVIDIA_API_KEY": "k", "JARVIS_LLM_PROVIDER": "nvidia", "JARVIS_LLM_MODEL": "some/model", "JARVIS_LLM_FALLBACKS": "nvidia:gone/model",
		"JARVIS_WORKSPACE": folder, "JARVIS_VISION_MODELS": "nvidia:gone/model", "JARVIS_BROWSER_ENABLED": "false",
		"JARVIS_SPEECH_PROVIDER": "elevenlabs", "JARVIS_SPEECH_VOICE": "v", "JARVIS_SPEECH_API_KEY": "all", "JARVIS_SPEECH_BASE_URL": voices.URL,
	}
	has := func(out string, lines ...string) {
		t.Helper()
		text := strings.Join(strings.Fields(out), " ")
		for _, line := range lines {
			if !strings.Contains(text, line) {
				t.Errorf("it does not show %q:\n%s", line, out)
			}
		}
	}

	other := t.TempDir()
	w, out := machine(t, stored, "files", other, "")
	if all, err := w.panel(t.Context()); err != nil || all {
		t.Errorf("%v %v", all, err)
	}
	has(out.String(), "✗ Database 127.0.0.1:1", "it did not accept the connection", "✓ Model NVIDIA · some/model", "✗ Reserve model NVIDIA · gone/model", "✓ Files "+folder, "– Commands off", "– Browser off",
		"✗ See pictures NVIDIA · gone/model", "your account has no access to it", "✓ Voice ElevenLabs · 38.5k of 40.0k credits left · Dora", "✗ You", "✓ Files "+other)
	if strings.Contains(out.String(), "the-password") {
		t.Errorf("it shows the password:\n%s", out)
	}
	want := maps.Clone(stored)
	want["JARVIS_WORKSPACE"] = other
	again, err := loadSettings(func(name string) (string, bool) { return w.env.settings.path, name == "JARVIS_CONFIG" })
	if err != nil || !maps.Equal(again.values, want) {
		t.Errorf("it stored %v, not %v (%v)", again.values, want, err)
	}

	// The end of the input in the middle of a part changes nothing.
	w, out = machine(t, stored, "files")
	if _, err := w.panel(t.Context()); err == nil || w.set["JARVIS_WORKSPACE"] != folder {
		t.Errorf("%v %v\n%s", err, w.set, out)
	}
	if _, err := os.Stat(w.env.settings.path); err == nil {
		t.Error("a part that was left half way was stored")
	}

	stored["JARVIS_SPEECH_API_KEY"] = "only speaks"
	w, out = machine(t, stored)
	if _, err := w.panel(t.Context()); err != nil {
		t.Error(err)
	}
	has(out.String(), "● Voice ElevenLabs · the key may not read about the voice")

	w, _ = machine(t, stored)
	if err := w.run(t.Context(), []string{"garden"}); err == nil || !strings.Contains(err.Error(), "database, model, reserve model, files") {
		t.Errorf("a part that does not exist: %v", err)
	}
}

// A service that never answers does not hold the panel.
func TestPanelDoesNotWait(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	w, out := machine(t, map[string]string{"DATABASE_URL": "postgres://127.0.0.1:1/x", "NVIDIA_BASE_URL": srv.URL, "NVIDIA_API_KEY": "k", "JARVIS_LLM_PROVIDER": "nvidia", "JARVIS_LLM_MODEL": "m"}, "")
	w.limit = time.Second
	if _, err := w.panel(t.Context()); err != nil || !strings.Contains(out.String(), "it did not answer in 1 seconds") {
		t.Errorf("%v\n%s", err, out)
	}
}
