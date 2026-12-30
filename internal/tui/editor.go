package tui

import (
	"slices"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Editor holds the text the user is typing, which may have several lines, and what was sent before.
type Editor struct {
	text  []rune
	pos   int
	past  []string
	at    int    // in past; len(past) is the text in progress
	draft string // the text in progress while an earlier one is shown
}

// Text is what was typed.
func (e *Editor) Text() string { return string(e.text) }

// Set replaces the text and puts the cursor at its end.
func (e *Editor) Set(text string) { e.text, e.pos = []rune(text), len([]rune(text)) }

// Take returns the text, empties the editor and remembers the text for the arrow up.
func (e *Editor) Take() string {
	text := strings.TrimSpace(e.Text())
	if text != "" && (len(e.past) == 0 || e.past[len(e.past)-1] != text) {
		e.past = append(e.past, text)
	}
	e.Set("")
	e.at, e.draft = len(e.past), ""
	return text
}

func (e *Editor) insert(text string) {
	add := []rune(strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if r != '\n' && !unicode.IsGraphic(r) && r != '\u200d' { // the joiner of compound emoji
			return -1
		}
		return r
	}, text))
	e.text = slices.Insert(e.text, e.pos, add...)
	e.pos += len(add)
}

func (e *Editor) cut(from, to int) {
	e.text = slices.Delete(e.text, from, to)
	e.pos = from
}

// lineStart and lineEnd are the limits of the line with the cursor.
func (e *Editor) lineStart() int {
	for i := e.pos; i > 0; i-- {
		if e.text[i-1] == '\n' {
			return i
		}
	}
	return 0
}

func (e *Editor) lineEnd() int {
	if i := slices.Index(e.text[e.pos:], '\n'); i >= 0 {
		return e.pos + i
	}
	return len(e.text)
}

func (e *Editor) wordLeft() int {
	i := e.pos
	for i > 0 && unicode.IsSpace(e.text[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(e.text[i-1]) {
		i--
	}
	return i
}

func (e *Editor) wordRight() int {
	i := e.pos
	for i < len(e.text) && unicode.IsSpace(e.text[i]) {
		i++
	}
	for i < len(e.text) && !unicode.IsSpace(e.text[i]) {
		i++
	}
	return i
}

// Press applies a key, and tells whether it was one that edits.
func (e *Editor) Press(k Key) bool {
	switch k.Name {
	case "", Paste:
		e.insert(k.Text)
	case NewLine:
		e.insert("\n")
	case Backspace:
		if e.pos > 0 {
			e.cut(e.pos-1, e.pos)
		}
	case Delete:
		if e.pos < len(e.text) {
			e.cut(e.pos, e.pos+1)
		}
	case Left:
		e.pos = max(0, e.pos-1)
	case Right:
		e.pos = min(len(e.text), e.pos+1)
	case WordLeft:
		e.pos = e.wordLeft()
	case WordRight:
		e.pos = e.wordRight()
	case Home:
		e.pos = e.lineStart()
	case End:
		e.pos = e.lineEnd()
	case CutLine:
		e.cut(e.lineStart(), e.pos)
	case CutRest:
		e.cut(e.pos, e.lineEnd())
	case CutWord:
		e.cut(e.wordLeft(), e.pos)
	case Up:
		e.vertical(-1)
	case Down:
		e.vertical(1)
	default:
		return false
	}
	return true
}

// vertical moves between the lines of the text, and beyond them between the texts sent before.
func (e *Editor) vertical(step int) {
	column := e.pos - e.lineStart()
	switch {
	case step < 0 && e.lineStart() > 0:
		e.pos = e.lineStart() - 1
		e.pos = min(e.lineStart()+column, e.lineEnd())
	case step > 0 && e.lineEnd() < len(e.text):
		e.pos = e.lineEnd() + 1
		e.pos = min(e.lineStart()+column, e.lineEnd())
	case e.at+step >= 0 && e.at+step <= len(e.past):
		if e.at == len(e.past) {
			e.draft = e.Text()
		}
		if e.at += step; e.at == len(e.past) {
			e.Set(e.draft)
		} else {
			e.Set(e.past[e.at])
		}
	}
}

// cell is what the terminal shows as one character: an accent or an emoji may be several runes.
type cell struct {
	text  string
	width int
	from  int // in runes
	to    int
}

// View wraps the text to width between words and draws the cursor in it. It returns at most limit lines,
// the ones around the cursor.
func (e *Editor) View(width, limit int, cursor func(string) string) []string {
	var lines [][]cell
	var line []cell
	used := 0
	add := func(c cell) {
		if used+c.width > width && len(line) > 0 {
			cut := len(line)
			for i := len(line) - 1; i > 0 && c.text != " "; i-- {
				if line[i].text == " " {
					cut = i + 1
					break
				}
			}
			lines, line = append(lines, line[:cut:cut]), slices.Clone(line[cut:])
			used = 0
			for _, c := range line {
				used += c.width
			}
		}
		line, used = append(line, c), used+c.width
	}
	for i := 0; i < len(e.text); {
		if e.text[i] == '\n' {
			line = append(line, cell{"\n", 0, i, i + 1})
			lines, line, used = append(lines, line), nil, 0
			i++
			continue
		}
		cluster, w := ansi.FirstGraphemeCluster(string(e.text[i:min(len(e.text), i+16)]), ansi.GraphemeWidth)
		n := max(1, len([]rune(cluster)))
		add(cell{cluster, w, i, i + n})
		i += n
	}
	if e.pos == len(e.text) {
		add(cell{" ", 1, e.pos, e.pos + 1})
	}
	lines = append(lines, line)
	out, with := make([]string, len(lines)), 0
	for i, line := range lines {
		for _, c := range line {
			here := e.pos >= c.from && e.pos < c.to
			if here {
				with = i
			}
			switch {
			case here && c.text == "\n":
				out[i] += cursor(" ")
			case here:
				out[i] += cursor(c.text)
			case c.text != "\n":
				out[i] += c.text
			}
		}
	}
	from := max(0, min(with-limit/2, len(out)-limit))
	return out[from:min(len(out), from+limit)]
}
