package app

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/config"
	"github.com/gustavoz65/jarvis-agent/internal/llm"
	"github.com/gustavoz65/jarvis-agent/internal/llm/nvidia"
	"github.com/gustavoz65/jarvis-agent/internal/llm/ollama"
	"github.com/gustavoz65/jarvis-agent/internal/llm/openaicompat"
	"github.com/gustavoz65/jarvis-agent/internal/llm/privacy"
	"github.com/gustavoz65/jarvis-agent/internal/llm/resilient"
)

// vendor returns the client options of a provider.
func vendor(c config.LLM, name, model string) (openaicompat.Options, error) {
	o := openaicompat.Options{Model: model, Idle: c.IdleTimeout, Total: c.RequestTimeout}
	switch name {
	case "nvidia":
		o.BaseURL, o.APIKey, o.Dialect = c.NVIDIABaseURL, c.NVIDIAKey.Reveal(), nvidia.Dialect()
	case "ollama":
		o.BaseURL, o.Dialect = c.OllamaBaseURL, ollama.Dialect()
	case "openai":
		o.BaseURL, o.APIKey, o.Dialect = c.OpenAICompatBase, c.OpenAICompatKey.Reveal(), openaicompat.Dialect{Name: "openai"}
	default:
		return o, fmt.Errorf("unknown provider %q", name)
	}
	return o, nil
}

// remote reports whether a provider receives data outside the user's machine.
func remote(name string) bool { return name != "ollama" }

// newProvider chains the routes: the primary first, then the fallbacks. Each remote route removes
// credentials, and personal data when configured, before anything leaves.
func newProvider(c config.LLM, log *slog.Logger) (llm.Provider, error) {
	return chain(c, append([]config.Route{c.Primary}, c.Fallbacks...), log)
}

// firstWait is how long a model may give no sign when there is another one to ask.
const firstWait = 45 * time.Second

func chain(c config.LLM, list []config.Route, log *slog.Logger) (llm.Provider, error) {
	var routes []resilient.Route
	for i, r := range list {
		o, err := vendor(c, r.Provider, r.Model)
		if err != nil {
			return nil, err
		}
		if i < len(list)-1 && remote(r.Provider) { // a local model is slow, not stuck
			o.First = min(o.Idle, firstWait)
		}
		routes = append(routes, resilient.Route{Provider: privacy.Wrap(openaicompat.New(o), c.RedactPII && remote(r.Provider)), Model: r.Model})
	}
	return resilient.New(resilient.Options{MaxAttempts: c.MaxAttempts, Log: log}, routes...), nil
}

// newEmbedder returns nil when semantic search is not configured.
func newEmbedder(c config.Config) (llm.Embedder, error) {
	if c.Embed.Model == "" {
		return nil, nil
	}
	o, err := vendor(c.LLM, c.Embed.Provider, c.Embed.Model)
	if err != nil {
		return nil, err
	}
	return privacy.WrapEmbedder(openaicompat.NewEmbedder(o), c.LLM.RedactPII && remote(c.Embed.Provider)), nil
}
