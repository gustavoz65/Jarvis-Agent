package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// models is a service where some models are not there any more.
func models(t *testing.T, gone ...string) (address string, asked func() []string) {
	t.Helper()
	var names []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var sent struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Error(err)
		}
		names = append(names, sent.Model)
		if slices.Contains(gone, sent.Model) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"detail":"Not found for account"}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"red\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []string { defer func() { names = nil }(); return names }
}

// answering is a setup with something stored, that gets the answers.
func answering(stored map[string]string, answers ...string) (*wizard, *bytes.Buffer) {
	var out bytes.Buffer
	env := environment{in: strings.NewReader(strings.Join(answers, "\n") + "\n"), out: &out, settings: &settings{env: func(string) (string, bool) { return "", false }}}
	return &wizard{env: env, console: newConsole(env), set: stored}, &out
}

// Enter keeps the model that is stored. After one that does not work, it takes another.
func TestSetupOfTheModel(t *testing.T) {
	const kimi, nemotron = "moonshotai/kimi-k3.1-pro", "nvidia/nemotron-3-ultra-550b-a55b"
	address, asked := models(t, kimi)
	for name, tc := range map[string]struct {
		provider, stored string
		answers          []string
		want             string
		asked            []string
	}{
		"the stored one":       {"nvidia", "some/model", []string{"", "", "", ""}, "some/model", []string{"some/model"}},
		"the first time":       {"", "", []string{"", "a-key", "", "n"}, kimi, nil},
		"one that is gone":     {"nvidia", kimi, []string{"", "", "", "", "", "", "", "", ""}, nemotron, []string{kimi, nemotron}},
		"kept in spite of all": {"nvidia", kimi, []string{"", "", "", "", "n"}, kimi, []string{kimi}},
	} {
		w, out := answering(map[string]string{"DATABASE_URL": "elsewhere", "NVIDIA_BASE_URL": address, "NVIDIA_API_KEY": "k", "JARVIS_LLM_PROVIDER": tc.provider, "JARVIS_LLM_MODEL": tc.stored}, tc.answers...)
		if err := w.model(t.Context()); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		if got := asked(); w.set["JARVIS_LLM_MODEL"] != tc.want || w.set["JARVIS_LLM_PROVIDER"] != "nvidia" || !slices.Equal(got, tc.asked) {
			t.Errorf("%s: it stored %s and asked %q\n%s", name, w.set["JARVIS_LLM_MODEL"], got, out)
		}
	}
	w, out := answering(map[string]string{"JARVIS_LLM_PROVIDER": "openai", "JARVIS_LLM_MODEL": "mine", "OPENAI_COMPAT_BASE_URL": address, "OPENAI_COMPAT_API_KEY": "k"}, "", "", "", "", "n")
	if err := w.model(t.Context()); err != nil || w.set["JARVIS_LLM_PROVIDER"] != "openai" || w.set["JARVIS_LLM_MODEL"] != "mine" {
		t.Errorf("another service: %v %v\n%s", err, w.set, out)
	}
	// With the data in a container, Enter keeps the model of the service, and the other containers.
	w, out = answering(map[string]string{"DATABASE_URL": "elsewhere", "JARVIS_CONTAINERS": "jarvis-db,jarvis-ollama,jarvis-search", "NVIDIA_BASE_URL": address, "NVIDIA_API_KEY": "k", "JARVIS_LLM_PROVIDER": "nvidia", "JARVIS_LLM_MODEL": nemotron}, "2", "", "", "", "", "")
	step, err := w.start(t.Context())
	if err == nil {
		err = step(t.Context())
	}
	if err != nil || w.set["JARVIS_CONTAINERS"] != "jarvis-db,jarvis-search" || w.set["JARVIS_LLM_MODEL"] != nemotron {
		t.Errorf("only the model: %v %v\n%s", err, w.set, out)
	}
}

// A model that does not see for this account is not suggested again.
func TestSetupOfTheModelThatSees(t *testing.T) {
	sees := seers["nvidia"]
	address, asked := models(t, "old/model", sees[0])
	stored := func() map[string]string {
		return map[string]string{"DATABASE_URL": "elsewhere", "NVIDIA_BASE_URL": address, "NVIDIA_API_KEY": "k", "JARVIS_LLM_PROVIDER": "nvidia", "JARVIS_LLM_MODEL": "m", "JARVIS_VISION_MODELS": "nvidia:old/model"}
	}
	w, out := answering(stored(), "", "", "", "", "")
	if err := w.vision(t.Context()); err != nil || w.set["JARVIS_VISION_MODELS"] != "nvidia:"+sees[1] {
		t.Errorf("%v %v\n%s", err, w.set, out)
	}
	if got := asked(); !slices.Equal(got, []string{"old/model", sees[0], sees[1]}) || !strings.Contains(out.String(), "your account has no access to it") {
		t.Errorf("it asked %q\n%s", got, out)
	}
	address, _ = models(t, append([]string{"old/model"}, sees...)...)
	w, out = answering(stored(), slices.Repeat([]string{""}, 2*len(sees)+3)...)
	if err := w.vision(t.Context()); err != nil || w.set["JARVIS_VISION_MODELS"] != "" || !strings.Contains(out.String(), "[none]") {
		t.Errorf("when none works: %v %v\n%s", err, w.set, out)
	}
}
