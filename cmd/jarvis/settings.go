package main

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zalando/go-keyring"
)

// settings are the variables that `jarvis setup` stored on this machine. The environment wins over
// them. Credentials go to the keychain of the system where there is one: the file then says inKeychain.
type settings struct {
	path   string
	values map[string]string
	env    func(string) (string, bool)
	locked error    // a credential that the keychain did not return
	unread []string // the names of all of those
}

const inKeychain = "keychain:"

// secrets are the settings that hold a credential.
var secrets = []string{"DATABASE_URL", "NVIDIA_API_KEY", "OPENAI_COMPAT_API_KEY", searchKey, "JARVIS_IMAGE_API_KEY", "JARVIS_SPEECH_API_KEY", "JARVIS_LISTEN_API_KEY", "JARVIS_TOKEN", vaultKey, gatewayToken}

// settingsPath is JARVIS_CONFIG, or config.env in the configuration folder of the user.
func settingsPath(env func(string) (string, bool)) (string, error) {
	if p, _ := env("JARVIS_CONFIG"); p != "" {
		return filepath.Abs(p)
	}
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "jarvis", "config.env"), err
}

func loadSettings(env func(string) (string, bool)) (*settings, error) {
	s := &settings{values: map[string]string{}, env: env}
	var err error
	if s.path, err = settingsPath(env); err != nil {
		return s, nil //nolint:nilerr // without a home there is only the environment
	}
	f, err := os.Open(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("%s: %q is not NAME=value", s.path, name)
		}
		if _, set := env(name); value == inKeychain && !set {
			if value, err = keyring.Get(s.service(), name); err != nil {
				s.locked = fmt.Errorf("%s is in the keychain of the system, which did not return it (%w). Set it in the environment or run `jarvis setup`", name, err)
				s.unread = append(s.unread, name)
				value = ""
			}
		}
		s.values[name] = value
	}
	return s, lines.Err()
}

// backups is the folder for the copies of the data when the user chose none: next to the settings.
func (s *settings) backups() string {
	if s == nil || s.path == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.path), "backups")
}

// service separates the credentials of different configuration files.
func (s *settings) service() string { return "jarvis " + s.path }

func (s *settings) lookup(name string) (string, bool) {
	if v, ok := s.env(name); ok {
		return v, true
	}
	v, ok := s.values[name]
	return v, ok
}

// save replaces the stored settings and returns the credentials that had to stay in the file.
func (s *settings) save(values map[string]string) (exposed []string, err error) {
	off, _ := s.env("JARVIS_KEYCHAIN")
	var b strings.Builder
	b.WriteString("# Written by `jarvis setup`. Any variable of .env.example works here. Keep this file private.\n")
	for _, name := range slices.Sorted(maps.Keys(values)) {
		v := values[name]
		if strings.ContainsAny(v, "\r\n") {
			return nil, fmt.Errorf("%s has a line break", name)
		}
		if slices.Contains(secrets, name) && v != "" {
			if off != "off" && keyring.Set(s.service(), name, v) == nil {
				v = inKeychain
			} else {
				exposed = append(exposed, name)
			}
		}
		if v == "" && slices.Contains(s.unread, name) {
			v = inKeychain // it may still be there
		}
		fmt.Fprintf(&b, "%s=%s\n", name, v)
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(s.path+".tmp", []byte(b.String()), 0o600); err != nil {
		return nil, err
	}
	s.values = values
	return exposed, os.Rename(s.path+".tmp", s.path)
}
