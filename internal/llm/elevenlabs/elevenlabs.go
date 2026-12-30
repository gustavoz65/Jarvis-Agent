// Package elevenlabs speaks with the voices of ElevenLabs.
package elevenlabs

import (
	"context"
	"net/http"
	"net/url"

	"github.com/gustavoz65/jarvis-agent/internal/llm/openaicompat"
)

const (
	// DefaultURL is the hosted service.
	DefaultURL = "https://api.elevenlabs.io"
	// DefaultModel is the one the service recommends for agents that speak.
	DefaultModel = "eleven_v4_turbo"
)

// formats are the names the service gives to the kinds of file. Those of a higher rate need a higher plan.
var formats = map[string]string{"mp3": "mp3_44100_128", "wav": "wav_24000"}

// Speaker reads texts aloud.
type Speaker struct {
	c            *openaicompat.Client
	model, voice string
}

// NewSpeaker builds a speaker. Options.Model names the model, and voice is the id of one that the account
// may use.
func NewSpeaker(o openaicompat.Options, voice string) *Speaker {
	o.Header, o.APIKey = map[string]string{"xi-api-key": o.APIKey}, ""
	return &Speaker{openaicompat.New(o), o.Model, voice}
}

// Formats are the kinds of file it can make.
func (*Speaker) Formats() []string { return []string{"mp3", "wav"} }

// Speak returns a file of audio.
func (s *Speaker) Speak(ctx context.Context, text, format string) ([]byte, error) {
	return s.c.Download(ctx, http.MethodPost, "/v1/text-to-speech/"+url.PathEscape(s.voice)+"?output_format="+formats[format],
		map[string]any{"text": text, "model_id": s.model})
}

// Voice is what the service says of a voice.
type Voice struct {
	Name        string            `json:"name"`
	Category    string            `json:"category"` // how it was made: premade, generated, cloned, professional...
	Description string            `json:"description"`
	Labels      map[string]string `json:"labels"`
}

// Credits returns how many characters were spoken in this period, and how many the plan has.
func (s *Speaker) Credits(ctx context.Context) (used, limit int64, err error) {
	var plan struct {
		Used  int64 `json:"character_count"`
		Limit int64 `json:"character_limit"`
	}
	err = s.c.Request(ctx, http.MethodGet, "/v1/user/subscription", nil, &plan)
	return plan.Used, plan.Limit, err
}

// About looks the voice up.
func (s *Speaker) About(ctx context.Context) (v Voice, err error) {
	return v, s.c.Request(ctx, http.MethodGet, "/v1/voices/"+url.PathEscape(s.voice), nil, &v)
}
