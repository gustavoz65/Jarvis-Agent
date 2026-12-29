package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log/slog"
	"slices"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/config"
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

func newVoice(c config.Config) (media.Voice, error) {
	m := c.Tools.Media.Speech
	switch m.Provider {
	case "":
		return nil, nil
	case "system":
		return media.System{Name: c.Tools.Media.Voice}, nil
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

// CheckVoice says one word to nobody.
func CheckVoice(ctx context.Context, c config.Config) error {
	v, err := newVoice(c)
	if err != nil || v == nil {
		return err
	}
	_, err = v.Speak(ctx, "ok", v.Formats()[0])
	return err
}
