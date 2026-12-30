package openaicompat

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"

	"github.com/gustavoz65/jarvis-agent/internal/llm"
)

const maxMedia = 50 << 20

// Painter makes pictures over the /images/generations endpoint.
type Painter struct {
	c *Client
	// fetch gets a picture that the service only gives the address of.
	fetch func(ctx context.Context, address string, limit int64) (string, []byte, error)
}

// NewPainter builds a painter. Options.Model names the model.
func NewPainter(o Options, fetch func(ctx context.Context, address string, limit int64) (string, []byte, error)) *Painter {
	return &Painter{New(o), fetch}
}

// Paint returns the bytes of a picture. shape is square, wide or tall.
func (p *Painter) Paint(ctx context.Context, prompt, shape string) ([]byte, error) {
	size := map[string]string{"wide": "1536x1024", "tall": "1024x1536"}[shape]
	if size == "" {
		size = "1024x1024"
	}
	raw, err := p.c.request(ctx, http.MethodPost, p.c.o.BaseURL+"/images/generations", map[string]any{"model": p.c.o.Model, "prompt": prompt, "size": size, "n": 1})
	if err != nil {
		return nil, err
	}
	var out struct {
		Data []struct {
			B64 string `json:"b64_json"`
			URL string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Data) == 0 {
		return nil, p.c.fail(llm.ErrMalformed, "the answer has no picture", err)
	}
	if d := out.Data[0]; d.B64 != "" {
		return base64.StdEncoding.DecodeString(d.B64)
	}
	address, err := url.Parse(out.Data[0].URL)
	if err != nil {
		return nil, p.c.fail(llm.ErrMalformed, "the answer has no picture", nil)
	}
	if base, _ := url.Parse(p.c.o.BaseURL); address.Host != base.Host {
		_, picture, err := p.fetch(ctx, address.String(), maxMedia)
		return picture, err
	}
	return p.c.request(ctx, http.MethodGet, address.String(), nil) // the service itself, which may be on the private network
}

// Speaker reads texts aloud over the /audio/speech endpoint.
type Speaker struct {
	c     *Client
	voice string
}

// NewSpeaker builds a speaker. Options.Model names the model.
func NewSpeaker(o Options, voice string) *Speaker { return &Speaker{New(o), voice} }

// Formats are the kinds of file it can make.
func (*Speaker) Formats() []string { return []string{"mp3", "wav", "flac", "opus"} }

// Speak returns a file of audio.
func (s *Speaker) Speak(ctx context.Context, text, format string) ([]byte, error) {
	return s.c.request(ctx, http.MethodPost, s.c.o.BaseURL+"/audio/speech", map[string]any{"model": s.c.o.Model, "voice": s.voice, "input": text, "response_format": format})
}

// request returns the whole answer of an address of the service.
func (c *Client) request(ctx context.Context, method, address string, body any) ([]byte, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, c.o.Total, errTotal)
	defer cancel()
	watch := newIdleWatch(ctx, c.o.Total, c.o.Total) // nothing arrives until it is ready
	defer watch.stop()
	resp, err := c.do(watch.ctx, method, address, body, "*/*")
	if err != nil {
		return nil, c.classifyTransport(watch, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, c.classifyStatus(resp)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxMedia+1))
	if err != nil {
		return nil, c.classifyTransport(watch, err)
	}
	if len(raw) > maxMedia {
		return nil, c.fail(llm.ErrMalformed, "the answer is too long", nil)
	}
	return raw, nil
}

// Download returns what a path of the service answers, for the endpoints that belong to one vendor.
func (c *Client) Download(ctx context.Context, method, path string, body any) ([]byte, error) {
	return c.request(ctx, method, c.o.BaseURL+path, body)
}

// Request is Download for an answer in JSON.
func (c *Client) Request(ctx context.Context, method, path string, body, out any) error {
	raw, err := c.Download(ctx, method, path, body)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return c.fail(llm.ErrMalformed, "the answer is not valid JSON", err)
	}
	return nil
}
