// Package resilient adds retries, provider fallback and cooldowns to any llm.Provider.
package resilient

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/llm"
)

// Route is a provider with the model to ask it for.
type Route struct {
	Provider llm.Provider
	Model    string
}

// Options tune the retry policy.
type Options struct {
	MaxAttempts int           // per route
	Base        time.Duration // first backoff; doubles on each attempt
	Max         time.Duration // backoff ceiling
	Log         *slog.Logger
}

// Provider tries each route in order. The first is preferred again as soon as it cools down.
type Provider struct {
	routes []*route
	o      Options
	sleep  func(context.Context, time.Duration) error
	now    func() time.Time
}

type route struct {
	Route
	mu       sync.Mutex
	coldTill time.Time
	failures int // since it last answered
}

// New builds a resilient provider. At least one route is required.
func New(o Options, routes ...Route) *Provider {
	if o.MaxAttempts == 0 {
		o.MaxAttempts = 3
	}
	if o.Base == 0 {
		o.Base = 2 * time.Second
	}
	if o.Max == 0 {
		o.Max = time.Minute
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	p := &Provider{o: o, sleep: sleep, now: time.Now}
	for _, r := range routes {
		p.routes = append(p.routes, &route{Route: r})
	}
	return p
}

// Name implements llm.Provider.
func (p *Provider) Name() string { return p.routes[0].Provider.Name() }

// Complete implements llm.Provider. It returns the last failure when every route fails.
func (p *Provider) Complete(ctx context.Context, req llm.Request, onEvent llm.StreamFunc) (*llm.Response, error) {
	pinned := req.Model
	streamed := false
	emit := func(e llm.StreamEvent) {
		streamed = true
		onEvent.Emit(e.Kind, e.Text)
	}
	var last error
	order := p.order()
	for i, r := range order {
		req.Model = r.Model
		if pinned != "" && r == p.routes[0] {
			req.Model = pinned // the caller's choice only makes sense on the preferred provider
		}
		if r != p.routes[0] {
			onEvent.Emit(llm.EventFallback, r.Model)
		}
		another := i+1 < len(order) && !order[i+1].cold(p.now())
		resp, err := p.tryRoute(ctx, r, req, another, emit, func() {
			if streamed {
				onEvent.Emit(llm.EventReset, "")
				streamed = false
			}
		})
		if err == nil {
			r.warm()
			return resp, nil
		}
		last = err
		var e *llm.Error
		if !errors.As(err, &e) || !e.Fallback() {
			return nil, err
		}
		r.cool(p.now(), cooldown(e))
		p.o.Log.WarnContext(ctx, "inference route failed", "provider", r.Provider.Name(), "model", req.Model, "kind", string(e.Kind), "err", err)
	}
	return nil, last
}

// tryRoute asks one model. With another one to ask it insists less: only a failure that comes soon is worth
// a second attempt.
func (p *Provider) tryRoute(ctx context.Context, r *route, req llm.Request, another bool, emit llm.StreamFunc, reset func()) (*llm.Response, error) {
	attempts := p.o.MaxAttempts
	if another {
		attempts = min(attempts, 2)
	}
	for attempt := 1; ; attempt++ {
		reset()
		resp, err := r.Provider.Complete(ctx, req, emit)
		if err == nil {
			return resp, nil
		}
		var e *llm.Error
		if !errors.As(err, &e) || !e.Retryable() || attempt >= attempts || another && e.Kind == llm.ErrTimeout {
			reset()
			return nil, err
		}
		wait := p.backoff(attempt)
		if e.RetryAfter > 0 {
			wait = e.RetryAfter
			if wait > p.o.Max {
				reset()
				return nil, err // too long to hold a run; let another route answer
			}
		}
		p.o.Log.InfoContext(ctx, "retrying inference", "provider", r.Provider.Name(), "attempt", attempt, "wait", wait.String(), "kind", string(e.Kind))
		if err := p.sleep(ctx, wait); err != nil {
			reset()
			return nil, err
		}
	}
}

// backoff grows exponentially with up to 50% of jitter, so many runs do not retry together.
func (p *Provider) backoff(attempt int) time.Duration {
	d := p.o.Max
	if shift := attempt - 1; shift < 16 {
		d = min(p.o.Base<<shift, p.o.Max)
	}
	return d + rand.N(d/2+1) //nolint:gosec // jitter needs no cryptographic randomness
}

// order puts routes that are cooling down last. They still serve when nothing else can.
func (p *Provider) order() []*route {
	now := p.now()
	var warm, cold []*route
	for _, r := range p.routes {
		if r.cold(now) {
			cold = append(cold, r)
		} else {
			warm = append(warm, r)
		}
	}
	return append(warm, cold...)
}

func (r *route) cold(now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return now.Before(r.coldTill)
}

// cool leaves the route alone for a while, which doubles each time it fails again.
func (r *route) cool(now time.Time, d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.coldTill = now.Add(max(d, min(d<<min(r.failures, 10), longest)))
	r.failures++
}

func (r *route) warm() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failures = 0
}

// longest is the cooldown of what will not get better by itself.
const longest = 10 * time.Minute

func cooldown(e *llm.Error) time.Duration {
	switch e.Kind {
	case llm.ErrAuth, llm.ErrBilling, llm.ErrModelNotFound:
		return longest
	case llm.ErrContentPolicy:
		return 0
	default:
		return max(e.RetryAfter, 30*time.Second)
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-t.C:
		return nil
	}
}
