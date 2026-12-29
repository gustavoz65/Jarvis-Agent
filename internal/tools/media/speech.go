package media

import (
	"context"
	"fmt"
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
	return tools.JSON(map[string]any{"path": a.Path, "bytes": len(audio)}), s.Files.WriteFile(a.Path, audio)
}
