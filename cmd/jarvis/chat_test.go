package main

import (
	"bytes"
	"strings"
	"testing"
)

// What reaches the screen is the answer, however its fragments arrived.
func TestTheAnswerIsWhole(t *testing.T) {
	const delta, whole, reset = "event: text_delta\ndata: {\"text\":\"%\"}\n\n", "event: message\ndata: {\"content\":\"%\"}\n\n", "event: stream_reset\ndata: {}\n\n"
	fill := func(event, text string) string { return strings.Replace(event, "%", text, 1) }
	for name, c := range map[string]struct{ events, want string }{
		"all fragments":     {fill(delta, "one ") + fill(delta, "two") + fill(whole, "one two"), "one two\n"},
		"no fragments":      {fill(whole, "one two"), "one two\n"},
		"the end is lost":   {fill(delta, "one ") + fill(whole, "one two"), "one two\n"},
		"the start is lost": {fill(delta, "two") + fill(whole, "one two"), "two\n[the whole answer]\none two\n"},
		"trimmed":           {fill(delta, " one ") + fill(whole, "one"), " one \n"},
		"two messages":      {fill(delta, "a") + fill(whole, "a") + fill(delta, "b") + fill(whole, "b"), "a\nb\n"},
		"only calls tools":  {fill(whole, ""), ""},
		"restarted":         {reset + fill(delta, "x") + reset + fill(delta, "y") + fill(whole, "y"), "x\n[answer restarted]\ny\n"},
	} {
		var out bytes.Buffer
		f := &follower{screen: newScreen(&out), calls: map[string]startedTool{}}
		if err := f.read(strings.NewReader(c.events)); err != nil || out.String() != c.want {
			t.Errorf("%s: %q, want %q (%v)", name, out.String(), c.want, err)
		}
	}
}
