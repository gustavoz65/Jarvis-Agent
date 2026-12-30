package skills

import (
	"bytes"
	"embed"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
	"github.com/gustavoz65/jarvis-agent/internal/security"
)

// Library holds the skills that nobody of this installation wrote: the ones inside the program, and
// those of directories chosen by the operator. Files are read when asked, always inside the directory
// of their skill.
type Library struct {
	skills map[string]bundledSkill
	roots  []*os.Root
}

type bundledSkill struct {
	Summary
	from fs.FS
	dir  string
}

// shipped come with the program, so that they work after the installation and change with an update.
//
//go:embed bundled
var shipped embed.FS

const (
	maxFile  = 512 << 10
	maxFiles = 60
)

// Load finds the skills of the program and every SKILL.md below the directories, which win over one of
// the program with the same name. A broken file is logged and left out.
func Load(dirs []string, log *slog.Logger) (*Library, error) {
	l := &Library{skills: map[string]bundledSkill{}}
	for _, dir := range dirs {
		root, err := os.OpenRoot(dir)
		if err != nil {
			l.Close()
			return nil, fmt.Errorf("skills directory: %w", err)
		}
		l.roots = append(l.roots, root)
		if err := l.add(root.FS(), dir, log); err != nil {
			l.Close()
			return nil, err
		}
	}
	if err := l.add(shipped, "the program", log); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *Library) add(from fs.FS, name string, log *slog.Logger) error {
	err := fs.WalkDir(from, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "SKILL.md" {
			return err
		}
		s, ok, err := readHeader(from, p)
		switch {
		case err != nil:
			log.Warn("skill left out", "file", path.Join(name, p), "err", err)
		case ok && l.skills[s.Name].from == nil: // the first one wins
			l.skills[s.Name] = s
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("skills directory %s: %w", name, err)
	}
	return nil
}

// Close releases the directories.
func (l *Library) Close() {
	for _, r := range l.roots {
		_ = r.Close()
	}
}

type header struct {
	Name        string   `yaml:"name,omitempty"`
	Description string   `yaml:"description"`
	Platforms   []string `yaml:"platforms,omitempty"`
}

// readHeader parses the metadata of a SKILL.md. ok is false for skills of other systems.
func readHeader(from fs.FS, p string) (s bundledSkill, ok bool, err error) {
	raw, err := readText(from, p)
	if err != nil {
		return s, false, err
	}
	meta, _, err := split(raw)
	if err != nil {
		return s, false, err
	}
	var h header
	if err := yaml.Unmarshal(meta, &h); err != nil {
		return s, false, fmt.Errorf("metadata: %w", err)
	}
	h.Description = strings.Join(strings.Fields(h.Description), " ")
	if len(h.Name) > 64 || !namePattern.MatchString(h.Name) || h.Description == "" {
		return s, false, fmt.Errorf("a name and a description are required")
	}
	if n := maxDescription; utf8.RuneCountInString(h.Description) > n {
		h.Description = string([]rune(h.Description)[:n-1]) + "…"
	}
	system := map[string]string{"darwin": "macos"}[runtime.GOOS]
	if system == "" {
		system = runtime.GOOS
	}
	if len(h.Platforms) > 0 && !slices.Contains(h.Platforms, system) {
		return s, false, nil
	}
	return bundledSkill{Summary{Name: h.Name, Description: h.Description, Origin: Bundled}, from, path.Dir(p)}, true, nil
}

// Format writes a skill as the user edits it: the description between two lines of ---, and the text.
func Format(description, content string) ([]byte, error) {
	meta, err := yaml.Marshal(header{Description: description})
	if err != nil {
		return nil, err
	}
	return fmt.Appendf(nil, "---\n%s---\n\n%s\n", meta, strings.TrimSpace(content)), nil
}

// Parse reads what Format wrote, after the user changed it.
func Parse(raw []byte) (description, content string, err error) {
	meta, body, err := split(bytes.TrimPrefix(raw, []byte("\ufeff")))
	if err != nil {
		return "", "", err
	}
	var h header
	if err := yaml.Unmarshal(meta, &h); err != nil {
		return "", "", fmt.Errorf("metadata: %w", err)
	}
	return strings.Join(strings.Fields(h.Description), " "), strings.TrimSpace(string(body)), nil
}

// split separates the YAML metadata, between two lines of ---, from the Markdown.
func split(raw []byte) (meta, body []byte, err error) {
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	rest, ok := bytes.CutPrefix(raw, []byte("---\n"))
	if !ok {
		return nil, nil, fmt.Errorf("no metadata at the start")
	}
	meta, body, ok = bytes.Cut(rest, []byte("\n---"))
	if !ok {
		return nil, nil, fmt.Errorf("the metadata does not end")
	}
	return meta, bytes.TrimLeft(body, "-\n"), nil
}

func readText(from fs.FS, p string) ([]byte, error) {
	f, err := from.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", p)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxFile || !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return nil, fmt.Errorf("%s is not a text file of up to %d bytes", p, maxFile)
	}
	return raw, nil
}

func (l *Library) list() []Summary {
	if l == nil {
		return nil
	}
	out := make([]Summary, 0, len(l.skills))
	for _, s := range l.skills {
		out = append(out, s.Summary)
	}
	return out
}

func (l *Library) has(name string) bool { return l != nil && l.skills[name].from != nil }

func (l *Library) open(name, file string) (Document, error) {
	if !l.has(name) {
		return Document{}, apperr.NotFoundf("there is no skill %q", name)
	}
	s := l.skills[name]
	target := path.Join(s.dir, "SKILL.md")
	if file != "" {
		clean := path.Clean("/" + file)[1:]
		if security.IsSecretPath(clean) {
			return Document{}, apperr.Forbiddenf("this file cannot be read")
		}
		target = path.Join(s.dir, clean)
	}
	raw, err := readText(s.from, target)
	if err != nil {
		return Document{}, apperr.NotFoundf("cannot open that file of the skill %q", name)
	}
	if file != "" {
		return Document{Name: name, File: file, Content: string(raw)}, nil
	}
	_, body, err := split(raw)
	if err != nil {
		return Document{}, err
	}
	return Document{Name: name, Files: l.files(name), Content: string(body)}, nil
}

// files lists what comes with a skill besides its text.
func (l *Library) files(skill string) []string {
	if !l.has(skill) {
		return nil
	}
	s := l.skills[skill]
	var out []string
	_ = fs.WalkDir(s.from, s.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable directory only shortens the list
		}
		if name := strings.TrimPrefix(p, s.dir+"/"); d.Type().IsRegular() && d.Name() != "SKILL.md" && !strings.HasPrefix(d.Name(), ".") {
			out = append(out, name)
		}
		if len(out) == maxFiles {
			return fs.SkipAll
		}
		return nil
	})
	return out
}
