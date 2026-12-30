// Package backup keeps copies of the data of the agent in files, one for each day.
package backup

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	// ErrNotOne means that a file is not a backup, or lost a part.
	ErrNotOne = errors.New("this file is not a backup of Jarvis")
	// ErrNewer means that a later version of the program made the backup.
	ErrNewer = errors.New("a newer version of Jarvis made this backup; update this one first")
	// ErrBusy means that somebody was using the data that a backup would replace.
	ErrBusy = errors.New("another Jarvis is using the database")
)

// Data is what is copied. The stores that restore a copy document it in their Restore.
type Data interface {
	Dump(ctx context.Context, w io.Writer) error
	Holds(ctx context.Context) (Contents, error)
}

// Contents counts what the user would miss.
type Contents struct{ Memories, Conversations, Cards int64 }

// Copy is a file with everything of one instant.
type Copy struct {
	Path string
	At   time.Time
	Size int64
}

const (
	prefix, suffix = "jarvis-", ".gz"
	layout         = "2006-01-02-150405"
	unfinished     = ".partial"
)

// Folder has the copies. Whoever reads a file knows everything the agent does, so they are only for the user.
type Folder struct {
	Dir  string
	Days int // with a copy that stay
	Data Data
	Now  func() time.Time

	mu      sync.Mutex // one copy at a time
	last    sync.Mutex
	problem error
}

// List returns the copies, the newest first.
func List(dir string) ([]Copy, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Copy
	for _, e := range entries {
		name := strings.TrimSuffix(strings.TrimPrefix(e.Name(), prefix), suffix)
		at, err := time.ParseInLocation(layout, name, time.Local)
		if err != nil || e.Name() != prefix+name+suffix {
			continue
		}
		if info, err := e.Info(); err == nil { // it may have just been erased
			out = append(out, Copy{filepath.Join(dir, e.Name()), at, info.Size()})
		}
	}
	slices.SortFunc(out, func(a, b Copy) int { return b.At.Compare(a.At) })
	return out, nil
}

// Save makes a copy now. It erases nothing.
func (f *Folder) Save(ctx context.Context) (Copy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.save(ctx)
}

func (f *Folder) save(ctx context.Context) (c Copy, err error) {
	// Only the last folder is created: when a disk is not there, its files must not end up in another.
	if err := os.Mkdir(f.Dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return c, err
	}
	tmp, err := os.CreateTemp(f.Dir, prefix+"*"+unfinished) // only the user can read it
	if err != nil {
		return c, err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	z := gzip.NewWriter(tmp)
	c.At = f.Now().Truncate(time.Second)
	if err = f.Data.Dump(ctx, z); err != nil {
		return c, err
	}
	if err = errors.Join(z.Close(), tmp.Sync()); err != nil {
		return c, err
	}
	info, err := tmp.Stat()
	if err != nil {
		return c, err
	}
	if err = tmp.Close(); err != nil {
		return c, err
	}
	for c.Size = info.Size(); ; c.At = c.At.Add(time.Second) { // never over another one
		c.Path = filepath.Join(f.Dir, prefix+c.At.In(time.Local).Format(layout)+suffix)
		if _, err := os.Lstat(c.Path); errors.Is(err, fs.ErrNotExist) {
			break
		}
	}
	return c, os.Rename(tmp.Name(), c.Path)
}

// Daily makes the copy of today if there is none, and erases those of the oldest days. When the data was
// lost there is nothing to copy, and the copies that still have it stay.
func (f *Folder) Daily(ctx context.Context) error {
	err := f.daily(ctx)
	if ctx.Err() != nil {
		return nil // the next start makes it
	}
	f.last.Lock()
	defer f.last.Unlock()
	f.problem = err
	return err
}

func (f *Folder) daily(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	list, err := List(f.Dir)
	if err != nil {
		return err
	}
	if len(list) > 0 && day(list[0].At) == day(f.Now()) {
		return nil
	}
	if has, err := f.Data.Holds(ctx); err != nil || has == (Contents{}) {
		return err
	}
	made, err := f.save(ctx)
	if err != nil {
		return err
	}
	days, before := 0, ""
	for _, c := range append([]Copy{made}, list...) {
		if d := day(c.At); d != before {
			days, before = days+1, d
		}
		if days > f.Days {
			err = errors.Join(err, os.Remove(c.Path))
		}
	}
	return errors.Join(err, f.sweep())
}

func day(t time.Time) string { return t.In(time.Local).Format(time.DateOnly) }

// sweep erases what a program that was killed left.
func (f *Folder) sweep() error {
	entries, err := os.ReadDir(f.Dir)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), prefix) || !strings.HasSuffix(e.Name(), unfinished) {
			continue
		}
		if info, statErr := e.Info(); statErr == nil && f.Now().Sub(info.ModTime()) > 24*time.Hour {
			err = errors.Join(err, os.Remove(filepath.Join(f.Dir, e.Name())))
		}
	}
	return err
}

// Problem returns why the last daily copy failed, once.
func (f *Folder) Problem() error {
	f.last.Lock()
	defer f.last.Unlock()
	err := f.problem
	f.problem = nil
	return err
}

// Renew leaves only a copy of what there is now, after the user asked to forget the rest.
func (f *Folder) Renew(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	list, err := List(f.Dir)
	if err != nil || len(list) == 0 {
		return err
	}
	made, err := f.save(ctx)
	if err != nil {
		return err
	}
	for _, c := range list {
		if c.Path != made.Path {
			err = errors.Join(err, os.Remove(c.Path))
		}
	}
	return err
}

// Read opens a copy to restore it. A file that lost its end fails only when the end is reached, so what is
// done with it must be undone then.
func Read(path string, use func(io.Reader) error) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	z, err := gzip.NewReader(file)
	if err != nil {
		return ErrNotOne
	}
	r := &watched{r: z}
	if err = use(r); err != nil && r.err != nil {
		return fmt.Errorf("%w (%w)", ErrNotOne, r.err)
	}
	return err
}

// watched remembers the failure of a reader, because who uses it may tell another.
type watched struct {
	r   io.Reader
	err error
}

func (w *watched) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		w.err = err
	}
	return n, err
}
