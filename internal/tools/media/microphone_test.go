package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

// sound is noise of the room, with somebody speaking between two moments. Speech goes up and down in the
// rhythm of syllables.
func sound(lasts, from, to time.Duration, noise, voice float64) []byte {
	r := rand.New(rand.NewPCG(1, 2))
	at := func(d time.Duration) int { return int(d.Seconds() * SampleRate) }
	b := make([]byte, 0, at(lasts)*2)
	for i := range at(lasts) {
		v := noise * r.NormFloat64()
		if i >= at(from) && i < at(to) {
			t := float64(i-at(from)) / SampleRate
			v += voice * math.Abs(math.Sin(2*math.Pi*2*t)) * math.Sin(2*math.Pi*180*t)
		}
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(math.MaxInt16*max(-1, min(1, v)))))
	}
	return b
}

func TestListen(t *testing.T) {
	t.Parallel()
	const s, ms = time.Second, time.Millisecond
	zeros := make([]byte, SampleRate*2/5)
	click := sound(20*s, 0, 0, 0.001, 0)
	for i := range 800 {
		binary.LittleEndian.PutUint16(click[SampleRate*2+i*2:], 20000)
	}
	for name, c := range map[string]struct {
		in       []byte
		from, to time.Duration // that must be there; none when nothing is heard
		err      error
	}{
		"quiet room":         {sound(8*s, 2*s, 4*s, 0.001, 0.3), 2 * s, 4 * s, nil},
		"noisy room":         {sound(8*s, 2*s, 4*s, 0.01, 0.3), 2 * s, 4 * s, nil},
		"low voice":          {sound(8*s, 2*s, 4*s, 0.0005, 0.02), 2 * s, 4 * s, nil},
		"speaks right away":  {sound(8*s, 0, 3*s, 0.001, 0.3), 0, 3 * s, nil},
		"starting with zero": {append(bytes.Clone(zeros), sound(8*s, s, 3*s, 0.001, 0.3)...), 1200 * ms, 3200 * ms, nil},
		"perfect silence":    {append(append(make([]byte, SampleRate*2), sound(2*s, 0, 2*s, 0, 0.3)...), make([]byte, SampleRate*8)...), s, 3 * s, nil},
		"nobody speaks":      {sound(20*s, 0, 0, 0.003, 0), 0, 0, nil},
		"a click":            {click, 0, 0, nil},
		"muted":              {make([]byte, SampleRate*2*20), 0, 0, ErrMuted},
		"unplugged":          {sound(s, 0, 0, 0.003, 0), 0, 0, io.ErrUnexpectedEOF},
	} {
		t.Run(name, func(t *testing.T) {
			in := bytes.NewReader(c.in)
			got, err := Listen(t.Context(), in, nil, func(loud float64) {
				if !(loud >= 0 && loud <= 1) {
					t.Fatalf("%v", loud)
				}
			})
			if !errors.Is(err, c.err) {
				t.Fatalf("%v, want %v", err, c.err)
			}
			if c.to == 0 {
				if got != nil {
					t.Errorf("heard %d bytes", len(got))
				}
				return
			}
			length := time.Duration(len(got)/2) * s / SampleRate
			start := bytes.Index(c.in, got)
			begins := time.Duration(start/2) * s / SampleRate
			if start < 0 || begins > c.from || begins+length < c.to || length > c.to-c.from+1100*ms {
				t.Errorf("heard from %s to %s, want %s to %s", begins, begins+length, c.from, c.to)
			}
		})
	}
}

// loop repeats a sound for ever.
type loop struct {
	sound []byte
	at    int
}

func (l *loop) Read(p []byte) (int, error) {
	n := copy(p, l.sound[l.at:])
	l.at = (l.at + n) % len(l.sound)
	return n, nil
}

func TestListenStops(t *testing.T) {
	t.Parallel()
	endless := func(voice float64) io.Reader {
		return io.MultiReader(bytes.NewReader(sound(time.Second, 0, 0, 0.001, 0)), &loop{sound: sound(time.Second, 0, time.Second, 0.001, voice)})
	}
	enough := make(chan struct{})
	frames := 0
	got, err := Listen(t.Context(), endless(0.3), enough, func(float64) {
		if frames++; frames == 100 {
			close(enough) // the user pressed Enter
		}
	})
	if err != nil || len(got) < 2*SampleRate*3/2 || len(got) > 2*SampleRate*3 {
		t.Errorf("Enter: %d bytes, %v", len(got), err)
	}
	if got, err := Listen(t.Context(), endless(0), enough, nil); got != nil || err != nil {
		t.Errorf("Enter before anything was said: %d bytes, %v", len(got), err)
	}
	if got, err := Listen(t.Context(), endless(0.3), nil, nil); err != nil || len(got) > 2*SampleRate*62 {
		t.Errorf("somebody who does not stop: %d bytes, %v", len(got), err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Listen(ctx, endless(0.3), nil, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
