package screen

import (
	"fmt"
	"slices"
	"strings"
)

// Codes of the keys, as Windows numbers them.
const (
	keyBack    = 0x08
	keyTab     = 0x09
	keyEnter   = 0x0d
	keyShift   = 0x10
	keyControl = 0x11
	keyAlt     = 0x12
	keyEscape  = 0x1b
	keyDelete  = 0x2e
	keyWin     = 0x5b
)

var keyNames = map[string]uint16{
	"backspace": keyBack, "tab": keyTab, "enter": keyEnter, "return": keyEnter, "shift": keyShift, "ctrl": keyControl, "control": keyControl, "alt": keyAlt,
	"esc": keyEscape, "escape": keyEscape, "space": 0x20, "page_up": 0x21, "pageup": 0x21, "page_down": 0x22, "pagedown": 0x22, "end": 0x23, "home": 0x24,
	"left": 0x25, "up": 0x26, "right": 0x27, "down": 0x28, "print_screen": 0x2c, "insert": 0x2d, "delete": keyDelete, "del": keyDelete, "win": keyWin, "windows": keyWin,
	"menu": 0x5d, "plus": 0xbb, "=": 0xbb, ",": 0xbc, "-": 0xbd, "minus": 0xbd, ".": 0xbe,
}

// globalKeys act on the machine, whatever window is in front.
var globalKeys = map[string]uint16{"volume_mute": 0xad, "volume_down": 0xae, "volume_up": 0xaf, "next_track": 0xb0, "previous_track": 0xb1, "stop": 0xb2, "play_pause": 0xb3}

// parseKeys reads a combination such as ctrl+shift+s. The last key is the one that the others modify.
func parseKeys(s string) (keys []uint16, global bool, err error) {
	s = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
	if k, ok := globalKeys[s]; ok {
		return []uint16{k}, true, nil
	}
	for part := range strings.SplitSeq(s, "+") {
		k, ok := keyNames[part]
		var n int
		switch {
		case ok:
		case len(part) == 1 && (part[0] >= 'a' && part[0] <= 'z' || part[0] >= '0' && part[0] <= '9'):
			k = uint16(strings.ToUpper(part)[0])
		default:
			if _, err := fmt.Sscanf(part, "f%d", &n); err != nil || n < 1 || n > 24 || part != fmt.Sprintf("f%d", n) {
				return nil, false, fmt.Errorf("there is no key %q. Write names such as enter, esc, tab, down, f5, ctrl+s or alt+f4", part)
			}
			k = uint16(0x70 + n - 1)
		}
		if slices.Contains(keys, k) || len(keys) > 0 && !slices.Contains([]uint16{keyShift, keyControl, keyAlt, keyWin}, keys[len(keys)-1]) {
			return nil, false, fmt.Errorf("%q is not one combination. Press one after the other", s)
		}
		keys = append(keys, k)
	}
	return keys, false, nil
}

// leaves reports whether a combination leaves the program in front for the system or another program.
func leaves(keys []uint16) bool {
	has := func(k uint16) bool { return slices.Contains(keys, k) }
	return has(keyWin) || has(keyAlt) && (has(keyTab) || has(keyEscape)) || has(keyControl) && (has(keyEscape) || has(keyAlt))
}
