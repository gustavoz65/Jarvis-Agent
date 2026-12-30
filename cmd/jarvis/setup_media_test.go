package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// player replaces the program that plays the audio. What it plays goes to the file it returns.
func player(t *testing.T) (heard, cache string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the program that plays the audio is replaced only on Linux")
	}
	bin, cache := t.TempDir(), t.TempDir()
	heard = filepath.Join(bin, "heard")
	if err := os.WriteFile(filepath.Join(bin, "paplay"), []byte("#!/bin/sh\n/bin/cat \"$1\" >> "+heard+"\n/bin/echo >> "+heard+"\n"), 0o700); err != nil { //nolint:gosec // a program
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("XDG_CACHE_HOME", cache)
	return heard, cache
}

// setUpSpeech answers the questions about speech, with a service at the address.
func setUpSpeech(t *testing.T, address string, stored map[string]string, answers ...string) (map[string]string, string) {
	t.Helper()
	var out bytes.Buffer
	env := environment{in: strings.NewReader(strings.Join(answers, "\n") + "\n"), out: &out, settings: &settings{env: func(name string) (string, bool) {
		v, ok := map[string]string{"JARVIS_SPEECH_BASE_URL": address}[name]
		return v, ok
	}}}
	w := &wizard{env: env, console: newConsole(env), set: stored}
	if err := w.speech(t.Context()); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	return w.set, out.String()
}

// The setup tells whose voice it is, and the conversation does not ask twice for the same sentence.
func TestVoiceOfAService(t *testing.T) {
	heard, cache := player(t)
	const id = "0123456789abcdef0123456789abcdef"
	var said []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/model/"+id {
			_, _ = w.Write([]byte(`{"title":"Dora","author":{"nickname":"ana"}}`))
			return
		}
		var sent struct{ Text string }
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil || r.Header.Get("Authorization") != "Bearer the-key" {
			t.Errorf("%v %v", err, r.Header)
		}
		said = append(said, sent.Text)
		_, _ = w.Write([]byte("sound of " + sent.Text))
	}))
	defer srv.Close()
	run := func(answers ...string) (map[string]string, string) {
		t.Helper()
		return setUpSpeech(t, srv.URL, map[string]string{"JARVIS_SPEECH_MODEL": "of another service"}, answers...)
	}
	page := "https://fish.audio/m/" + id + "/"
	if set, out := run("y", "2", "the-key", "wrong", "y", page, "n", "n"); set["JARVIS_SPEECH_PROVIDER"] != "" || !strings.Contains(out, "Dora, @ana") || len(said) != 0 {
		t.Errorf("a voice that may not be used: %v %q\n%s", set, said, out)
	}
	set, out := run("y", "2", "the-key", page, "y", "y", "y", "2")
	if set[speakAllSetting] != "true" || set["JARVIS_SPEECH_PROVIDER"] != "fish" || set["JARVIS_SPEECH_VOICE"] != id || set[keepSetting] != "200" || set[speakSetting] != "true" || set["JARVIS_SPEECH_MODEL"] != "" || len(said) != 1 {
		t.Errorf("%v %q\n%s", set, said, out)
	}

	set["JARVIS_SPEECH_BASE_URL"] = srv.URL
	env := environment{lookup: func(name string) (string, bool) { v, ok := set[name]; return v, ok }} // no database: the server is elsewhere
	said = nil
	for range 2 {
		a, err := newAloud(env)
		if err != nil {
			t.Fatal(err)
		}
		a.say(t.Context(), "", "Done.")
		a.say(t.Context(), "", "The key is nvapi-"+strings.Repeat("aB3", 20)+".")
		a.finish()
		if err := a.problem(); err != nil {
			t.Error(err)
		}
	}
	if raw, _ := os.ReadFile(heard); len(said) != 1 || said[0] != "Done." || strings.Count(string(raw), "sound of Done.\n") != 2 {
		t.Errorf("said %q, heard %q", said, raw)
	}
	if files, _ := filepath.Glob(filepath.Join(cache, "jarvis", "said", "*.wav")); len(files) != 1 {
		t.Errorf("kept %q", files)
	}
}

// The setup tells that a voice is a copy, asks for the key again when it is refused, and speaks with a key
// that may not read about voices.
func TestVoiceOfElevenLabs(t *testing.T) {
	heard, _ := player(t)
	const id = "abcDEF01234567890xyz"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Xi-Api-Key")
		switch {
		case key != "full" && (key != "speaks" || r.Method == http.MethodGet):
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":{"status":"refused","message":"no permission for this"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/voices/"+id:
			_, _ = w.Write([]byte(`{"name":"Dora","category":"cloned","labels":{"accent":"brazilian"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/text-to-speech/"+id:
			_, _ = w.Write([]byte("sound"))
		default:
			t.Errorf("%s %s", r.Method, r.URL)
		}
	}))
	defer srv.Close()

	fish := map[string]string{"JARVIS_SPEECH_PROVIDER": "fish", "JARVIS_SPEECH_VOICE": "of fish", "JARVIS_SPEECH_API_KEY": "of fish", "JARVIS_SPEECH_MODEL": "of fish"}
	set, out := setUpSpeech(t, srv.URL, fish, "y", "3", "full", "https://elevenlabs.io/app/voice-library?voiceId="+id, "y", "y", "n", "")
	if set["JARVIS_SPEECH_PROVIDER"] != "elevenlabs" || set["JARVIS_SPEECH_VOICE"] != id || set["JARVIS_SPEECH_API_KEY"] != "full" || set["JARVIS_SPEECH_MODEL"] != "" || set[keepSetting] != "" {
		t.Errorf("%v\n%s", set, out)
	}
	if !strings.Contains(out, "Dora · brazilian") || !strings.Contains(out, voiceOrigin("cloned")) {
		t.Errorf("it does not tell what the voice is:\n%s", out)
	}
	// Enter keeps the service, its key and its voice.
	if set, out = setUpSpeech(t, srv.URL, set, "y", "", "", "", "y", "y", "n", ""); set["JARVIS_SPEECH_VOICE"] != id || set["JARVIS_SPEECH_API_KEY"] != "full" {
		t.Errorf("%v\n%s", set, out)
	}
	if set, out = setUpSpeech(t, srv.URL, map[string]string{}, "y", "3", "wrong", id, "y", "y", "speaks", "", "y", "y", "n", ""); set["JARVIS_SPEECH_API_KEY"] != "speaks" || set["JARVIS_SPEECH_VOICE"] != id || !strings.Contains(out, "no permission for this") {
		t.Errorf("%v\n%s", set, out)
	}
	if raw, _ := os.ReadFile(heard); string(raw) != "sound\nsound\nsound\n" {
		t.Errorf("heard %q", raw)
	}
}
