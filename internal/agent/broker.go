package agent

import (
	"slices"
	"sync"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/llm"
)

// Delta types. A Delta without a type only says that new durable events were stored.
const (
	TextDelta      = "text_delta"
	ReasoningDelta = "reasoning_delta"
	StreamReset    = "stream_reset"
	ModelFallback  = "model_fallback" // another model, named by the text, answers now
)

var deltaTypes = map[llm.EventKind]string{llm.EventText: TextDelta, llm.EventReasoning: ReasoningDelta, llm.EventReset: StreamReset, llm.EventFallback: ModelFallback}

// Delta is a fragment of an answer in progress. It is never stored: whoever starts to listen in the
// middle of a message reads the complete one from the durable events.
type Delta struct {
	Type string `json:"-"`
	Text string `json:"text,omitempty"`
}

// Broker carries deltas from the runs of this process to their listeners.
type Broker struct {
	mu   sync.Mutex
	subs map[uuid.UUID][]*Listener
}

// NewBroker returns an empty broker.
func NewBroker() *Broker { return &Broker{subs: map[uuid.UUID][]*Listener{}} }

// Listener keeps what a run published until somebody takes it. A slow one never slows the agent and
// never loses text; what it holds is at most what the run wrote.
type Listener struct {
	Ready <-chan struct{} // there is something to take

	broker  *Broker
	run     uuid.UUID
	ready   chan struct{}
	waiting []Delta
}

// Subscribe listens to a run until Close.
func (b *Broker) Subscribe(run uuid.UUID) *Listener {
	ready := make(chan struct{}, 1)
	l := &Listener{Ready: ready, broker: b, run: run, ready: ready}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subs[run] = append(b.subs[run], l)
	return l
}

// Take returns what was published since the last time, with neighbouring fragments of a type together.
func (l *Listener) Take() []Delta {
	l.broker.mu.Lock()
	all := l.waiting
	l.waiting = nil
	l.broker.mu.Unlock()
	var out []Delta
	for i := 0; i < len(all); {
		j, text := i, []byte(nil)
		for ; j < len(all) && all[j].Type == all[i].Type && (j == i || all[j].Type != ModelFallback); j++ {
			text = append(text, all[j].Text...)
		}
		out = append(out, Delta{Type: all[i].Type, Text: string(text)})
		i = j
	}
	return out
}

// Close stops listening.
func (l *Listener) Close() {
	b := l.broker
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.subs[l.run] = slices.DeleteFunc(b.subs[l.run], func(x *Listener) bool { return x == l }); len(b.subs[l.run]) == 0 {
		delete(b.subs, l.run)
	}
}

// Publish hands a delta to the listeners without waiting for them.
func (b *Broker) Publish(run uuid.UUID, d Delta) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, l := range b.subs[run] {
		l.waiting = append(l.waiting, d)
		select {
		case l.ready <- struct{}{}:
		default:
		}
	}
}

// Signal says that the run has new durable events.
func (b *Broker) Signal(run uuid.UUID) { b.Publish(run, Delta{}) }
