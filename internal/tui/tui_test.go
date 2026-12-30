package tui

import (
	"fmt"
	"image/color"
	"math/rand/v2"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// terminal is what a person would see: a screen, and what left it at the top.
type terminal struct {
	width, height int
	gone          []string
	rows          [][]rune
	x, y          int
}

func newTerminal(width, height int) *terminal {
	return &terminal{width: width, height: height, rows: make([][]rune, height)}
}

var sequence = regexp.MustCompile(`^\x1b\[(\??)(\d*)([A-Za-z])`)

func (t *terminal) Write(p []byte) (int, error) {
	for s := string(p); s != ""; {
		if m := sequence.FindStringSubmatch(s); m != nil {
			s = s[len(m[0]):]
			n, _ := strconv.Atoi(m[2])
			switch m[3] {
			case "A":
				t.y = max(0, t.y-max(1, n))
			case "H":
				t.x, t.y = 0, 0
			case "K":
				t.rows[t.y] = t.rows[t.y][:min(t.x, len(t.rows[t.y]))]
			case "J":
				if n == 2 {
					clear(t.rows)
					break
				}
				t.rows[t.y] = t.rows[t.y][:min(t.x, len(t.rows[t.y]))]
				clear(t.rows[t.y+1:])
			case "h", "l": // the cursor appears and disappears
			default:
				panic("unknown sequence " + strconv.Quote(m[0]))
			}
			continue
		}
		r := []rune(s)[0]
		s = s[len(string(r)):]
		switch r {
		case '\r':
			t.x = 0
		case '\n':
			t.down()
		default:
			if t.x == t.width {
				t.x = 0
				t.down()
			}
			for len(t.rows[t.y]) <= t.x {
				t.rows[t.y] = append(t.rows[t.y], ' ')
			}
			t.rows[t.y][t.x] = r
			t.x++
		}
	}
	return len(p), nil
}

func (t *terminal) down() {
	if t.y++; t.y == t.height {
		t.gone = append(t.gone, string(t.rows[0]))
		t.rows = append(t.rows[1:], nil)
		t.y--
	}
}

func (t *terminal) lines() []string {
	out := append([]string{}, t.gone...)
	for _, r := range t.rows {
		out = append(out, strings.TrimRight(string(r), " "))
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

func TestLiveKeepsTheTextAndRedrawsTheRest(t *testing.T) {
	t.Parallel()
	for seed := range uint64(12) {
		r := rand.New(rand.NewPCG(seed, 1))
		screen := newTerminal(30, 12)
		var under []string
		l := &Live{Out: screen, Size: func() (int, int) { return screen.width, screen.height }, Under: func(int, int) []string { return under }}
		text := ""
		for step := range 120 {
			switch r.IntN(4) {
			case 0:
				under = nil
				for i := range r.IntN(8) {
					under = append(under, fmt.Sprintf("under %d of step %d", i, step))
				}
				l.Draw()
			case 1:
				add := fmt.Sprintf("line-%d\n", step)
				text += add
				l.Print(add)
			default:
				add := strings.Repeat("w", r.IntN(9))
				if r.IntN(5) == 0 {
					add += "\nnext"
				}
				if i := strings.LastIndexByte(text, '\n'); len(text)-i > 80 { // a line without end is cut until it ends
					add = "\n"
				}
				text += add
				l.Print(add)
			}
			want := []string{}
			for i, line := range strings.Split(text, "\n") {
				last := i == strings.Count(text, "\n")
				for len(line) > screen.width {
					want, line = append(want, strings.TrimRight(line[:screen.width], " ")), line[screen.width:]
				}
				if !last || line != "" {
					want = append(want, line)
				}
			}
			want = append(want, under...)
			if got := screen.lines(); strings.Join(got, "\n") != strings.TrimRight(strings.Join(want, "\n"), "\n") {
				from := 0
				for from < min(len(got), len(want)) && got[from] == want[from] {
					from++
				}
				t.Fatalf("seed %d, step %d, from line %d on:\n%q\nwant\n%q", seed, step, from, got[from:], want[from:])
			}
		}
		l.Close()
		if got := strings.Join(screen.lines(), "\n"); strings.Contains(got, "under") {
			t.Fatalf("seed %d: something was left behind:\n%s", seed, got)
		}
	}
}

func TestLiveFitsASmallScreen(t *testing.T) {
	t.Parallel()
	screen := newTerminal(20, 4)
	l := &Live{Out: screen, Size: func() (int, int) { return 20, 4 }, Under: func(int, int) []string { return []string{"1", "2", "3", "4", "5", "6"} }}
	l.Print("text\n")
	l.Draw()
	l.Draw()
	if got := screen.lines(); !reflect.DeepEqual(got, []string{"text", "4", "5", "6"}) {
		t.Errorf("%q", got)
	}
}

func TestDecoder(t *testing.T) {
	t.Parallel()
	text := func(s string) Key { return Key{Text: s} }
	name := func(n string) Key { return Key{Name: n} }
	for in, want := range map[string][]Key{
		"olá\r":                               {text("olá"), name(Enter)},
		"\x1b[A\x1bOB\x1b[1;5D\x1b[1;2C":      {name(Up), name(Down), name(WordLeft), name(Right)},
		"\x1b[200~a\r\nb\tc\x1b[201~x":        {{Paste, "a\nb\tc"}, text("x")},
		"a\x1b\r\x03\x04":                     {text("a"), name(NewLine), name(Interrupt), name(Leave)},
		"\x1b[99;99~\x1b[5~é":                 {text("é")}, // unknown keys do nothing
		"\x7f\x1b[3~\x17\x15\x0b\t":           {name(Backspace), name(Delete), name(CutWord), name(CutLine), name(CutRest), name(Tab)},
		"\x1b\x1b[A":                          {name(Escape), name(Up)},
		"👍🏽 ok":                               {text("👍🏽 ok")},
		"\x1b[13;2u\x1b[27;2;13~\x1b[H\x1b[F": {name(NewLine), name(NewLine), name(Home), name(End)},
	} {
		for _, step := range []int{1, 2, 1000} { // however the terminal cuts it
			var d Decoder
			var got []Key
			for rest := in; rest != ""; {
				n := min(step, len(rest))
				for _, k := range d.Feed([]byte(rest[:n])) {
					if last := len(got) - 1; k.Name == "" && last >= 0 && got[last].Name == "" {
						got[last].Text += k.Text
						continue
					}
					got = append(got, k)
				}
				rest = rest[n:]
			}
			if !reflect.DeepEqual(got, want) || d.Pending() {
				t.Errorf("%q in steps of %d: %q, want %q", in, step, got, want)
			}
		}
	}
	var d Decoder
	if got := d.Feed([]byte("\x1b")); len(got) != 0 || !d.Pending() {
		t.Errorf("an ESC may be the start of a key: %q", got)
	}
	if got := d.Flush(); !reflect.DeepEqual(got, []Key{{Name: Escape}}) || d.Pending() {
		t.Errorf("an ESC alone: %q", got)
	}
}

func TestEditor(t *testing.T) {
	t.Parallel()
	press := func(e *Editor, keys ...string) {
		for _, k := range keys {
			if len(k) > 1 && k[0] == ':' {
				e.Press(Key{Name: k[1:]})
			} else {
				e.Press(Key{Text: k})
			}
		}
	}
	for name, c := range map[string]struct {
		keys []string
		want string // with | where the cursor is
	}{
		"typing":           {[]string{"ola", ":left", ":left", "X"}, "oX|la"},
		"words":            {[]string{"one two three", ":word left", ":word left", ":cut word"}, "|two three"},
		"cut":              {[]string{"one two", ":word left", ":cut rest"}, "one |"},
		"lines":            {[]string{"first", ":newline", "2nd", ":up", "X"}, "firX|st\n2nd"},
		"down":             {[]string{"ab", ":newline", "cdef", ":up", ":end", ":down", "X"}, "ab\ncdX|ef"},
		"home and end":     {[]string{"ab", ":newline", "cd", ":home", "X", ":end", "Y"}, "ab\nXcdY|"},
		"delete at limits": {[]string{":backspace", "a", ":delete", ":home", ":backspace"}, "|a"},
	} {
		var e Editor
		press(&e, c.keys...)
		if got := string(e.text[:e.pos]) + "|" + string(e.text[e.pos:]); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}

	var e Editor
	press(&e, "one")
	e.Take()
	press(&e, "two")
	e.Take()
	press(&e, "draft", ":up", ":up", ":up")
	if e.Text() != "one" {
		t.Errorf("the first message: %q", e.Text())
	}
	press(&e, ":down", ":down")
	if e.Text() != "draft" {
		t.Errorf("back to the draft: %q", e.Text())
	}

	e = Editor{}
	e.Press(Key{Paste, "the quick\x1b brown fox jumps\nover"})
	view := e.View(12, 10, func(s string) string { return "[" + s + "]" })
	if want := []string{"the quick ", "brown fox ", "jumps", "over[ ]"}; !reflect.DeepEqual(view, want) {
		t.Errorf("wrapped: %q, want %q", view, want)
	}
	if view := e.View(12, 2, func(s string) string { return s }); len(view) != 2 || strings.TrimSpace(view[1]) != "over" {
		t.Errorf("the lines around the cursor: %q", view)
	}
}

func TestOrb(t *testing.T) {
	t.Parallel()
	for turns := 0.0; turns < 3; turns += 0.1 {
		lines := Orb(turns, []color.Color{color.White})
		if len(lines) != OrbHeight {
			t.Fatalf("%d lines", len(lines))
		}
		for _, l := range lines {
			if w := ansi.StringWidth(l); w > OrbWidth {
				t.Fatalf("a line of %d cells", w)
			}
		}
	}
}
