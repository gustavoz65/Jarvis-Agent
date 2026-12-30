// Package tui has the parts of the conversation in the terminal that do not know what a conversation is.
package tui

import (
	"io"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Live writes text to a terminal and keeps some lines under it, such as the box where the user types.
// The text goes up and stays in the history of the terminal, as with any program; only the lines under it
// are drawn again. It is not safe for concurrent use.
type Live struct {
	Out   io.Writer
	Size  func() (width, height int)
	Under func(width, height int) []string // each fits in width

	tail  string // the last line of the text, while it did not end
	drawn []int  // the width of each line that is on the screen and will be replaced
	width int    // of the terminal at that moment
	cut   bool   // some lines did not fit
}

// Print adds text. Its colours do not go through a line break.
func (l *Live) Print(text string) {
	lines := strings.Split(l.tail+strings.ReplaceAll(text, "\t", "    "), "\n")
	l.tail = lines[len(lines)-1]
	l.render(lines[:len(lines)-1])
}

// Draw shows the lines under the text as they are now.
func (l *Live) Draw() { l.render(nil) }

// Resized tells that the terminal changed since the last drawing.
func (l *Live) Resized() bool {
	w, _ := l.Size()
	return w != l.width
}

// Cut tells that the terminal is too low for the last drawing, which lost its first lines.
func (l *Live) Cut() bool { return l.cut }

// Clear empties the screen, and keeps the history of the terminal.
func (l *Live) Clear() {
	l.drawn = nil
	_, _ = io.WriteString(l.Out, ansi.EraseEntireScreen+ansi.CursorHomePosition)
}

// Close leaves only the text, with the cursor under it.
func (l *Live) Close() {
	var rest []string
	if l.tail != "" {
		rest, l.tail = []string{l.tail}, ""
	}
	l.Under = func(int, int) []string { return nil }
	l.render(rest)
	_, _ = io.WriteString(l.Out, ansi.ShowCursor)
}

// render goes back to the first line it may replace and writes everything from there at once. The cursor of
// the terminal stays hidden, or it would be seen jumping: Under draws one.
func (l *Live) render(done []string) {
	width, height := l.Size()
	l.width = width
	var b strings.Builder
	b.WriteString(ansi.HideCursor + "\r")
	up := -1
	for _, w := range l.drawn {
		up += rows(w, width)
	}
	if up > 0 {
		b.WriteString(ansi.CursorUp(up))
	}
	put := func(line string) {
		if ansi.StringWidth(line) >= width { // erasing after it could take its last character
			b.WriteString(ansi.EraseScreenBelow + line)
		} else {
			b.WriteString(line + ansi.EraseLineRight)
		}
	}
	for _, line := range done {
		put(line)
		b.WriteString("\r\n")
	}
	l.drawn = l.drawn[:0]
	var under []string
	if l.tail != "" { // a line without end, such as a file on one line, would not fit on the screen
		under = append(under, ansi.Truncate(l.tail, width*max(1, height/4), "…"))
	}
	under = append(under, l.Under(width, height)...)
	l.cut = len(under) >= height
	under = under[max(0, len(under)-height+1):] // what left the screen cannot be replaced
	for i, line := range under {
		if i > 0 {
			b.WriteString("\r\n")
		}
		put(line)
		l.drawn = append(l.drawn, ansi.StringWidth(line))
	}
	b.WriteString(ansi.EraseScreenBelow)
	_, _ = io.WriteString(l.Out, b.String())
}

// rows is how many lines of the terminal a line takes.
func rows(line, width int) int { return max(1, (line+width-1)/max(1, width)) }
