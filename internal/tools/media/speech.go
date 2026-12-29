package media

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// Voice reads a text aloud into a file of the given format, one of Formats.
type Voice interface {
	Speak(ctx context.Context, text, format string) ([]byte, error)
	Formats() []string
}

// Synthesize is the tool over a Voice.
type Synthesize struct {
	Voice Voice
	Files Files
}

// Definition implements tools.Tool.
func (s *Synthesize) Definition() tools.Definition {
	return tools.Definition{ID: "speech.synthesize", Effect: permissions.Write, Location: tools.Local, Concurrency: tools.Scoped, Idempotent: true, Timeout: 3 * time.Minute,
		Permissions: []string{permissions.MediaUse, permissions.FSWrite},
		Description: "Turn a text into speech and save the audio in the workspace. Write numbers and abbreviations as they are said.",
		Parameters: fmt.Sprintf(`{"type":"object","additionalProperties":false,"required":["text","path"],"properties":{
			"text":{"type":"string","minLength":1,"maxLength":4000},
			"path":{"type":"string","description":"Where to save it, ending in .%s"}}}`, strings.Join(s.Voice.Formats(), " or ."))}
}

// Scope implements tools.Scoper.
func (*Synthesize) Scope(c tools.Call) tools.Scope { return written(c) }

// Execute implements tools.Tool.
func (s *Synthesize) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	var a struct{ Text, Path string }
	if err := c.Bind(&a); err != nil {
		return tools.Result{}, err
	}
	format, err := extension(a.Path, s.Voice.Formats())
	if err == nil {
		err = leaking(a.Text)
	}
	if err != nil {
		return tools.Result{}, err
	}
	audio, err := s.Voice.Speak(ctx, a.Text, format)
	if err != nil {
		if ctx.Err() != nil {
			return tools.Result{}, context.Cause(ctx)
		}
		return tools.Result{}, tools.Failf(tools.KindUnavailable, "the speech was not made: %v", err)
	}
	if len(audio) == 0 {
		return tools.Result{}, tools.Failf(tools.KindFailed, "the voice returned no audio")
	}
	audio = complete(audio)
	return tools.JSON(map[string]any{"path": a.Path, "bytes": len(audio)}), s.Files.WriteFile(a.Path, audio)
}

// complete corrects the sizes in the header of a WAV file. A service that sends the audio while it
// makes it does not know them yet, and some players refuse the file.
func complete(audio []byte) []byte {
	if len(audio) < 12 || string(audio[:4]) != "RIFF" || string(audio[8:12]) != "WAVE" {
		return audio
	}
	audio = slices.Clone(audio)
	size := func(at, n int) {
		binary.LittleEndian.PutUint32(audio[at:], uint32(n)) //nolint:gosec // smaller than maxMedia
	}
	size(4, len(audio)-8)
	for at := 12; at+8 <= len(audio); {
		n, rest := int(binary.LittleEndian.Uint32(audio[at+4:])), len(audio)-at-8
		if string(audio[at:at+4]) == "data" && (n == 0 || n > rest) {
			size(at+4, rest)
			break
		}
		at += 8 + n + n%2
	}
	return audio
}

// Kept says again what was already said without asking the voice. Once the files pass the limit, the
// ones that were not used for longer are erased.
type Kept struct {
	Voice
	Of    string // tells the voices and their settings apart
	Dir   string
	Limit int64 // bytes
}

// Speak implements Voice.
func (k Kept) Speak(ctx context.Context, text, format string) ([]byte, error) {
	sum := sha256.Sum256([]byte(k.Of + "\x00" + text))
	file := filepath.Join(k.Dir, hex.EncodeToString(sum[:])+"."+format)
	if audio, err := os.ReadFile(file); err == nil {
		now := time.Now()
		return audio, os.Chtimes(file, now, now)
	}
	audio, err := k.Voice.Speak(ctx, text, format)
	if err != nil || len(audio) == 0 {
		return audio, err
	}
	return audio, k.keep(file, audio)
}

func (k Kept) keep(file string, audio []byte) error {
	if err := os.MkdirAll(k.Dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(file+".new", audio, 0o600); err != nil {
		return err
	}
	if err := os.Rename(file+".new", file); err != nil { // never half a file under the final name
		return err
	}
	list, err := os.ReadDir(k.Dir)
	if err != nil {
		return err
	}
	var files []fs.FileInfo
	for _, e := range list {
		if info, err := e.Info(); err == nil { // another conversation may erase at the same time
			files = append(files, info)
		}
	}
	slices.SortFunc(files, func(a, b fs.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
	total := int64(0)
	for _, f := range files {
		if total += f.Size(); total > k.Limit {
			if err := os.Remove(filepath.Join(k.Dir, f.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
