package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A credential that the keychain did not return is not erased when another part is changed.
func TestKeepsACredentialItCouldNotRead(t *testing.T) {
	s := &settings{path: filepath.Join(t.TempDir(), "config.env"), env: func(name string) (string, bool) { return "off", name == "JARVIS_KEYCHAIN" }, unread: []string{"NVIDIA_API_KEY"}}
	if _, err := s.save(map[string]string{"NVIDIA_API_KEY": "", "JARVIS_LLM_MODEL": "m"}); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(s.path); !strings.Contains(string(raw), "NVIDIA_API_KEY="+inKeychain+"\n") {
		t.Errorf("%s", raw)
	}
}
