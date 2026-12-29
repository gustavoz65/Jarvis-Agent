package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type counting struct {
	calls int
	err   error
}

func (*counting) Formats() []string { return []string{"wav"} }
func (c *counting) Speak(_ context.Context, text, _ string) ([]byte, error) {
	c.calls++
	return []byte(strings.Repeat(text, 100)), c.err
}

func TestWhatWasSaidIsNotMadeAgain(t *testing.T) {
	voice := &counting{}
	k := Kept{Voice: voice, Of: "a", Dir: filepath.Join(t.TempDir(), "said"), Limit: 250}
	say := func(k Kept, text string, calls int) {
		t.Helper()
		if got, err := k.Speak(t.Context(), text, "wav"); err != nil || string(got) != strings.Repeat(text, 100) || voice.calls != calls {
			t.Errorf("%s: %.10q %v, %d calls, want %d", text, got, err, voice.calls, calls)
		}
	}
	age := func(by time.Duration) { // the clock of the files may be coarse
		t.Helper()
		files, _ := filepath.Glob(filepath.Join(k.Dir, "*"))
		for _, f := range files {
			info, err := os.Stat(f)
			if err == nil {
				err = os.Chtimes(f, info.ModTime().Add(-by), info.ModTime().Add(-by))
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	say(k, "1", 1)
	age(time.Minute)
	say(k, "2", 2)
	age(time.Minute)
	say(k, "1", 2) // the most recent again
	age(time.Minute)
	say(k, "3", 3) // there is only room for two
	say(k, "1", 3)
	say(k, "2", 4)
	other := k
	other.Of = "b"
	say(other, "2", 5)
	files, err := filepath.Glob(filepath.Join(k.Dir, "*"))
	if err != nil || len(files) != 2 {
		t.Errorf("%d files: %v", len(files), err)
	}
	voice.err = errors.New("no credit")
	if _, err := k.Speak(t.Context(), "new", "wav"); !errors.Is(err, voice.err) {
		t.Errorf("%v", err)
	}
}

func TestSizesOfAStreamedFile(t *testing.T) {
	file := func(riff, data uint32, extra string) []byte {
		b := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, riff)...)
		b = append(append(b, "WAVEfmt "...), 2, 0, 0, 0, 7, 7)
		b = binary.LittleEndian.AppendUint32(append(b, "data"...), data)
		return append(append(b, "sound!"...), extra...)
	}
	right := file(28, 6, "")
	for _, unknown := range []uint32{0, 0xffffffff, 0x7fffffff} {
		if got := complete(file(unknown, unknown, "")); !bytes.Equal(got, right) {
			t.Errorf("%x: %q", unknown, got)
		}
	}
	tagged := file(38, 6, "LIST\x02\x00\x00\x00ab")
	if got := complete(tagged); !bytes.Equal(got, tagged) {
		t.Errorf("a whole file was changed: %q", got)
	}
	for _, other := range []string{"", "ID3 mp3", "RIFF\x00\x00\x00\x00WAVE", "RIFF\x00\x00\x00\x00WAVEdata"} {
		if got := complete([]byte(other)); len(got) != len(other) {
			t.Errorf("%q: %q", other, got)
		}
	}
}
