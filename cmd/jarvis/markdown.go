package main

import (
	"regexp"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// markdown draws an answer while it arrives. It never goes back to what it already drew, so it holds
// only the word in progress and the start of a line that may be a mark. What it does not know, such as
// a table, stays as it came.
type markdown struct {
	write  func(string)
	width  int
	indent string // of the lines that follow the first of a block
	bullet string // in the margin of the first line

	start              string // of the line, while it may still be a mark
	inLine             bool
	fence              bool
	literal            bool // no wrapping: a table
	base               lipgloss.Style
	bold, code, italic bool
	stars              int

	word  strings.Builder // styled
	piece strings.Builder // the end of word, whose runes share a look
	look  look
	size  int // of word and piece
	space int // before word
	col   int
}

const margin = "  "

func newMarkdown(width int, write func(string)) *markdown {
	return &markdown{write: write, width: width, indent: margin, base: lipgloss.NewStyle()}
}

// look is how a rune is drawn.
type look struct{ code, bold, italic bool }

func (m *markdown) style(l look) lipgloss.Style {
	if l.code {
		return soft
	}
	s := m.base
	if l.bold {
		s = s.Bold(true)
	}
	if l.italic {
		s = s.Italic(true)
	}
	return s
}

// mark matches what may still become the mark that opens a line; opened matches a complete one.
var (
	mark   = regexp.MustCompile("^ *(#{0,6}|[-*+]|\\d{1,3}[.)]?|`{1,3}[^`\\s]*|>)$")
	opened = regexp.MustCompile(`^( *)(#{1,6}|[-*+]|\d{1,3}[.)]|>) $`)
)

func (m *markdown) add(text string) {
	for _, r := range text {
		m.rune(r)
	}
}

func (m *markdown) rune(r rune) {
	if r == '\n' {
		m.newline()
		return
	}
	if m.inLine {
		m.inline(r)
		return
	}
	if m.start += string(r); m.fence {
		if t := strings.TrimSpace(m.start); t == "" || strings.HasPrefix("```", t) || strings.HasPrefix(t, "```") {
			return
		}
	} else {
		if mark.MatchString(m.start) {
			return
		}
		if found := opened.FindStringSubmatch(m.start); found != nil {
			m.open(found[1], found[2])
			return
		}
	}
	// An ordinary line after all.
	held := m.start
	m.start, m.inLine = "", true
	m.literal = strings.HasPrefix(held, "|")
	m.begin("")
	if !m.fence {
		held = strings.TrimLeft(held, " ")
	}
	for _, r := range held {
		m.inline(r)
	}
}

// open starts a line that has a mark.
func (m *markdown) open(space, sign string) {
	m.start, m.inLine = "", true
	switch {
	case sign[0] == '#':
		m.base = accent
		m.begin("")
	case sign == ">":
		m.base = lipgloss.NewStyle().Faint(true)
		m.begin(muted.Render("│ "))
	default:
		if sign == "-" || sign == "*" || sign == "+" {
			sign = "•"
		}
		m.begin(space + accent.Render(sign) + " ")
	}
}

// begin writes the margin and the mark of a line. Wrapped lines align after the mark.
func (m *markdown) begin(sign string) {
	if m.fence {
		sign = muted.Render("│ ")
	}
	first := margin
	if m.bullet != "" {
		first, m.bullet = m.bullet, ""
	}
	m.write(first + sign)
	m.col = len(margin) + ansi.StringWidth(sign)
	m.indent = strings.Repeat(" ", m.col)
}

func (m *markdown) inline(r rune) {
	if m.fence {
		m.put(look{code: true}, r)
		return
	}
	if r == '`' {
		m.code = !m.code
		return
	}
	if m.code {
		m.put(look{code: true}, r)
		return
	}
	if r == '*' {
		m.stars++
		return
	}
	m.emphasis(r)
	if r == ' ' {
		m.flush()
		m.space++
		return
	}
	m.put(look{bold: m.bold, italic: m.italic}, r)
}

// emphasis settles the asterisks before next: a pair is bold, and a single one is italic when it
// touches a word, or else itself.
func (m *markdown) emphasis(next rune) {
	n := m.stars
	m.stars = 0
	if n >= 2 {
		m.bold = !m.bold
		n -= 2
	}
	if n == 0 {
		return
	}
	if m.italic || (next != ' ' && next != 0) {
		m.italic = !m.italic
		return
	}
	m.put(look{bold: m.bold}, '*')
}

// put adds a rune to the word in progress. A word longer than the line is cut by the terminal and not
// here, so that links stay whole.
func (m *markdown) put(l look, r rune) {
	if m.code && r == ' ' && m.size > 0 && m.col+m.space+m.size >= m.width {
		m.flush()
		m.space = 1
		return
	}
	if l != m.look {
		m.settle()
		m.look = l
	}
	m.piece.WriteRune(r)
	m.size += ansi.StringWidth(string(r))
}

// settle styles the piece in progress.
func (m *markdown) settle() {
	if m.piece.Len() > 0 {
		m.word.WriteString(m.style(m.look).Render(m.piece.String()))
		m.piece.Reset()
	}
}

func (m *markdown) flush() {
	if m.size == 0 {
		return
	}
	m.settle()
	if !m.fence && !m.literal && m.col+m.space+m.size > m.width && m.col > len(m.indent) {
		m.write("\n" + m.indent)
		m.col, m.space = len(m.indent), 0
	}
	m.write(strings.Repeat(" ", m.space) + m.word.String())
	m.col += m.space + m.size
	m.word.Reset()
	m.size, m.space = 0, 0
}

func (m *markdown) newline() {
	held := strings.TrimSpace(m.start)
	switch {
	case !m.inLine && strings.HasPrefix(held, "```"):
		m.fence = !m.fence
		m.start = ""
		return // the fence itself is not shown
	case !m.inLine && m.start != "":
		m.start, m.inLine = "", true
		m.begin("")
		for _, r := range held {
			m.inline(r)
		}
	case !m.inLine && m.fence:
		m.begin("")
	}
	m.emphasis(0)
	m.flush()
	m.write("\n")
	m.inLine, m.literal, m.space, m.col = false, false, 0, 0
	m.bold, m.italic, m.code, m.base = false, false, false, lipgloss.NewStyle()
}

// end closes the answer.
func (m *markdown) end() {
	if m.inLine || m.start != "" {
		m.newline()
	}
	m.fence = false
}

// separate matches a line that does not go on with the paragraph before it.
var separate = regexp.MustCompile("^(?:$|#{1,6} |[-*+] |\\d{1,3}[.)] |>|\\||```)")

// alone matches a line that nothing goes on with.
var alone = regexp.MustCompile("^(?:#{1,6} |>|\\||```)")

// reflow joins the lines of each paragraph, which a file breaks to fit an editor.
func reflow(text string) string {
	var b strings.Builder
	fence, goesOn := false, false
	for i, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case goesOn && !separate.MatchString(trimmed):
			b.WriteString(" " + trimmed)
			continue
		case i > 0:
			b.WriteByte('\n')
		}
		b.WriteString(line)
		if strings.HasPrefix(trimmed, "```") {
			fence = !fence
		}
		goesOn = !fence && trimmed != "" && !alone.MatchString(trimmed)
	}
	return b.String()
}
