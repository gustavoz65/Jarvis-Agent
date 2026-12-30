package tui

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

// Key is something the user did on the keyboard.
type Key struct {
	Name string // empty for text
	Text string // typed, or pasted when Name is Paste
}

// Names of the keys that are not text.
const (
	Enter     = "enter"
	NewLine   = "newline" // Alt, Shift or Ctrl with Enter, where the terminal tells them apart; or Ctrl-J
	Tab       = "tab"
	Escape    = "escape"
	Backspace = "backspace"
	Delete    = "delete"
	Up        = "up"
	Down      = "down"
	Left      = "left"
	Right     = "right"
	WordLeft  = "word left"
	WordRight = "word right"
	Home      = "home"
	End       = "end"
	Paste     = "paste"
	CutLine   = "cut line"
	CutRest   = "cut rest"
	CutWord   = "cut word"
	Interrupt = "interrupt" // Ctrl-C
	Leave     = "leave"     // Ctrl-D
	Redraw    = "redraw"
)

var controls = map[byte]string{'\r': Enter, '\n': NewLine, '\t': Tab, 0x7f: Backspace, 0x08: Backspace, 0x01: Home, 0x05: End, 0x02: Left, 0x06: Right,
	0x03: Interrupt, 0x04: Leave, 0x0b: CutRest, 0x0c: Redraw, 0x15: CutLine, 0x17: CutWord, 0x10: Up, 0x0e: Down}

// sequences are what terminals send after ESC, without the modifiers.
var sequences = map[string]string{"[A": Up, "[B": Down, "[C": Right, "[D": Left, "OA": Up, "OB": Down, "OC": Right, "OD": Left,
	"[H": Home, "[F": End, "OH": Home, "OF": End, "[1~": Home, "[7~": Home, "[4~": End, "[8~": End, "[3~": Delete, "[Z": Tab,
	"b": WordLeft, "f": WordRight, "\r": NewLine, "\n": NewLine, "\x7f": CutWord, "\x08": CutWord,
	"[13;2u": NewLine, "[13;3u": NewLine, "[13;5u": NewLine, "[27;2;13~": NewLine, "[27;5;13~": NewLine}

const pasteStart, pasteEnd = "\x1b[200~", "\x1b[201~"

// Decoder turns the bytes of a terminal in raw mode into keys. What is not complete waits for more.
type Decoder struct{ held []byte }

// Pending tells that a key may still be completed. An Escape alone looks like that.
func (d *Decoder) Pending() bool { return len(d.held) > 0 }

// Flush gives up waiting: an ESC with nothing after it is the key.
func (d *Decoder) Flush() []Key {
	alone := bytes.Equal(d.held, []byte("\x1b"))
	if bytes.HasPrefix(d.held, []byte(pasteStart)) {
		return nil // a long paste takes its time
	}
	d.held = nil
	if alone {
		return []Key{{Name: Escape}}
	}
	return nil
}

// Feed returns the keys that raw completes.
func (d *Decoder) Feed(raw []byte) []Key {
	d.held = append(d.held, raw...)
	var out []Key
	for len(d.held) > 0 {
		k, n := next(d.held)
		if n == 0 {
			break
		}
		d.held = d.held[n:]
		if k.Name == "" && k.Text == "" {
			continue // a key that means nothing here
		}
		if last := len(out) - 1; k.Name == "" && last >= 0 && out[last].Name == "" {
			out[last].Text += k.Text
			continue
		}
		out = append(out, k)
	}
	return out
}

// next reads the first key and how many bytes it took: none when it is not complete.
func next(b []byte) (Key, int) {
	if b[0] != 0x1b {
		if name, ok := controls[b[0]]; ok {
			return Key{Name: name}, 1
		}
		if b[0] < 0x20 {
			return Key{}, 1
		}
		if !utf8.FullRune(b) {
			return Key{}, 0
		}
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError && n == 1 {
			return Key{}, 1
		}
		return Key{Text: string(r)}, n
	}
	if s := string(b); strings.HasPrefix(s, pasteStart) {
		text, _, ok := strings.Cut(s[len(pasteStart):], pasteEnd)
		if !ok {
			return Key{}, 0
		}
		return Key{Paste, strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)}, len(pasteStart) + len(text) + len(pasteEnd)
	}
	if len(b) == 1 {
		return Key{}, 0
	}
	end := 2
	switch b[1] {
	case '[':
		for end < len(b) && (b[end] < 0x40 || b[end] > 0x7e) {
			end++
		}
		end++
	case 'O':
		end = 3
	case 0x1b:
		return Key{Name: Escape}, 1
	}
	if end > len(b) {
		return Key{}, 0
	}
	seq := string(b[1:end])
	if name, ok := sequences[seq]; ok {
		return Key{Name: name}, end
	}
	// The arrows and Home and End carry the modifiers as "[1;5C". 3 is Alt and 5 is Ctrl.
	if strings.HasPrefix(seq, "[1;") && len(seq) == 5 {
		name := sequences["["+seq[4:]]
		if word := map[string]string{Left: WordLeft, Right: WordRight}[name]; word != "" && (seq[3] == '3' || seq[3] == '5') {
			name = word
		}
		return Key{Name: name}, end
	}
	return Key{}, end
}
