package main

import (
	"bytes"
	"strings"
	"testing"
)

// What reaches the screen is the answer, however its fragments arrived.
func TestTheAnswerIsWhole(t *testing.T) {
	const delta, whole, reset = "event: text_delta\ndata: {\"text\":\"%\"}\n\n", "event: message\ndata: {\"content\":\"%\"}\n\n", "event: stream_reset\ndata: {}\n\n"
	const other = "event: model_fallback\ndata: {\"text\":\"%\"}\n\n"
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
		"the reserve":       {fill(other, "b/c") + fill(other, "b/c") + fill(whole, "y"), "  The main model did not answer; now it is b/c\ny\n"},
	} {
		var out bytes.Buffer
		f := &follower{screen: newScreen(&out), calls: map[string]startedTool{}}
		if err := f.read(strings.NewReader(c.events)); err != nil || out.String() != c.want {
			t.Errorf("%s: %q, want %q (%v)", name, out.String(), c.want, err)
		}
	}
}

// An approval carries the call's arguments as an object; it must not stop the stream.
func TestApprovalWithObjectArgumentsKeepsTheStream(t *testing.T) {
	events := "id: 1\nevent: tool_started\ndata: {\"call_id\":\"c1\",\"tool\":\"screen.act\",\"arguments\":\"{\\\"action\\\":\\\"click\\\"}\"}\n\n" +
		"id: 2\nevent: approval_required\ndata: {\"id\":\"a1\",\"tool\":\"screen.act\",\"arguments\":{\"action\":\"click\",\"element\":41},\"reason\":\"clica\",\"status\":\"pending\"}\n\n" +
		"id: 3\nevent: run_status\ndata: {\"status\":\"waiting_approval\"}\n\n"
	var out bytes.Buffer
	f := &follower{screen: newScreen(&out), calls: map[string]startedTool{}}
	if err := f.read(strings.NewReader(events)); err != nil {
		t.Fatalf("read: %v", err)
	}
	if f.last != "3" || f.state.Status != "waiting_approval" {
		t.Errorf("last = %q, status = %q: the stream stopped before the run's status", f.last, f.state.Status)
	}
	if got := f.calls["c1"].args; got != `{"action":"click"}` {
		t.Errorf("arguments of the started tool = %q", got)
	}
}

// An event the terminal cannot read is skipped, not taken for a dropped connection.
func TestAnUnreadableEventIsSkipped(t *testing.T) {
	events := "id: 1\nevent: something_new\ndata: {\"text\":[1,2]}\n\n" +
		"id: 2\nevent: text_delta\ndata: {\"text\":\"ok\"}\n\n"
	var out bytes.Buffer
	f := &follower{screen: newScreen(&out), calls: map[string]startedTool{}}
	if err := f.read(strings.NewReader(events)); err != nil || f.last != "2" || !strings.Contains(out.String(), "ok") {
		t.Errorf("err = %v, last = %q, out = %q", err, f.last, out.String())
	}
}
