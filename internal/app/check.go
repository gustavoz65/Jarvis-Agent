package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/config"
	"github.com/gustavoz65/jarvis-agent/internal/llm"
)

// CheckModel asks the configured model for a word, which proves the address, the key and the model.
func CheckModel(ctx context.Context, cfg config.LLM) error {
	cfg.MaxAttempts, cfg.Fallbacks = 1, nil
	p, err := newProvider(cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	_, err = p.Complete(ctx, llm.Request{System: "Answer with one word.", Messages: []llm.Message{{Role: llm.RoleUser, Content: "Say ready."}}, MaxTokens: 512}, func(llm.StreamEvent) {})
	return err
}
