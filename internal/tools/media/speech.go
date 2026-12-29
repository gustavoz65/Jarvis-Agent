package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

// System is the voice of the operating system: nothing leaves the machine. Name chooses among the
// installed ones; empty uses the default.
type System struct{ Name string }

// Formats implements Voice.
func (System) Formats() []string { return []string{"wav"} }

// windowsVoice takes the text from the standard input and the rest from the environment, so nothing
// of the conversation is part of a script.
const windowsVoice = `$ErrorActionPreference = 'Stop'
[Console]::InputEncoding = New-Object System.Text.UTF8Encoding $false
$text = [Console]::In.ReadToEnd()
Add-Type -AssemblyName System.Speech
$voice = New-Object System.Speech.Synthesis.SpeechSynthesizer
if ($env:JARVIS_VOICE) { $voice.SelectVoice($env:JARVIS_VOICE) }
$voice.SetOutputToWaveFile($env:JARVIS_AUDIO)
$voice.Speak($text)
$voice.Dispose()`

func (s System) command(ctx context.Context, file string) *exec.Cmd {
	var args []string
	switch runtime.GOOS {
	case "windows":
		args = []string{"powershell", "-NoProfile", "-NonInteractive", "-Command", windowsVoice}
	case "darwin":
		args = []string{"say", "-o", file, "--data-format=LEI16@22050", "-f", "-"}
		if s.Name != "" {
			args = append(args, "-v", s.Name)
		}
	default:
		args = []string{"espeak-ng", "-w", file, "--stdin"}
		if s.Name != "" {
			args = append(args, "-v", s.Name)
		}
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...) //nolint:gosec // the words above and the name of a voice from the settings
	cmd.Env = append(os.Environ(), "JARVIS_VOICE="+s.Name, "JARVIS_AUDIO="+file)
	return cmd
}

// Speak implements Voice.
func (s System) Speak(ctx context.Context, text, _ string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "jarvis-voice-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "speech.wav")
	cmd := s.command(ctx, file)
	cmd.Stdin = strings.NewReader(text)
	if out, err := cmd.CombinedOutput(); errors.Is(err, exec.ErrNotFound) {
		return nil, fmt.Errorf("%s is not installed", filepath.Base(cmd.Path))
	} else if err != nil {
		return nil, fmt.Errorf("%w: %.500s", err, strings.TrimSpace(string(out)))
	}
	return os.ReadFile(file)
}
