package main

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/config"
	"github.com/gustavoz65/jarvis-agent/internal/security"
	"github.com/gustavoz65/jarvis-agent/internal/tools/media"
)

// speakSetting says that the answers are also spoken.
const speakSetting = "JARVIS_SPEAK"

// aloud speaks the answers while the conversation goes on. The audio is heard and thrown away, unless
// JARVIS_SPEECH_KEEP_MB says to keep it.
type aloud struct {
	voice media.Voice
	kept  bool // the audio is stored
	play  func(ctx context.Context, audio []byte) error

	texts  chan string // nil while nothing is being said
	cancel context.CancelFunc
	busy   sync.WaitGroup
	mu     sync.Mutex
	failed error
}

func newAloud(env environment) (*aloud, error) {
	name, _ := env.lookup("JARVIS_SPEECH_VOICE")
	a := &aloud{voice: media.System{Name: name}, play: media.Play}
	if provider, _ := env.lookup("JARVIS_SPEECH_PROVIDER"); provider == "" || provider == "system" {
		return a, nil
	}
	cfg, err := configWithoutDatabase(env)
	if err != nil {
		return nil, err
	}
	if a.voice, err = app.NewVoice(cfg); err != nil {
		return nil, err
	}
	if m := cfg.Tools.Media; m.KeepSpeech > 0 {
		a.kept = true
		a.voice = media.Kept{Voice: a.voice, Of: strings.Join([]string{m.Speech.Provider, m.Speech.URL, m.Speech.Model, m.Voice}, "\n"), Dir: said(cfg), Limit: m.KeepSpeech}
	}
	return a, nil
}

// configWithoutDatabase is the configuration for the voice alone. The database may be on the server, far from here.
func configWithoutDatabase(env environment) (config.Config, error) {
	return localConfig(environment{lookup: func(name string) (string, bool) {
		v, ok := env.lookup(name)
		if name == "DATABASE_URL" && v == "" {
			return "elsewhere", true
		}
		return v, ok
	}})
}

// said is the folder with the audio of what was already said.
func said(c config.Config) string { return filepath.Join(c.Tools.StateDir, "said") }

// say queues a message. While one part is heard the next is prepared, so there is no pause between.
func (a *aloud) say(ctx context.Context, message string) {
	if a == nil {
		return
	}
	if a.texts == nil {
		ctx, a.cancel = context.WithCancel(context.WithoutCancel(ctx)) // it goes on when the turn ends
		texts, sounds := make(chan string, 1000), make(chan []byte, 1)
		a.texts = texts
		a.busy.Go(func() {
			defer close(sounds)
			for text := range texts {
				limited, done := context.WithTimeout(ctx, time.Minute)
				sound, err := a.voice.Speak(limited, text, "wav")
				done()
				if err != nil {
					a.fail(ctx, err)
					return
				}
				select {
				case sounds <- sound:
				case <-ctx.Done():
					return
				}
			}
		})
		a.busy.Go(func() {
			for sound := range sounds {
				if err := a.play(ctx, sound); err != nil {
					a.fail(ctx, err)
					a.cancel()
					return
				}
			}
		})
	}
	for _, part := range parts(spoken(message)) {
		if security.HasSecret(part) {
			continue // for neither the room nor the service of the voice
		}
		select {
		case a.texts <- part:
		default: // nobody listens to a thousand sentences
		}
	}
}

func (a *aloud) fail(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.failed = err
}

// problem returns what went wrong since the last time.
func (a *aloud) problem() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	err := a.failed
	a.failed = nil
	return voiceProblem(err)
}

// silence stops the sound without waiting, from any goroutine.
func (a *aloud) silence() {
	if a != nil && a.cancel != nil {
		a.cancel()
	}
}

// hush stops what is being said.
func (a *aloud) hush() {
	if a != nil && a.texts != nil {
		a.cancel()
		a.finish()
	}
}

// finish waits until everything was said.
func (a *aloud) finish() {
	if a != nil && a.texts != nil {
		close(a.texts)
		a.busy.Wait()
		a.cancel()
		a.texts = nil
	}
}

var (
	codeBlock = regexp.MustCompile("(?s)```.*?(```|$)")
	tableRow  = regexp.MustCompile(`(?m)^\s*\|.*$`)
	link      = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	address   = regexp.MustCompile(`https?://([^/\s]+)\S*`)
	marks     = regexp.MustCompile("(?m)^\\s*(#+|[-*+•]|>)\\s+|[*`~]+|\\b_|_\\b|^\\s*[-=_*]{3,}\\s*$")
)

// spoken returns what a person would read aloud of an answer: no code, tables, addresses or marks.
func spoken(answer string) string {
	s := untex(codeBlock.ReplaceAllString(answer, "\n"))
	s = tableRow.ReplaceAllString(s, "")
	s = link.ReplaceAllString(s, "$1")
	s = address.ReplaceAllString(s, "$1")
	s = marks.ReplaceAllString(s, "")
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.So, r) || unicode.Is(unicode.Mn, r) && r >= 0xfe00 || r == 0x200d { // emoji
			return -1
		}
		return r
	}, s)
}

const (
	partFrom = 60  // shorter ones sound cut
	partTo   = 400 // longer ones take long to start
)

// parts cuts a text at the end of sentences.
func parts(text string) []string {
	var out []string
	var b strings.Builder
	flush := func() {
		if s := strings.TrimSpace(b.String()); strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) {
			out = append(out, s)
		}
		b.Reset()
	}
	for line := range strings.Lines(text) {
		for _, word := range strings.Fields(line) {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(word)
			if b.Len() >= partFrom && strings.ContainsAny(word[len(word)-1:], ".!?:;") || b.Len() >= partTo {
				flush()
			}
		}
		if s := b.String(); s != "" && !strings.ContainsAny(s[len(s)-1:], ".!?:;,") {
			b.WriteByte('.') // the end of a title or an item is a pause
		}
		if b.Len() >= partFrom {
			flush()
		}
	}
	flush()
	return out
}
