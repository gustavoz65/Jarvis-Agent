package openaicompat

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"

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

// Form is a body that carries a file.
type Form struct {
	Fields map[string]string
	Name   string // of the file
	File   []byte
}

func (f Form) encode() (io.Reader, string, error) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for _, name := range slices.Sorted(maps.Keys(f.Fields)) {
		if err := w.WriteField(name, f.Fields[name]); err != nil {
			return nil, "", err
		}
	}
	file, err := w.CreateFormFile("file", f.Name)
	if err == nil {
		_, err = file.Write(f.File)
	}
	if err == nil {
		err = w.Close()
	}
	return &b, w.FormDataContentType(), err
}

// Transcriber writes down what is said, over the /audio/transcriptions endpoint.
type Transcriber struct{ c *Client }

// NewTranscriber builds a transcriber. Options.Model names the model.
func NewTranscriber(o Options) *Transcriber { return &Transcriber{New(o)} }

// Transcribe returns what is said in an audio of one channel of 16 bits, with 16000 samples per second.
func (t *Transcriber) Transcribe(ctx context.Context, audio []byte, language string) (string, error) {
	var out struct{ Text string }
	err := t.c.Request(ctx, http.MethodPost, "/audio/transcriptions", Form{
		Fields: map[string]string{"model": t.c.o.Model, "language": language, "response_format": "json"},
		Name:   "speech.wav", File: wave(audio),
	}, &out)
	return out.Text, err
}

// wave puts before the audio the header of a WAV file.
func wave(audio []byte) []byte {
	const rate = 16_000
	size := uint32(len(audio)) //nolint:gosec // a minute of speech
	b := binary.LittleEndian.AppendUint32([]byte("RIFF"), 36+size)
	b = binary.LittleEndian.AppendUint32(append(b, "WAVEfmt "...), 16)
	for _, v := range []uint16{1, 1, rate, 0, rate * 2, 0, 2, 16} { // PCM, channels, samples and bytes per second, bytes and bits of a sample
		b = binary.LittleEndian.AppendUint16(b, v)
	}
	return append(binary.LittleEndian.AppendUint32(append(b, "data"...), size), audio...)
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
