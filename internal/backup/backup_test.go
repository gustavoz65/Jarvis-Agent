package backup

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// notes is data that only counts how many times it was copied.
type notes struct {
	has  Contents
	text string
	err  error
}

func (n *notes) Holds(context.Context) (Contents, error) { return n.has, nil }
func (n *notes) Dump(_ context.Context, w io.Writer) error {
	_, err := io.WriteString(w, n.text)
	return errors.Join(err, n.err)
}

func names(t *testing.T, dir string) (out []string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestDaily(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.Local)
	data := &notes{has: Contents{Memories: 1}, text: "all of it"}
	f := &Folder{Dir: filepath.Join(t.TempDir(), "copies"), Days: 3, Data: data, Now: func() time.Time { return now }}
	run := func() {
		t.Helper()
		if err := f.Daily(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	run()
	now = now.Add(time.Hour)
	run() // today has one
	if got := names(t, f.Dir); !slices.Equal(got, []string{"jarvis-2026-12-01-090000.gz"}) {
		t.Fatalf("after two hours: %v", got)
	}
	if info, err := os.Stat(filepath.Join(f.Dir, "jarvis-2026-12-01-090000.gz")); err != nil || filepath.Separator == '/' && info.Mode().Perm() != 0o600 {
		t.Errorf("others can read it: %v %v", info.Mode(), err)
	}
	one, err := f.Save(t.Context()) // the user asks for more
	two, err2 := f.Save(t.Context())
	if err != nil || err2 != nil || one.Path == two.Path || len(names(t, f.Dir)) != 3 {
		t.Fatalf("two in the same second: %v %v %v %v", one, two, err, err2)
	}
	mine := filepath.Join(f.Dir, "jarvis-notes.gz")
	left := filepath.Join(f.Dir, "jarvis-1.partial")
	for _, name := range []string{mine, left} {
		if err := os.WriteFile(name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(left, now, now); err != nil {
		t.Fatal(err)
	}
	for range 3 { // days in which the program was used, not of the calendar
		now = now.AddDate(0, 0, 5)
		run()
	}
	want := []string{"jarvis-2026-12-06-100000.gz", "jarvis-2026-12-11-100000.gz", "jarvis-2026-12-16-100000.gz", "jarvis-notes.gz"}
	if got := names(t, f.Dir); !slices.Equal(got, want) {
		t.Errorf("the last three days: %v", got)
	}

	// An empty database is a lost one: its copies would push out those that have the data.
	data.has = Contents{}
	now = now.AddDate(0, 0, 1)
	run()
	if got := names(t, f.Dir); !slices.Equal(got, want) {
		t.Errorf("it copied nothing at all: %v", got)
	}

	data.has, data.err = Contents{Cards: 1}, errors.New("the disk is full")
	if err := f.Daily(t.Context()); err == nil || f.Problem() == nil || f.Problem() != nil {
		t.Errorf("a failure is told once: %v", err)
	}
	if got := names(t, f.Dir); !slices.Equal(got, want) {
		t.Errorf("a failure left something: %v", got)
	}

	data.err, data.text = nil, "what is left"
	if err := f.Renew(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := names(t, f.Dir); !slices.Equal(got, []string{"jarvis-2026-12-17-100000.gz", "jarvis-notes.gz"}) {
		t.Errorf("forgetting left copies: %v", got)
	}
	list, err := List(f.Dir)
	if err != nil || len(list) != 1 || !list[0].At.Equal(now) || list[0].Size == 0 {
		t.Fatalf("%v %v", list, err)
	}
	var text string
	read := func(r io.Reader) error {
		b, err := io.ReadAll(r)
		text = string(b)
		return err
	}
	if err := Read(list[0].Path, read); err != nil || text != "what is left" {
		t.Errorf("%q %v", text, err)
	}

	raw, _ := os.ReadFile(list[0].Path)
	if err := os.WriteFile(list[0].Path, raw[:len(raw)-6], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Read(list[0].Path, read); !errors.Is(err, ErrNotOne) {
		t.Errorf("a cut file: %v", err)
	}
	if err := Read(mine, read); !errors.Is(err, ErrNotOne) {
		t.Errorf("another file: %v", err)
	}
}

// A disk that is not plugged in is a failure, not a new folder somewhere else.
func TestSaveNeedsTheDisk(t *testing.T) {
	disk := filepath.Join(t.TempDir(), "disk")
	f := &Folder{Dir: filepath.Join(disk, "copies"), Days: 1, Data: &notes{}, Now: time.Now}
	if _, err := f.Save(t.Context()); err == nil {
		t.Error("it saved")
	}
	if _, err := os.Stat(disk); err == nil || !strings.Contains(err.Error(), "disk") {
		t.Errorf("it created the disk: %v", err)
	}
}
