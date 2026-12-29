package agent_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/agent"
)

// A listener that is busy for a while still gets every word, in order.
func TestASlowListenerLosesNothing(t *testing.T) {
	b, run := agent.NewBroker(), uuid.New()
	l, gone := b.Subscribe(run), b.Subscribe(run)
	gone.Close()
	var want strings.Builder
	for i := range 5000 {
		word := fmt.Sprintf("%d ", i)
		want.WriteString(word)
		b.Publish(run, agent.Delta{Type: agent.TextDelta, Text: word})
	}
	b.Signal(run)
	b.Publish(run, agent.Delta{Type: agent.TextDelta, Text: "next"})
	b.Publish(uuid.New(), agent.Delta{Type: agent.TextDelta, Text: "of another run"})
	<-l.Ready
	got := l.Take()
	if len(got) != 3 || got[0].Text != want.String() || got[1].Type != "" || got[2].Text != "next" {
		t.Errorf("%d deltas; the first has %d bytes, want %d", len(got), len(got[0].Text), want.Len())
	}
	if len(l.Take()) != 0 || len(gone.Take()) != 0 {
		t.Error("something was delivered twice, or after leaving")
	}
}
