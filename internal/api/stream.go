package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/agent"
	"github.com/gustavoz65/jarvis-agent/internal/conversation"
)

// StreamItem is one event for the client. Seq is zero for fragments, which are not stored.
type StreamItem struct {
	Seq  int64
	Type string
	Data json.RawMessage
}

// RunStream follows a run: stored events come from the database, fragments of the answer come from
// this process when the run is executing here.
type RunStream struct {
	Run    uuid.UUID
	after  int64
	store  ConversationStore
	deltas *agent.Listener
}

const (
	streamPoll      = time.Second
	streamKeepAlive = 15 * time.Second
	eventPage       = 200
)

// newStream subscribes before the run starts, so that no fragment is lost.
func (s *Service) newStream(run uuid.UUID, after int64) *RunStream {
	return &RunStream{Run: run, after: after, store: s.Conversations, deltas: s.Broker.Subscribe(run)}
}

// Close stops listening. Each calls it.
func (r *RunStream) Close() { r.deltas.Close() }

// Each sends events until the run ends or pauses, ctx ends, or send fails. An item without a type is
// a keep-alive.
func (r *RunStream) Each(ctx context.Context, send func(StreamItem) error) error {
	defer r.Close()
	poll := time.NewTicker(streamPoll)
	defer poll.Stop()
	quiet := time.Now()
	for look := true; ; { // look in the database only when there may be something, not for each word
		if look {
			ended, sent, err := r.drain(ctx, send)
			if err != nil || ended {
				return err
			}
			if sent {
				quiet = time.Now()
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-r.deltas.Ready:
			var err error
			if look, err = r.sendDeltas(send); err != nil {
				return err
			}
			quiet = time.Now()
		case <-poll.C:
			look = true
			if time.Since(quiet) > streamKeepAlive {
				if err := send(StreamItem{}); err != nil {
					return err
				}
				quiet = time.Now()
			}
		}
	}
}

// drain sends the stored events not seen yet. The stream ends when the last of them says that the run
// is not running; an older one may only be a pause that is over.
func (r *RunStream) drain(ctx context.Context, send func(StreamItem) error) (ended, sent bool, err error) {
	for {
		events, err := r.store.Events(ctx, r.Run, r.after, eventPage)
		if err != nil {
			if ctx.Err() != nil {
				return true, sent, nil //nolint:nilerr // the client left
			}
			return false, sent, err
		}
		// A fragment is published before the event that completes it is stored, so what is waiting now
		// belongs before these events.
		more, err := r.sendDeltas(send)
		if err != nil {
			return false, sent, err
		}
		for _, e := range events {
			if err := send(StreamItem{Seq: e.Seq, Type: e.Type, Data: e.Data}); err != nil {
				return false, sent, err
			}
			r.after, sent = e.Seq, true
		}
		if ended = len(events) > 0 && len(events) < eventPage && stops(events[len(events)-1]); ended || (!more && len(events) < eventPage) {
			return ended, sent, nil
		}
	}
}

// sendDeltas sends the fragments that wait, and reports whether events were stored among them.
func (r *RunStream) sendDeltas(send func(StreamItem) error) (stored bool, err error) {
	for _, d := range r.deltas.Take() {
		if d.Type == "" {
			stored = true
			continue
		}
		data, err := json.Marshal(d)
		if err != nil {
			return stored, err
		}
		if err := send(StreamItem{Type: d.Type, Data: data}); err != nil {
			return stored, err
		}
	}
	return stored, nil
}

func stops(e conversation.Event) bool {
	var d struct{ Status conversation.RunStatus }
	return e.Type == "run_status" && json.Unmarshal(e.Data, &d) == nil && d.Status != conversation.RunRunning
}
