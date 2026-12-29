// Package fish speaks with the voices of Fish Audio.
package fish

import (
	"context"
	"net/http"
	"net/url"

	"github.com/gustavoz65/jarvis-agent/internal/llm/openaicompat"
)

const (
	// DefaultURL is the hosted service.
	DefaultURL = "https://api.fish.audio"
	// DefaultModel is the one of the free tier, so that nothing is charged unless somebody asks for it.
	DefaultModel = "s3-pro-free"
)

// Speaker reads texts aloud.
type Speaker struct {
	c     *openaicompat.Client
	voice string
}

// NewSpeaker builds a speaker. Options.Model names the model, and voice is the id of one of the library.
func NewSpeaker(o openaicompat.Options, voice string) *Speaker {
	o.Header = map[string]string{"model": o.Model}
	return &Speaker{openaicompat.New(o), voice}
}

// Formats are the kinds of file it can make.
func (*Speaker) Formats() []string { return []string{"mp3", "wav", "opus"} }

// Speak returns a file of audio.
func (s *Speaker) Speak(ctx context.Context, text, format string) ([]byte, error) {
	body := map[string]any{"text": text, "format": format, "latency": "balanced"}
	if s.voice != "" {
		body["reference_id"] = s.voice
	}
	return s.c.Download(ctx, http.MethodPost, "/v1/tts", body)
}

// Voice is what the library says of a voice.
type Voice struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Languages   []string `json:"languages"`
	Tags        []string `json:"tags"`
	Author      struct {
		Nickname string `json:"nickname"`
	} `json:"author"`
}

// About looks the voice up in the library.
func (s *Speaker) About(ctx context.Context) (v Voice, err error) {
	return v, s.c.Request(ctx, http.MethodGet, "/model/"+url.PathEscape(s.voice), nil, &v)
}
