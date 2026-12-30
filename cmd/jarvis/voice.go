package main

import (
	"context"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gustavoz65/jarvis-agent/internal/api"
	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/config"
	"github.com/gustavoz65/jarvis-agent/internal/security"
	"github.com/gustavoz65/jarvis-agent/internal/tools/media"
)

// speakSetting says that the answers are also spoken.
const speakSetting = "JARVIS_SPEAK"

// speakAllSetting says that long answers are spoken whole, and not as a summary.
const speakAllSetting = "JARVIS_SPEAK_ALL"

const (
	longAnswer = 300              // characters; it takes some twenty seconds to say
	briefText  = 350              // of a summary, or of the beginning when there is none
	briefLimit = 25 * time.Second // to get one
)

// aloud speaks the answers while the conversation goes on. The audio is heard and thrown away, unless
// JARVIS_SPEECH_KEEP_MB says to keep it.
type aloud struct {
	voice media.Voice
	kept  bool // the audio is stored
	play  func(ctx context.Context, audio []byte) error
	// brief shortens a long answer. Without it all of it is said.
	brief func(ctx context.Context, question, answer string) (string, error)

	texts  chan utterance // nil while nothing is being said
	cancel context.CancelFunc
	busy   sync.WaitGroup
	mu     sync.Mutex
	failed error
}

// utterance is an answer to say, and the question it is for.
type utterance struct{ question, answer string }

// newVoice is the voice of this conversation.
func (c *chatter) newVoice() (*aloud, error) {
	a, err := newAloud(c.env)
	if all, _ := c.env.lookup(speakAllSetting); err == nil && all != "true" {
		a.brief = func(ctx context.Context, question, answer string) (string, error) {
			var out api.Spoken
			err := c.api.callWithin(ctx, briefLimit, http.MethodPost, "/v1/spoken", api.SpokenRequest{Question: question, Answer: answer}, &out)
			return out.Text, err
		}
	}
	return a, err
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
func (a *aloud) say(ctx context.Context, question, message string) {
	if a == nil {
		return
	}
	if a.texts == nil {
		ctx, a.cancel = context.WithCancel(context.WithoutCancel(ctx)) // it goes on when the turn ends
		texts, sounds := make(chan utterance, 100), make(chan []byte, 1)
		a.texts = texts
		a.busy.Go(func() {
			defer close(sounds)
			for u := range texts {
				for _, text := range a.script(ctx, u) {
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
	select {
	case a.texts <- utterance{question, message}:
	default: // nobody listens to a hundred answers
	}
}

// script is what is said of an answer. A long one is only read, and its summary is said. So is one with a
// table, which cannot be said.
func (a *aloud) script(ctx context.Context, u utterance) []string {
	text := spoken(u.answer)
	all := parts(text)
	if a.brief != nil && (utf8.RuneCountInString(text) > longAnswer || tableRow.MatchString(codeBlock.ReplaceAllString(u.answer, ""))) {
		if short, err := a.brief(ctx, u.question, u.answer); err == nil && len(parts(spoken(short))) > 0 {
			all = parts(spoken(short))
		}
		all = beginning(all, briefText)
	}
	return slices.DeleteFunc(all, security.HasSecret) // for neither the room nor the service of the voice
}

// beginning is the first sentences of a text, up to limit characters but at least one.
func beginning(parts []string, limit int) []string {
	size := 0
	for i, p := range parts {
		if size += utf8.RuneCountInString(p); size > limit && i > 0 {
			return parts[:i]
		}
	}
	return parts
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

// speaking tells whether something may still be heard.
func (a *aloud) speaking() bool { return a != nil && a.texts != nil }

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
