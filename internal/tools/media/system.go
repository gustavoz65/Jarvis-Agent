package media

import (
	"context"
	_ "embed" // the script of Windows
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode/utf16"
)

// System is the voice of the operating system: nothing leaves the machine. Name chooses among the
// installed ones; empty uses the default.
type System struct{ Name string }

// Formats implements Voice.
func (System) Formats() []string { return []string{"wav"} }

//go:embed voice.ps1
var voiceScript string

const playScript = `(New-Object System.Media.SoundPlayer $env:JARVIS_AUDIO).PlaySync()`

// powershell runs a script of this package. The encoded form has no quoting to get wrong.
func powershell(script string) []string {
	var raw []byte
	for _, u := range utf16.Encode([]rune(script)) {
		raw = binary.LittleEndian.AppendUint16(raw, u)
	}
	return []string{"powershell", "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(raw)}
}

// run executes a program with the values in its environment and returns what it printed.
func run(ctx context.Context, input string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, args[0], args[1:]...) //nolint:gosec // the words of this file and the name of a voice from the settings
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrNotFound) {
		return "", fmt.Errorf("%s is not installed", args[0])
	}
	var failed *exec.ExitError
	if errors.As(err, &failed) {
		err = fmt.Errorf("%s: %w: %.500s", args[0], err, strings.TrimSpace(string(failed.Stderr)))
	}
	return string(out), err
}

// Speak implements Voice.
func (s System) Speak(ctx context.Context, text, _ string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "jarvis-voice-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "speech.wav")
	var args []string
	switch runtime.GOOS {
	case "windows":
		args = powershell(voiceScript)
	case "darwin":
		args = []string{"say", "-o", file, "--data-format=LEI16@22050", "-f", "-"}
	default:
		args = []string{"espeak-ng", "-w", file, "--stdin"}
	}
	if s.Name != "" && runtime.GOOS != "windows" {
		args = append(args, "-v", s.Name)
	}
	if _, err := run(ctx, text, []string{"JARVIS_VOICE=" + s.Name, "JARVIS_AUDIO=" + file}, args...); err != nil {
		return nil, err
	}
	return os.ReadFile(file)
}

// Installed is a voice of the system.
type Installed struct {
	Name     string
	Language string // as in pt-BR
	About    string // male or female, where the system says
}

var macVoice = regexp.MustCompile(`(?m)^(\S.*?)\s+([a-z]{2,3}_[A-Z0-9]{2,3})\s+#`)

// Voices lists the voices of the system.
func Voices(ctx context.Context) ([]Installed, error) {
	var list []Installed
	switch runtime.GOOS {
	case "windows":
		out, err := run(ctx, "", []string{"JARVIS_AUDIO="}, powershell(voiceScript)...)
		for line := range strings.Lines(out) {
			if f := strings.Split(strings.TrimSpace(line), "|"); len(f) == 3 {
				list = append(list, Installed{f[0], f[1], strings.ToLower(f[2])})
			}
		}
		return list, err
	case "darwin":
		out, err := run(ctx, "", nil, "say", "-v", "?")
		for _, m := range macVoice.FindAllStringSubmatch(out, -1) {
			list = append(list, Installed{m[1], strings.ReplaceAll(m[2], "_", "-"), ""})
		}
		return list, err
	}
	out, err := run(ctx, "", nil, "espeak-ng", "--voices")
	for line := range strings.Lines(out) { // Pty Language Age/Gender VoiceName File
		if f := strings.Fields(line); len(f) > 4 && f[0] != "Pty" {
			about := map[bool]string{true: "male", false: "female"}[strings.HasSuffix(f[2], "M")]
			list = append(list, Installed{f[1], f[1], about})
		}
	}
	return list, err
}

// Play makes a WAV file heard, and returns when it ends.
func Play(ctx context.Context, audio []byte) error {
	dir, err := os.MkdirTemp("", "jarvis-play-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "speech.wav")
	if err := os.WriteFile(file, complete(audio), 0o600); err != nil {
		return err
	}
	switch runtime.GOOS {
	case "windows":
		_, err = run(ctx, "", []string{"JARVIS_AUDIO=" + file}, powershell(playScript)...)
		return err
	case "darwin":
		_, err = run(ctx, "", nil, "afplay", file)
		return err
	}
	for _, player := range []string{"paplay", "pw-play", "aplay"} {
		if _, err := exec.LookPath(player); err == nil {
			_, err = run(ctx, "", nil, player, file)
			return err
		}
	}
	return errors.New("no program that plays audio is installed: paplay, pw-play or aplay")
}
