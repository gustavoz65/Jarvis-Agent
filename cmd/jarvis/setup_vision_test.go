package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func seeing(address, stored string) map[string]string {
	set := map[string]string{"DATABASE_URL": "elsewhere", "NVIDIA_BASE_URL": address, "NVIDIA_API_KEY": "k", "JARVIS_LLM_PROVIDER": "nvidia", "JARVIS_LLM_MODEL": "m"}
	if stored != "" {
		set[visionSetting] = stored
	}
	return set
}

// The setup finds by itself a model that sees, and never stores one that does not.
func TestSetupOfTheModelThatSees(t *testing.T) {
	sees := seers["nvidia"]
	works := sees[1]
	address, asked := models(t, append([]string{"old/model"}, slices.DeleteFunc(slices.Clone(sees), func(n string) bool { return n == works })...)...)
	for name, tc := range map[string]struct {
		stored  string
		answers []string
		want    string
	}{
		"the first time":      {"", []string{""}, "nvidia:" + works},
		"the stored one":      {"nvidia:mine", []string{"", ""}, "nvidia:mine"},
		"a stored one, gone":  {"nvidia:old/model", []string{"", ""}, "nvidia:" + works},
		"nobody":              {"nvidia:mine", []string{"3"}, ""},
		"none, after nothing": {"nvidia:mine", []string{"", "none", "3"}, "nvidia:" + works},
	} {
		w, out := answering(seeing(address, tc.stored), tc.answers...)
		if err := w.vision(t.Context()); err != nil || w.set[visionSetting] != tc.want {
			t.Errorf("%s: %v, it stored %q\n%s", name, err, w.set[visionSetting], out)
		}
		if strings.Contains(out.String(), "the-account") {
			t.Errorf("it shows the account:\n%s", out)
		}
		asked()
	}

	address, _ = models(t, sees...)
	w, out := answering(seeing(address, ""), "", "1", sees[0], "1", "mine")
	if err := w.vision(t.Context()); err != nil || w.set[visionSetting] != "nvidia:mine" || !strings.Contains(out.String(), "your account has no access to it") || !strings.Contains(out.String(), "Which one? [2]") {
		t.Errorf("a name, after all failed: %v %v\n%s", err, w.set, out)
	}
	w, out = answering(seeing(address, ""), "", "3")
	if err := w.vision(t.Context()); err != nil || w.set[visionSetting] != "" {
		t.Errorf("nobody, after all failed: %v %v\n%s", err, w.set, out)
	}
}

// With a model of this machine nothing leaves it, and its container starts with Jarvis.
func TestSetupOfTheLocalModelThatSees(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Docker of this test is a shell script")
	}
	var made, looked string
	blind := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var sent struct {
			Model      string
			From       string
			Parameters map[string]int
		}
		_ = json.NewDecoder(r.Body).Decode(&sent)
		switch r.URL.Path {
		case "/api/version", "/v1/models/" + smallSeer:
		case "/api/create":
			if made = sent.Model; sent.From != localSeer || sent.Parameters["num_ctx"] != localSeerWindow {
				t.Errorf("%+v", sent)
			}
		case "/v1/chat/completions":
			if looked = sent.Model; blind {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"red\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	fakeDocker(t, `case "$1" in port) echo "`+strings.TrimPrefix(srv.URL, "http://")+`" ;; esac`)

	set := seeing("http://127.0.0.1:1", "")
	set["JARVIS_CONTAINERS"] = databaseContainer
	w, out := answering(set, "2")
	if err := w.vision(t.Context()); err != nil || w.set[visionSetting] != "ollama:"+smallSeer || w.set["JARVIS_CONTAINERS"] != "jarvis-db,jarvis-ollama" || made != smallSeer || looked != smallSeer {
		t.Fatalf("%v %v, made %q, looked %q\n%s", err, w.set, made, looked, out)
	}
	if _, err := w.testVision(t.Context()); err != nil {
		t.Errorf("the panel: %v", err)
	}
	// The other model may change, and its container stays.
	w.set["JARVIS_LLM_MODEL"], w.env.in = "some/model", strings.NewReader("")
	address, _ := models(t)
	w.set["NVIDIA_BASE_URL"] = address
	again, out := answering(w.set, "2", "", "", "", "")
	if err := again.modelAgain(t.Context()); err != nil || again.set["JARVIS_CONTAINERS"] != "jarvis-db,jarvis-ollama" {
		t.Errorf("%v %v\n%s", err, again.set, out)
	}

	blind = true
	w, out = answering(again.set, "2", "3")
	if err := w.vision(t.Context()); err != nil || w.set[visionSetting] != "" || w.set["JARVIS_CONTAINERS"] != databaseContainer {
		t.Errorf("one that does not see: %v %v\n%s", err, w.set, out)
	}
}

// The filter of the service is not a defect of this side, and may be over tomorrow.
func TestSetupOfThePictures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"artifacts":[{"base64":"","finishReason":"CONTENT_FILTERED"}]}`)
	}))
	defer srv.Close()
	for answer, want := range map[string]string{"": "nvidia", "n": ""} {
		set := seeing(srv.URL, "")
		set["JARVIS_IMAGE_BASE_URL"] = srv.URL
		w, out := answering(set, "y", answer)
		if err := w.painter(t.Context()); err != nil || w.set["JARVIS_IMAGE_PROVIDER"] != want || !strings.Contains(out.String(), "refused even an apple") {
			t.Errorf("%q: %v %v\n%s", answer, err, w.set, out)
		}
	}
}

// A yes to a suggestion accepts it: it is not the name of a folder.
func TestSetupOfTheFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Chdir(home)
	for answer, want := range map[string]string{"": filepath.Join(home, "jarvis"), "s": filepath.Join(home, "jarvis"), "Yes": filepath.Join(home, "jarvis"), "n": "", "nenhuma": "", "work": filepath.Join(home, "work")} {
		w, out := answering(map[string]string{}, answer)
		if err := w.folder(t.Context()); err != nil || w.set["JARVIS_WORKSPACE"] != want {
			t.Errorf("%q: %v, it stored %q, not %q\n%s", answer, err, w.set["JARVIS_WORKSPACE"], want, out)
		}
		if told := strings.Contains(out.String(), "The folder is "+want); told != (answer == "work") {
			t.Errorf("%q: %s", answer, out)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "s")); err == nil {
		t.Error("it made a folder of the answer")
	}
}
