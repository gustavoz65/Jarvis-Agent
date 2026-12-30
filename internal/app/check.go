package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/config"
	"github.com/gustavoz65/jarvis-agent/internal/llm"
	"github.com/gustavoz65/jarvis-agent/internal/security"
	"github.com/gustavoz65/jarvis-agent/internal/tools/browser"
)

// checkLimit is generous because hosted models may have a queue, or be started by the first message.
const checkLimit = 2 * time.Minute

// CheckModel sends a model a word. The first sign of an answer is enough: it proves the
// address, the key and the model, and a model that thinks first may take long to finish.
func CheckModel(ctx context.Context, cfg config.LLM, which config.Route) error {
	cfg.MaxAttempts, cfg.Primary, cfg.Fallbacks = 1, which, nil
	p, err := newProvider(cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, checkLimit)
	defer cancel()
	answered := false
	_, err = p.Complete(ctx, llm.Request{System: "Answer with one word.", Messages: []llm.Message{{Role: llm.RoleUser, Content: "Say ready."}}, MaxTokens: 512},
		func(llm.StreamEvent) { answered = true; cancel() })
	if answered {
		return nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &llm.Error{Provider: p.Name(), Kind: llm.ErrTimeout, Message: "no answer in " + checkLimit.String(), Err: err}
	}
	return err
}

// CheckBrowser starts the configured browser and closes it.
func CheckBrowser(ctx context.Context, c config.Config) error {
	b := browser.New(c.Tools.ChromePath, security.PublicDialer(10*time.Second).DialContext, nil, slog.New(slog.DiscardHandler))
	defer b.Close()
	return b.Check(ctx)
}
