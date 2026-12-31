package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/gustavoz65/jarvis-agent/internal/llm"
	"github.com/gustavoz65/jarvis-agent/internal/tui"
	"github.com/gustavoz65/jarvis-agent/internal/weather"
)

func newTalk(t *testing.T, boxed bool) *talk {
	t.Helper()
	s := &screen{out: &colorprofile.Writer{Forward: io.Discard, Profile: colorprofile.TrueColor}, rich: true, measure: func() (int, int) { return 60, 30 }}
	s.talk = &talk{screen: s, boxed: boxed, unfolded: true, done: make(chan struct{}), sent: make(chan struct{}, 1)}
	s.talk.live = &tui.Live{Out: s.out, Size: s.measure, Under: s.talk.under}
	return s.talk
}

func (t *talk) typed(raw string) {
	var d tui.Decoder
	t.press(append(d.Feed([]byte(raw)), d.Flush()...))
}

func (t *talk) shown() (out string) {
	t.locked(func() { out = ansi.Strip(strings.Join(t.under(60, 30), "\n")) })
	return out
}

func TestMessagesWaitTheirTurn(t *testing.T) {
	t.Parallel()
	c := newTalk(t, true)
	c.typed("one\rtwo\rthr")
	if got := c.shown(); !strings.Contains(got, "❯ one\n") || !strings.Contains(got, "❯ thr") {
		t.Errorf("queue:\n%s", got)
	}
	if got, err := c.next(t.Context()); got != "one" || err != nil {
		t.Errorf("first: %q %v", got, err)
	}
	c.typed("\x15\x1b[A changed\r") // takes the second one back
	if got, err := c.next(t.Context()); got != "two changed" || err != nil {
		t.Errorf("second: %q %v", got, err)
	}
	c.typed(`first line\` + "\rsecond line\r")
	if got, _ := c.next(t.Context()); got != "first line\nsecond line" {
		t.Errorf("two lines: %q", got)
	}
}

func TestLeaving(t *testing.T) {
	t.Parallel()
	c := newTalk(t, true)
	c.typed("draft\x03")
	c.typed("\x03")
	if !strings.Contains(c.shown(), "again to leave") || c.left {
		t.Errorf("the first Ctrl-C only warns:\n%s", c.shown())
	}
	c.typed("x\x15\x03") // something typed in between starts over
	if c.left {
		t.Error("left too soon")
	}
	c.typed("\x03")
	if _, err := c.next(t.Context()); !errors.Is(err, io.EOF) {
		t.Errorf("left: %v", err)
	}
	c = newTalk(t, true)
	c.typed("\x04")
	if _, err := c.next(t.Context()); !errors.Is(err, io.EOF) {
		t.Errorf("Ctrl-D: %v", err)
	}
}

func TestStoppingAnAnswer(t *testing.T) {
	t.Parallel()
	for name, key := range map[string]string{"esc": "\x1b", "Ctrl-C": "\x03"} {
		c := newTalk(t, true)
		err := c.during(t.Context(), func(ctx context.Context) error {
			c.typed(key)
			if name == "Ctrl-C" { // the same while something is being asked
				return c.put(ctx, &question{options: []string{"a"}}).err
			}
			<-ctx.Done()
			return ctx.Err()
		})
		if !errors.Is(err, context.Canceled) || c.left {
			t.Errorf("%s: %v, left %v", name, err, c.left)
		}
	}
}

func TestCommandMenu(t *testing.T) {
	t.Parallel()
	c := newTalk(t, true)
	c.typed("/")
	if got := c.shown(); strings.Count(got, "\n") < len(chatCommands()) || !strings.Contains(got, "❯ /new ") {
		t.Errorf("all of them:\n%s", got)
	}
	c.typed("\x1b[B\x1b[B\r")
	if got, _ := c.next(t.Context()); got != chatCommands()[2][0] {
		t.Errorf("chosen: %q", got)
	}
	c.typed("/to\r")
	if got, _ := c.next(t.Context()); got != "/tools" {
		t.Errorf("completed: %q", got)
	}
	c.typed("/board 3\r")
	if got, _ := c.next(t.Context()); got != "/board 3" {
		t.Errorf("with a word: %q", got)
	}
}

func TestQuestions(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		q     question
		keys  string
		picks string
		text  string
	}{
		"the second":     {question{options: []string{"a", "b"}}, "\x1b[B\r", "b", ""},
		"around":         {question{options: []string{"a", "b"}}, "\x1b[A\r", "b", ""},
		"several":        {question{options: []string{"a", "b", "c"}, multiple: true}, "\x1b[B\x1b[B \x1b[A\x1b[A \r", "ac", ""},
		"own words":      {question{options: []string{"a", "b"}}, "neither one\r", "", "neither one"},
		"nothing":        {question{options: []string{"a", "b"}}, "\x1b", "", ""},
		"without choice": {question{}, "Cuiabá\r", "", "Cuiabá"},
	} {
		talk := newTalk(t, false)
		got := make(chan reply)
		go func() { got <- talk.put(t.Context(), &c.q) }()
		for asked := false; !asked; time.Sleep(time.Millisecond) {
			talk.locked(func() {
				if asked = talk.question != nil; asked {
					c.q.since = time.Now().Add(-settle)
				}
			})
		}
		talk.typed(c.keys)
		r := <-got
		picks := ""
		for _, n := range r.picks {
			picks += c.q.options[n]
		}
		if picks != c.picks || r.text != c.text || r.err != nil {
			t.Errorf("%s: %q %q %v", name, picks, r.text, r.err)
		}
	}
}

// Who was typing when the question appeared did not read it.
func TestAQuestionIgnoresAnEnterThatWasOnItsWay(t *testing.T) {
	t.Parallel()
	q := &question{options: []string{"yes", "no"}, since: time.Now(), answer: make(chan reply, 1)}
	q.key(tui.Key{Name: tui.Enter})
	if len(q.answer) != 0 {
		t.Error("answered")
	}
}

func TestHail(t *testing.T) {
	t.Parallel()
	for at, want := range map[string]string{
		"2026-12-30T07:00:00Z": "Good morning, sir.", "2026-12-30T12:00:00Z": "Good afternoon, sir.", "2026-12-30T18:00:00Z": "Good evening, sir.",
		"2026-12-25T18:00:00Z": "Merry Christmas, sir.", "2027-01-01T03:00:00Z": "Happy new year, sir.",
	} {
		now, _ := time.Parse(time.RFC3339, at)
		for seed := range 12 {
			if got, question := hail(now, "sir", seed); got != want || question == "" {
				t.Errorf("%s: %q %q, want %q", at, got, question, want)
			}
		}
	}
	night, _ := time.Parse(time.RFC3339, "2026-12-30T03:00:00Z")
	for seed := range 12 {
		if got, _ := hail(night, "", seed); strings.Contains(got, "%") || strings.Contains(got, " ,") || strings.Contains(got, "morning") {
			t.Errorf("at night: %q", got)
		}
	}
}

func TestTheOrbTurnsUntilTheFirstMessage(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		width, height int
		end           func(*chatter)
		wait          time.Duration
		turning       bool
	}{
		"nobody writes":         {100, 40, nil, 5 * time.Second, true},
		"left alone":            {100, 40, nil, orbTurns + time.Second, false},
		"a message":             {100, 40, func(c *chatter) { c.talk.typed("hi\r"); _, _ = c.listen(t.Context()) }, time.Second, false},
		"no room for the orb":   {50, 40, nil, time.Second, false},
		"a menu that needs it":  {100, 25, func(c *chatter) { c.talk.typed("/") }, time.Second, false},
		"a menu that fits here": {100, 60, func(c *chatter) { c.talk.typed("/") }, time.Second, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				k := newTalk(t, true)
				var screen bytes.Buffer
				k.live.Out, k.measure = &screen, func() (int, int) { return tc.width, tc.height }
				k.live.Size = k.measure
				c := &chatter{console: &console{screen: k.screen}, api: &remote{}}
				c.welcome(t.Context(), "v1", hello{called: "Ana"})
				if tc.end != nil {
					tc.end(c)
				}
				now := func() (frame int, greeting bool) {
					synctest.Wait()
					k.locked(func() { frame, greeting = k.frame, k.splash != nil })
					return frame, greeting
				}
				time.Sleep(tc.wait)
				before, _ := now()
				time.Sleep(time.Second)
				after, greeting := now()
				if moved := after > before; moved != tc.turning || greeting != tc.turning {
					t.Errorf("it turns: %v, in the greeting: %v, want %v", moved, greeting, tc.turning)
				}
				k.locked(func() {
					if !strings.Contains(ansi.Strip(screen.String()), "v1") {
						t.Error("the greeting was not shown")
					}
				})
				close(k.done)
			})
		})
	}
}

func TestASilentModelIsTold(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		k := newTalk(t, true)
		f := &follower{screen: k.screen, calls: map[string]startedTool{}}
		defer f.rest()
		says := func(want string) {
			t.Helper()
			synctest.Wait()
			if got := k.shown(); !strings.Contains(got, want+"…") {
				t.Errorf("want %q:\n%s", want, got)
			}
		}
		event := func(data string) {
			t.Helper()
			if err := f.read(strings.NewReader(data + "\n\n")); err != nil {
				t.Fatal(err)
			}
		}
		f.think()
		time.Sleep(patience - time.Second)
		says("Thinking")
		time.Sleep(2 * time.Second)
		says("The model has not answered yet")
		event("event: reasoning_delta\ndata: {}") // it lives
		says("Thinking")
		time.Sleep(patience - time.Second)
		event("event: reasoning_delta\ndata: {}")
		time.Sleep(patience - time.Second)
		says("Thinking")
		event("event: tool_started\ndata: {\"call\":\"1\",\"tool\":\"fs.read\"}")
		time.Sleep(2 * patience) // a slow tool is not a silent model
		if got := k.shown(); strings.Contains(got, "not answered") {
			t.Errorf("during a tool:\n%s", got)
		}
	})
}

func TestProblemsOfTheModel(t *testing.T) {
	t.Parallel()
	for kind, want := range map[llm.ErrorKind]string{llm.ErrTimeout: "did not answer", llm.ErrAuth: "refused the key", llm.ErrModelNotFound: "no access to it", llm.ErrMalformed: "failed"} {
		if got := modelProblem(kind, "nvidia: HTTP 599").Error(); !strings.Contains(got, want) || !strings.Contains(got, "(nvidia: HTTP 599)") {
			t.Errorf("%s: %q", kind, got)
		}
	}
}

func TestSky(t *testing.T) {
	t.Parallel()
	r := weather.Report{Place: "Cuiabá, Mato Grosso, Brasil", Now: weather.Moment{Temperature: 27.4, Code: 0, Daylight: true}, Days: []weather.Day{{Max: 36, RainChance: 20}}}
	if got := sky(r); got != "In Cuiabá it is 27 °C, clear sky. Today it gets to 36 °C." {
		t.Errorf("%q", got)
	}
	r.Days[0].RainChance = 80
	if got := sky(r); got != "In Cuiabá it is 27 °C, clear sky. The chance of rain today is 80%." {
		t.Errorf("%q", got)
	}
}

func TestOutcome(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		tool string
		d    runEvent
		want string
	}{
		"a file":            {"fs.read", runEvent{Result: "a\nb", Lines: 40}, "40 lines"},
		"a silent command":  {"terminal.run", runEvent{Result: "exit code: 0\n", Lines: 1}, "done, with no output"},
		"a command":         {"terminal.run", runEvent{Result: "exit code: 0\none\ntwo\n", Lines: 3}, "one|two"},
		"a failed command":  {"terminal.run", runEvent{Result: "exit code: 2\nno such file", Lines: 2}, "exit code: 2|no such file"},
		"many lines":        {"fs.list", runEvent{Result: "1\n2\n3\n4\n5\n6", Lines: 9}, "1|2|3|4|… 5 more lines"},
		"a refusal":         {"fs.read", runEvent{ErrorKind: "failed", Result: `{"error":"the file does not exist","kind":"failed"}`}, "the file does not exist"},
		"an object":         {"device.list", runEvent{Result: `{"devices":[1,2],"home":"on"}`}, "devices: 2 · home: on"},
		"yes and no":        {"schedule.list", runEvent{Result: `{"enabled":true,"done":false,"id":"0b"}`}, "done: no · enabled: yes"},
		"the weather":       {"weather.now", runEvent{Result: `{"place":"Cuiabá","now":{"temperature_c":26.2,"code":0},"days":[{"min_c":24.6,"max_c":36.1,"rain_chance_percent":75}]}`}, "26 °C, clear sky · today 25 to 36 °C, 75% chance of rain"},
		"a cut object":      {"device.list", runEvent{Result: `{"devices":[1,2],"ho`}, ""},
		"control sequences": {"fs.list", runEvent{Result: "a\x1b[2Jb", Lines: 1}, "a\uFFFD[2Jb"},
	} {
		if got := ansi.Strip(strings.Join(outcome(c.tool, c.d), "|")); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestARefusedActionIsToldOnce(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	s := &screen{out: &colorprofile.Writer{Forward: &out, Profile: colorprofile.NoTTY}, rich: true, measure: func() (int, int) { return 80, 24 }}
	s.toolDone("fs.write", startedTool{}, runEvent{ErrorKind: "denied", Result: `{"error":"the user denied this action. Do not look for another way","kind":"denied"}`})
	if out.Len() != 0 {
		t.Errorf("%q", out.String())
	}
}
