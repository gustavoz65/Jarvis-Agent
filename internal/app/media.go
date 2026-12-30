package app

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/config"
	"github.com/gustavoz65/jarvis-agent/internal/llm/elevenlabs"
	"github.com/gustavoz65/jarvis-agent/internal/llm/fish"
	"github.com/gustavoz65/jarvis-agent/internal/llm/nvidia"
	"github.com/gustavoz65/jarvis-agent/internal/llm/openaicompat"
	"github.com/gustavoz65/jarvis-agent/internal/security"
	"github.com/gustavoz65/jarvis-agent/internal/tools/media"
	"github.com/gustavoz65/jarvis-agent/internal/tools/web"
)

const mediaTimeout = 5 * time.Minute

// newVision returns nil when no model that sees is configured.
func (a *App) newVision(fetch *web.Fetch) (*media.Vision, error) {
	routes := a.Config.Tools.Media.Vision
	if len(routes) == 0 {
		return nil, nil
	}
	p, err := chain(a.Config.LLM, routes, a.Log)
	if err != nil {
		return nil, err
	}
	return &media.Vision{Provider: p, Web: fetch, Remote: slices.ContainsFunc(routes, func(r config.Route) bool { return remote(r.Provider) })}, nil
}

// service completes the configuration of a media service with that of the provider.
func service(c config.LLM, m config.MediaService) (openaicompat.Options, error) {
	o, err := vendor(c, m.Provider, m.Model)
	if m.Provider == "nvidia" {
		o.BaseURL = nvidia.DefaultImagesURL
	}
	if m.URL != "" {
		if o.BaseURL = m.URL; m.Provider == "openai" {
			o.APIKey = "" // the key of the conversation belongs to another address
		}
	}
	if m.Key != "" {
		o.APIKey = m.Key.Reveal()
	}
	o.Total = mediaTimeout
	return o, err
}

func newPainter(c config.Config, fetch *web.Fetch) (media.Painter, error) {
	m := c.Tools.Media.Image
	if m.Provider == "" {
		return nil, nil
	}
	if m.Model == "" {
		return nil, errors.New("JARVIS_IMAGE_MODEL is required")
	}
	o, err := service(c.LLM, m)
	switch {
	case err != nil:
		return nil, err
	case m.Provider == "nvidia":
		return nvidia.NewPainter(o), nil
	case o.BaseURL == "":
		return nil, errors.New("JARVIS_IMAGE_BASE_URL or OPENAI_COMPAT_BASE_URL is required")
	}
	return openaicompat.NewPainter(o, fetch.Download), nil
}

// NewVoice returns who speaks, or nil when nobody is configured.
func NewVoice(c config.Config) (media.Voice, error) {
	m := c.Tools.Media.Speech
	switch m.Provider {
	case "":
		return nil, nil
	case "system":
		return media.System{Name: c.Tools.Media.Voice}, nil
	case "fish":
		return newFish(c), nil
	case "elevenlabs":
		return newElevenLabs(c), nil
	}
	o, err := service(c.LLM, m)
	if err == nil && (m.Model == "" || o.BaseURL == "") {
		err = errors.New("JARVIS_SPEECH_MODEL and JARVIS_SPEECH_BASE_URL (or OPENAI_COMPAT_BASE_URL) are required")
	}
	if err != nil {
		return nil, err
	}
	return openaicompat.NewSpeaker(o, c.Tools.Media.Voice), nil
}

// NewEar returns who writes down what the user says, or nil when nobody is configured. ElevenLabs does it
// with the key that already speaks.
func NewEar(c config.Config) (media.Ear, error) {
	m, speech := c.Tools.Media.Listen, c.Tools.Media.Speech
	if m.Provider == "" && speech.Provider == "elevenlabs" {
		m.Provider = speech.Provider
	}
	if m.Provider == speech.Provider && m.URL == "" {
		m.URL, m.Key = speech.URL, cmp.Or(m.Key, speech.Key)
	}
	switch m.Provider {
	case "", "off":
		return nil, nil
	case "elevenlabs":
		if m.Key == "" {
			return nil, errors.New("JARVIS_LISTEN_API_KEY is required")
		}
		return elevenlabs.NewTranscriber(library(m, elevenlabs.DefaultURL, elevenlabs.DefaultEarModel)), nil
	}
	m.Model = cmp.Or(m.Model, "whisper-1") // the name that every service of this kind takes
	o, err := service(c.LLM, m)
	if err == nil && o.BaseURL == "" {
		err = errors.New("JARVIS_LISTEN_BASE_URL or OPENAI_COMPAT_BASE_URL is required")
	}
	if err != nil {
		return nil, err
	}
	return openaicompat.NewTranscriber(o), nil
}

func newFish(c config.Config) *fish.Speaker {
	return fish.NewSpeaker(library(c.Tools.Media.Speech, fish.DefaultURL, fish.DefaultModel), c.Tools.Media.Voice)
}

func newElevenLabs(c config.Config) *elevenlabs.Speaker {
	return elevenlabs.NewSpeaker(library(c.Tools.Media.Speech, elevenlabs.DefaultURL, elevenlabs.DefaultModel), c.Tools.Media.Voice)
}

// library reaches a service that has voices to choose from.
func library(m config.MediaService, address, model string) openaicompat.Options {
	return openaicompat.Options{BaseURL: cmp.Or(m.URL, address), Model: cmp.Or(m.Model, model), APIKey: m.Key.Reveal(),
		Dialect: openaicompat.Dialect{Name: m.Provider}, Idle: mediaTimeout, Total: mediaTimeout}
}

// AboutVoice tells what the service says of the configured voice, and how it was made if the service says
// so. Both are empty when it has no library.
func AboutVoice(ctx context.Context, c config.Config) (about, made string, err error) {
	var parts []string
	switch c.Tools.Media.Speech.Provider {
	case "fish":
		var v fish.Voice
		v, err = newFish(c).About(ctx)
		parts = []string{v.Title + ", @" + v.Author.Nickname, strings.Join(v.Languages, " "), strings.Join(v.Tags, " "), v.Description}
	case "elevenlabs":
		var v elevenlabs.Voice
		v, err = newElevenLabs(c).About(ctx)
		parts, made = []string{v.Name, v.Labels["language"], v.Labels["accent"], v.Description}, v.Category
	}
	if err != nil {
		return "", "", err
	}
	parts = slices.DeleteFunc(parts, func(s string) bool { return strings.TrimSpace(s) == "" })
	return strings.Join(parts, " · "), made, nil
}

// VoiceCredits returns what is left at the service that speaks, and what the plan has. Both are zero when
// it does not say.
func VoiceCredits(ctx context.Context, c config.Config) (left, limit int64, err error) {
	if c.Tools.Media.Speech.Provider != "elevenlabs" {
		return 0, 0, nil
	}
	used, limit, err := newElevenLabs(c).Credits(ctx)
	return max(0, limit-used), limit, err
}

// CheckVision shows a red picture to the model that sees and returns what it says.
func CheckVision(ctx context.Context, c config.Config) (string, error) {
	a := &App{Config: c, Log: slog.New(slog.DiscardHandler)}
	v, err := a.newVision(nil)
	if err != nil || v == nil {
		return "", err
	}
	red := image.NewRGBA(image.Rect(0, 0, 256, 256))
	draw.Draw(red, red.Bounds(), image.NewUniform(color.RGBA{R: 220, A: 255}), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, red); err != nil {
		return "", err
	}
	return v.Look(ctx, b.Bytes(), "Which color fills this picture? Answer with one word.")
}

// CheckPainter makes a small picture and throws it away.
func CheckPainter(ctx context.Context, c config.Config) error {
	p, err := newPainter(c, web.NewFetch(security.PublicTransport(10*time.Second)))
	if err != nil || p == nil {
		return err
	}
	raw, err := p.Paint(ctx, "a red apple on a white table", "square")
	if err == nil {
		_, _, err = image.DecodeConfig(bytes.NewReader(raw))
	}
	return err
}
