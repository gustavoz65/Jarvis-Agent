package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"
)

// The identity of Jarvis is moss green, #7E8C54. The other tones derive from it, except the two that
// ask for attention. All of them read on dark and on light backgrounds.
var (
	moss      = lipgloss.Color("#7E8C54")
	mossLight = lipgloss.Color("#A3B36F")
	mossDark  = lipgloss.Color("#5E6B3C")
	amber     = lipgloss.Color("#C9923E")
	red       = lipgloss.Color("#C2553F")

	accent = lipgloss.NewStyle().Foreground(moss).Bold(true)
	soft   = lipgloss.NewStyle().Foreground(mossLight)
	muted  = lipgloss.NewStyle().Foreground(moss) // not faint: Windows Terminal makes that unreadable
	warn   = lipgloss.NewStyle().Foreground(amber).Bold(true)
	failed = lipgloss.NewStyle().Foreground(red).Bold(true)
)

// screen draws the conversation. Without a terminal it writes plain text, for pipes and scripts.
type screen struct {
	out     *colorprofile.Writer // reduces the colours to what the terminal has; NO_COLOR removes them
	rich    bool
	measure func() (width, height int)

	mu    sync.Mutex
	talk  *talk  // during a conversation
	label string // what the spinner says; empty while it is off
	since time.Time
	frame int
	drawn bool
	spins chan struct{}
}

func newScreen(out io.Writer) *screen {
	s := &screen{out: &colorprofile.Writer{Forward: out, Profile: colorprofile.NoTTY}, measure: func() (int, int) { return 80, 24 }}
	f, ok := out.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) || os.Getenv("TERM") == "dumb" {
		return s
	}
	lipgloss.EnableLegacyWindowsANSI(f)
	s.rich, s.out = true, colorprofile.NewWriter(f, os.Environ())
	s.measure = func() (int, int) {
		if w, h, err := term.GetSize(int(f.Fd())); err == nil && w > 0 && h > 0 {
			return w, h
		}
		return 80, 24
	}
	return s
}

func (s *screen) size() int {
	w, _ := s.measure()
	return w
}

// width is the room for text. Longer lines are hard to read.
func (s *screen) width() int { return max(20, min(s.size()-1, 100)) }

// Write implements io.Writer. It takes the spinner away first.
func (s *screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.talk != nil {
		s.talk.live.Print(string(p))
		return len(p), nil
	}
	s.clear()
	return s.out.Write(p)
}

func (s *screen) printf(format string, a ...any) { fmt.Fprintf(s, format, a...) }

func (s *screen) clear() {
	if s.drawn {
		_, _ = io.WriteString(s.out, "\r"+ansi.EraseEntireLine+ansi.ShowCursor)
		s.drawn = false
	}
}

// frameEach is the time between two drawings of what moves.
const frameEach = 90 * time.Millisecond

var frames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// busy shows that something is going on, until rest or anything written.
func (s *screen) busy(label string) {
	if !s.rich {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.label == "" {
		s.since = time.Now()
	}
	s.label = label
	if s.spins != nil {
		return
	}
	s.spins = make(chan struct{})
	go s.spin(s.spins)
}

// relabel changes what a spinner says, and does nothing when there is none.
func (s *screen) relabel(label string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.spins != nil {
		s.label = label
	}
}

// swap changes what a spinner says, if it still says from.
func (s *screen) swap(from, to string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.spins != nil && s.label == from {
		s.label = to
	}
}

func (s *screen) spin(stop chan struct{}) {
	t := time.NewTicker(frameEach)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		s.mu.Lock()
		s.frame++
		switch {
		case s.spins != stop:
		case s.talk != nil:
			s.talk.live.Draw()
		default:
			text := accent.Render(frames[s.frame%len(frames)]) + " " + muted.Render(fmt.Sprintf("%s %ds", s.label, int(time.Since(s.since).Seconds())))
			// One write over the previous frame, with the cursor hidden: it would be seen jumping back and forth.
			_, _ = io.WriteString(s.out, ansi.HideCursor+"\r"+ansi.Truncate(text, s.size()-1, "…")+ansi.EraseLineRight)
			s.drawn = true
		}
		s.mu.Unlock()
	}
}

func (s *screen) rest() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.spins != nil {
		close(s.spins)
		s.spins, s.label = nil, ""
	}
	if s.talk != nil {
		s.talk.live.Draw()
		return
	}
	s.clear()
}

// box frames text, no wider than it needs.
func (s *screen) box(border interface{ RGBA() (r, g, b, a uint32) }, text string) string {
	style := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).Padding(0, 1).MarginLeft(2)
	if room := s.width() - 2; lipgloss.Width(text)+4 > room {
		style = style.Width(room)
	}
	return style.Render(text)
}

// prompt is what stands before the text the user types.
func (s *screen) prompt() string {
	if !s.rich {
		return "\n> "
	}
	return "\n" + s.reduce(accent.Render("❯")) + " "
}

// reduce prepares styled text for the line editor, which writes to the terminal by itself.
func (s *screen) reduce(text string) string {
	var b bytes.Buffer
	_, _ = (&colorprofile.Writer{Forward: &b, Profile: s.out.Profile}).WriteString(text)
	return b.String()
}

func (s *screen) problem(err error) {
	if !s.rich {
		s.printf(tr("error: %v\n", "erro: %v\n"), err)
		return
	}
	text := ansi.Wrap(printable(err.Error()), s.width()-4, "")
	s.printf("  %s %s\n", failed.Render("✗"), strings.ReplaceAll(text, "\n", "\n    "))
}

// request shows an action that waits for permission, with every argument in full.
func (s *screen) request(tool, reason string, arguments json.RawMessage) {
	if !s.rich {
		var pretty bytes.Buffer
		if json.Indent(&pretty, arguments, "  ", "  ") != nil {
			pretty.Write(arguments)
		}
		s.printf(tr("\n%s wants to run (%s):\n  %s\n", "\n%s quer rodar (%s):\n  %s\n"), tool, printable(translate(reason)), printable(pretty.String()))
		return
	}
	title := warn.Render(toolName(tool)) + muted.Render("  "+printable(tool)+" · "+printable(translate(reason)))
	s.printf("\n%s\n", s.box(amber, title+"\n\n"+strings.Join(describe(arguments), "\n")))
}

// changed are the arguments of a change to a file.
var changed = map[string]struct {
	sign  string
	style lipgloss.Style
}{"old": {"-", lipgloss.NewStyle().Foreground(red)}, "new": {"+", soft}}

// describe lists the fields of a JSON object in their order. Text keeps its line breaks, so that a
// script or a file reads as what it is.
func describe(raw json.RawMessage) []string {
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return []string{printable(string(raw))}
	}
	var out []string
	for d.More() {
		name, err := d.Token()
		var value json.RawMessage
		if err == nil {
			err = d.Decode(&value)
		}
		if err != nil {
			return []string{printable(string(raw))}
		}
		key := accent.Render(printable(fmt.Sprint(name)) + ":")
		var text string
		if json.Unmarshal(value, &text) != nil {
			text = string(value)
		}
		text = printable(text)
		lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
		switch change, changes := changed[fmt.Sprint(name)]; {
		case changes: // one text takes the place of another
			for _, line := range lines {
				out = append(out, change.style.Render(change.sign+" "+line))
			}
		case strings.Contains(text, "\n"):
			out = append(append(out, key), lines...)
		default:
			out = append(out, key+" "+text)
		}
	}
	return out
}

// options lists numbered choices.
func (s *screen) options(all []string) {
	for i, o := range all {
		s.printf("  %s %s\n", accent.Render(fmt.Sprintf("%d.", i+1)), printable(o))
	}
}

// heading separates the parts of a longer text.
func (s *screen) heading(text string) { s.printf("\n%s\n", accent.Render(text)) }

// space parts what a command shows from the command, which has a bar of its own.
func (s *screen) space() {
	if s.rich {
		s.printf("\n")
	}
}

// table aligns rows of two columns.
func (s *screen) table(rows [][2]string) {
	widest := 0
	for _, r := range rows {
		widest = max(widest, lipgloss.Width(r[0]))
	}
	for _, r := range rows {
		s.printf("%s\n", ansi.Truncate("  "+soft.Render(r[0]+strings.Repeat(" ", widest-lipgloss.Width(r[0])+2))+printable(r[1]), max(40, s.size()-1), "…"))
	}
}

// footer sums up a turn.
func (s *screen) footer(parts ...string) {
	if s.rich {
		s.printf("\n  %s\n", muted.Render(strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), " · ")))
	}
}
