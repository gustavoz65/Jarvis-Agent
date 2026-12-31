package main

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/config"
	"github.com/gustavoz65/jarvis-agent/internal/llm"
)

const reserveSetting = "JARVIS_LLM_FALLBACKS"

// noName is the answer that leaves a name out.
func noName() string { return tr("none", "nenhum") }

func isNoName(answer string) bool {
	return slices.Contains([]string{"", "none", "nenhum", "nenhuma", "n", "no", "nao", "não"}, strings.ToLower(answer))
}

func (w *wizard) reserveNow() (string, bool) {
	provider, model, ok := strings.Cut(w.value(reserveSetting), ":")
	return vendorName(provider) + " · " + model, ok
}

func (w *wizard) testReserve(ctx context.Context) (string, error) {
	return w.with(func(ctx context.Context, c config.Config) error {
		return app.CheckModel(ctx, c.LLM, c.LLM.Fallbacks[0])
	})(ctx)
}

// keepingReserve changes the model. The one in reserve goes when it became the main one, or when the
// service is another: who moves to this machine wants nothing to leave it.
func (w *wizard) keepingReserve(change func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		before := w.set["JARVIS_LLM_PROVIDER"]
		if err := change(ctx); err != nil {
			return err
		}
		now := w.set["JARVIS_LLM_PROVIDER"]
		if stored := w.set[reserveSetting]; stored != "" && (now != before || stored == now+":"+w.set["JARVIS_LLM_MODEL"]) {
			delete(w.set, reserveSetting)
			w.say(tr("%s is not in reserve any more.", "O %s não está mais de reserva."), stored[strings.Index(stored, ":")+1:])
		}
		return nil
	}
}

// reserveOfService is part of the first setup, where a model of this machine needs no reserve.
func (w *wizard) reserveOfService(ctx context.Context) error {
	if w.set["JARVIS_LLM_PROVIDER"] == "ollama" {
		return nil
	}
	return w.reserve(ctx)
}

// reserve asks which model answers when the main one is stuck, full or gone.
func (w *wizard) reserve(ctx context.Context) error {
	w.heading(tr("Reserve model", "Modelo reserva"))
	w.say("%s", tr("It answers when the main one is stuck, full or gone. The conversation tells you when that happens.",
		"Ele responde quando o principal trava, lota ou sai do ar. A conversa avisa quando isso acontece."))
	provider, main := w.set["JARVIS_LLM_PROVIDER"], w.set["JARVIS_LLM_MODEL"]
	if provider == "ollama" { // another one there would fail with it
		provider, main = "nvidia", ""
		w.say("%s", tr("Your model runs on this machine. In reserve it takes one of NVIDIA: what you write goes there when yours fails.",
			"O seu modelo roda nesta máquina. A reserva é um da NVIDIA: o que você escreve vai para lá quando o seu falha."))
		yes, err := w.yes(ctx, tr("Use one?", "Usar um?"), w.set[reserveSetting] != "")
		if err != nil {
			return err
		}
		if !yes {
			delete(w.set, reserveSetting)
			return nil
		}
		if err := w.credential(ctx, "NVIDIA_API_KEY", tr("Key:", "Chave:")); err != nil {
			return err
		}
	}
	stored := ""
	if p, m, _ := strings.Cut(w.set[reserveSetting], ":"); p == provider {
		stored = m
	}
	var suggestions []string
	if provider == "nvidia" {
		suggestions = slices.DeleteFunc([]string{"z-ai/glm-5.3-flash", "qwen/qwen4-35b-a3b", "nvidia/nemotron-3-ultra-550b-a55b", "moonshotai/kimi-k3.1-pro"}, func(n string) bool { return n == main })
	}
	works, failed := "", []string{main}
	if stored == "" && len(suggestions) > 0 {
		name, _, err := w.fastest(ctx, tr("looking for the one that answers first", "procurando o que responde primeiro"), reserveSetting, provider, suggestions,
			func(ctx context.Context, c config.Config) (string, error) {
				return "", app.CheckModel(ctx, c.LLM, c.LLM.Fallbacks[0])
			})
		if err == nil {
			w.say(tr("%s answered first.", "O %s respondeu primeiro."), name)
		} else if err = w.passed(ctx, err); err != nil {
			return err
		}
		stored, works, suggestions = name, name, nil // the others were tried
	}
	for {
		name, err := w.text(ctx, tr("Reserve model, `none` for none:", "Modelo reserva, `nenhum` para nenhum:"), or(suggested(stored, suggestions, failed), noName()))
		if err != nil {
			return err
		}
		if delete(w.set, reserveSetting); isNoName(name) {
			return nil
		}
		if name == main {
			w.failed(errors.New(tr("it is the main one; the reserve is another", "ele é o principal; a reserva precisa ser outro")))
			continue
		}
		w.set[reserveSetting] = provider + ":" + name
		if name == works {
			return nil
		}
		question := tr("Try another model?", "Tentar outro modelo?")
		if err = w.testModel(ctx, true); err == nil {
			return nil
		} else if errors.Is(err, errSkipped) {
			question = tr("A reserve that takes long is of little help. Choose another?", "Uma reserva que demora ajuda pouco. Escolher outra?")
		} else {
			delete(w.set, reserveSetting) // it would fail together with the main one
			w.failed(explained(err))
		}
		if llm.KindOf(err) != llm.ErrAuth { // that is about the key
			failed = append(failed, name)
		}
		if again, askErr := w.yes(ctx, question, true); askErr != nil || !again {
			return askErr
		}
	}
}
