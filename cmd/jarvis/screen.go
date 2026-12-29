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
	out  *colorprofile.Writer // reduces the colours to what the terminal has; NO_COLOR removes them
	rich bool
	size func() int

	mu    sync.Mutex
	label string // what the spinner says; empty while it is off
	since time.Time
	drawn bool
	stop  chan struct{}
}

func newScreen(out io.Writer) *screen {
	s := &screen{out: &colorprofile.Writer{Forward: out, Profile: colorprofile.NoTTY}, size: func() int { return 80 }}
	f, ok := out.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return s
	}
	lipgloss.EnableLegacyWindowsANSI(f)
	s.rich, s.out = true, colorprofile.NewWriter(f, os.Environ())
	s.size = func() int {
		if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 0 {
			return w
		}
		return 80
	}
	return s
}

// width is the room for text. Longer lines are hard to read.
func (s *screen) width() int { return max(20, min(s.size()-1, 100)) }

// Write implements io.Writer. It takes the spinner away first.
func (s *screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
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
	if s.stop != nil {
		return
	}
	s.stop = make(chan struct{})
	go s.spin(s.stop)
}

// relabel changes what a spinner says, and does nothing when there is none.
func (s *screen) relabel(label string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop != nil {
		s.label = label
	}
}

func (s *screen) spin(stop chan struct{}) {
	t := time.NewTicker(90 * time.Millisecond)
	defer t.Stop()
	for i := 0; ; i++ {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		s.mu.Lock()
		if s.stop == stop {
			text := accent.Render(frames[i%len(frames)]) + " " + muted.Render(fmt.Sprintf("%s %ds", s.label, int(time.Since(s.since).Seconds())))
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
	if s.stop != nil {
		close(s.stop)
		s.stop, s.label = nil, ""
	}
	s.clear()
}

var logo = []string{
	`     ██╗ █████╗ ██████╗ ██╗   ██╗██╗███████╗`,
	`     ██║██╔══██╗██╔══██╗██║   ██║██║██╔════╝`,
	`     ██║███████║██████╔╝██║   ██║██║███████╗`,
	`██   ██║██╔══██║██╔══██╗╚██╗ ██╔╝██║╚════██║`,
	`╚█████╔╝██║  ██║██║  ██║ ╚████╔╝ ██║███████║`,
	` ╚════╝ ╚═╝  ╚═╝╚═╝  ╚═╝  ╚═══╝  ╚═╝╚══════╝`,
}

// welcome opens the conversation. Facts are pairs of name and value.
func (s *screen) welcome(version string, facts [][2]string) {
	if !s.rich {
		s.printf("Jarvis %s\n", version)
		for _, f := range facts {
			s.printf("  %s: %s\n", f[0], f[1])
		}
		return
	}
	if s.size() >= 50 {
		s.printf("\n")
		for i, c := range lipgloss.Blend1D(len(logo), mossLight, moss, mossDark) {
			s.printf("  %s\n", lipgloss.NewStyle().Foreground(c).Render(logo[i]))
		}
	} else {
		s.printf("\n  %s\n", accent.Render("J A R V I S"))
	}
	if len(facts) == 0 {
		s.printf("\n")
		return
	}
	widest := 0
	for _, f := range facts {
		widest = max(widest, lipgloss.Width(f[0]))
	}
	rows := make([]string, len(facts))
	for i, f := range facts {
		rows[i] = ansi.Truncate(muted.Render(f[0]+strings.Repeat(" ", widest-lipgloss.Width(f[0])+2))+printable(f[1]), s.width()-6, "…")
	}
	s.printf("%s\n", s.box(mossDark, strings.Join(rows, "\n")))
	s.printf("  %s\n", muted.Render(tr("/help shows the commands · Ctrl-C interrupts · version ", "/help mostra os comandos · Ctrl-C interrompe · versão ")+version))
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
		s.printf("error: %v\n", err)
		return
	}
	s.printf("  %s %s\n", failed.Render("✗"), printable(err.Error()))
}

// toolDone tells that a tool ended. args is the JSON the model sent.
func (s *screen) toolDone(tool, args, kind string, took time.Duration) {
	if !s.rich {
		if kind != "" {
			s.printf("· %s: %s\n", tool, kind)
		}
		return
	}
	mark, tail := accent.Render("✓"), ""
	if kind != "" {
		mark, tail = failed.Render("✗"), failed.Render(" "+kind)
	}
	if took >= 100*time.Millisecond {
		tail += muted.Render(fmt.Sprintf(" %.1fs", took.Seconds()))
	}
	head := "  " + mark + " " + soft.Render(tool)
	room := s.width() - lipgloss.Width(head) - lipgloss.Width(tail) - 2
	if hint := argumentHint(args); hint != "" && room > 8 {
		head += "  " + muted.Render(ansi.Truncate(hint, room, "…"))
	}
	s.printf("%s%s\n", head, tail)
}

// argumentHint is the argument that says most about a call, on one line.
func argumentHint(args string) string {
	var fields map[string]any
	if json.Unmarshal([]byte(args), &fields) != nil {
		return ""
	}
	for _, key := range []string{"command", "path", "url", "query", "pattern", "title", "name", "device", "action", "id"} {
		if v, ok := fields[key].(string); ok && v != "" {
			return strings.Join(strings.Fields(printable(v)), " ")
		}
	}
	return ""
}

// request shows an action that waits for permission, with every argument in full.
func (s *screen) request(tool, reason string, arguments json.RawMessage) {
	if !s.rich {
		var pretty bytes.Buffer
		if json.Indent(&pretty, arguments, "  ", "  ") != nil {
			pretty.Write(arguments)
		}
		s.printf("\n%s wants to run (%s):\n  %s\n", tool, reason, printable(pretty.String()))
		return
	}
	title := warn.Render(tool) + muted.Render("  "+printable(translate(reason)))
	s.printf("\n%s\n", s.box(amber, title+"\n\n"+strings.Join(describe(arguments), "\n")))
}

// translate knows the general reason. The others name something specific and stay as they came.
func translate(reason string) string {
	if reason == "this action changes something" {
		return tr(reason, "esta ação muda alguma coisa")
	}
	return reason
}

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
		if text = printable(text); strings.Contains(text, "\n") {
			out = append(append(out, key), strings.Split(text, "\n")...)
		} else {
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
