package media

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
	"time"
)

// SampleRate is that of the audio of a microphone, which has one channel of 16 bits, little-endian.
const SampleRate = 16_000

// Ear writes down what was said in the audio of a microphone. The language is as in pt.
type Ear interface {
	Transcribe(ctx context.Context, audio []byte, language string) (string, error)
}

var (
	// ErrNoMicrophone says that this machine has none, or nothing that records from it.
	ErrNoMicrophone = errors.New("there is no microphone")
	// ErrMicrophoneRefused says that the system did not let the program use it.
	ErrMicrophoneRefused = errors.New("the system refused the microphone")
	// ErrMuted says that a microphone gives no sound at all, not even noise.
	ErrMuted = errors.New("the microphone gives only silence")
)

const (
	frame     = 30 * time.Millisecond
	frameSize = int(SampleRate*frame/time.Second) * 2 // bytes

	starts   = 4                                    // frames in a row that are speech, and not a click
	before   = int(500 * time.Millisecond / frame)  // kept from before the first of them
	pause    = int(1200 * time.Millisecond / frame) // of silence that end what is said
	after    = int(300 * time.Millisecond / frame)  // kept of that silence
	patience = int(10 * time.Second / frame)        // for the user to start
	longest  = int(time.Minute / frame)
	memory   = int(2500 * time.Millisecond / frame) // of the noise of the room; speech has a gap in less

	louder            = 10.0 // dB above the noise is speech
	quietest, noisest = -60.0, -30.0
)

// Listen returns what is said to a microphone, once the user stops talking or enough is closed. It returns
// nil when nobody spoke. heard, if any, gets how loud each moment is, from 0 to 1.
func Listen(ctx context.Context, microphone io.Reader, enough <-chan struct{}, heard func(loud float64)) ([]byte, error) {
	var audio []byte
	var noise []float64 // of the last frames
	speaking, alive, voiced, quiet := false, false, 0, 0
	for i := 0; ; i++ {
		b := make([]byte, frameSize)
		if _, err := io.ReadFull(microphone, b); err != nil {
			if ctx.Err() != nil {
				return nil, context.Cause(ctx)
			}
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		level := volume(b)
		if heard != nil {
			heard(min(1, max(0, (level-quietest)/(-10-quietest))))
		}
		audio = append(audio, b...)
		if level > math.Inf(-1) { // a microphone that is starting gives zeros
			alive = true
			if noise = append(noise, level); len(noise) > memory {
				noise = noise[1:]
			}
		}
		if len(noise) > 0 && level > min(noisest, max(quietest, slices.Min(noise)))+louder {
			voiced++
		} else {
			voiced = 0
		}
		if voiced > 1 { // one alone is a click
			quiet = 0
		} else {
			quiet++
		}
		select {
		case <-enough:
			if !speaking {
				return nil, nil
			}
			return audio, nil
		default:
		}
		switch {
		case !speaking && voiced == starts:
			speaking, i = true, 0
		case !speaking && i >= patience && !alive:
			return nil, ErrMuted
		case !speaking && i >= patience:
			return nil, nil
		case !speaking:
			audio = audio[max(0, len(audio)-(before+starts)*frameSize):]
		case quiet >= pause:
			return audio[:len(audio)-(pause-after)*frameSize], nil
		case i >= longest:
			return audio, nil
		}
	}
}

// volume is how loud some audio is, in dB below the loudest there can be.
func volume(b []byte) float64 {
	sum := 0.0
	for i := 0; i+1 < len(b); i += 2 {
		v := float64(int16(binary.LittleEndian.Uint16(b[i:]))) / math.MaxInt16 //nolint:gosec // the same bits, with a sign
		sum += v * v
	}
	return 10 * math.Log10(sum/float64(len(b)/2))
}
