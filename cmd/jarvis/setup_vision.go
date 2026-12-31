package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/config"
	"github.com/gustavoz65/jarvis-agent/internal/llm"
)

const visionSetting = "JARVIS_VISION_MODELS"

// seers are models of a service that see pictures. NVIDIA does not give every account the same ones, and
// turns them off with time.
var seers = map[string][]string{
	"nvidia": {"nvidia/nemotron-3.5-super-vl-120b-a12b", "nvidia/nemotron-3-nano-omni-30b-a3b-reasoning", "qwen/qwen4-35b-a3b", "google/gemma-3-12b-it"},
}

// The model of this machine that sees. It answers without thinking first, which without a graphics card
// takes longer than the answer. A picture needs a small context, and that of the container would take twice
// the memory, so it gets a name of its own with less.
const (
	localSeer       = "qwen3-vl:2b-instruct"
	smallSeer       = "qwen3-vl:2b-jarvis"
	localSeerWindow = 8192
)

// vision asks who looks at the pictures, and tries it.
func (w *wizard) vision(ctx context.Context) error {
	service := w.set["JARVIS_LLM_PROVIDER"]
	provider, stored, _ := strings.Cut(w.set[visionSetting], ":")
	if service == "ollama" && !w.starts(modelContainer) { // the Ollama of the user, who brings the models
		w.closeEyes()
		return w.namedSeer(ctx, service, or(stored, localSeer))
	}
	w.say("%s", tr("Who looks at the pictures?", "Quem olha as imagens?"))
	const hosted, here, nobody = "hosted", "here", "nobody"
	kinds, texts := []string{here, nobody}, []string{
		tr("A model on this machine, with Ollama in Docker: nothing leaves it. Downloads about 6 GB, which take 10 on the disk, and without a graphics card takes about a minute for each picture.",
			"Um modelo nesta máquina, com o Ollama no Docker: nada sai dela. Baixa uns 6 GB, que ocupam 10 no disco, e sem placa de vídeo leva perto de um minuto por imagem."),
		tr("Nobody.", "Ninguém."),
	}
	if service != "ollama" {
		kinds, texts = append([]string{hosted}, kinds...), append([]string{fmt.Sprintf(
			tr("A model of the service you already use (%s), with the same key. The picture goes there as it is, so it asks you each time.", "Um modelo do serviço que você já usa (%s), com a mesma chave. A imagem vai para lá como está, então ele pede a sua permissão a cada vez."), vendorName(service))}, texts...)
	}
	w.options(texts)
	options := []string{"1", "2", "3"}[:len(kinds)]
	next := kinds[0]
	if provider == "ollama" {
		next = here
	}
	for again := false; ; again = true {
		choice, err := w.choose(ctx, tr("Which one?", "Qual?"), strconv.Itoa(slices.Index(kinds, next)+1), options...)
		if err != nil {
			return err
		}
		w.closeEyes()
		kind := kinds[choice[0]-'1']
		switch {
		case kind == nobody:
			return nil
		case kind == here:
			next, err = nobody, w.localVision(ctx)
		case again:
			err = w.namedSeer(ctx, service, "")
		default:
			if provider != service {
				stored = ""
			}
			next, err = here, w.hostedVision(ctx, service, stored)
		}
		if err != nil || w.set[visionSetting] != "" {
			return err
		}
	}
}

// closeEyes leaves nobody to look at pictures.
func (w *wizard) closeEyes() {
	delete(w.set, visionSetting)
	if w.set["JARVIS_LLM_PROVIDER"] != "ollama" {
		w.forgetContainer(modelContainer)
	}
}

// hostedVision keeps the stored model if it still works, or finds one that does.
func (w *wizard) hostedVision(ctx context.Context, provider, stored string) error {
	if stored != "" {
		if err := w.namedSeer(ctx, provider, stored); err != nil || w.set[visionSetting] != "" {
			return err
		}
	}
	names := slices.DeleteFunc(slices.Clone(seers[provider]), func(n string) bool { return n == stored })
	if len(names) == 0 {
		if stored != "" {
			return nil
		}
		return w.namedSeer(ctx, provider, "")
	}
	name, answer, err := w.fastest(ctx, tr("showing them a red picture", "mostrando uma imagem vermelha a eles"), visionSetting, provider, names, seeRed)
	if err == nil {
		w.set[visionSetting] = provider + ":" + name
		w.saw(name, answer)
		return nil
	}
	return w.passed(ctx, err)
}

// namedSeer asks for the name of a model that sees, and tries it.
func (w *wizard) namedSeer(ctx context.Context, provider, suggestion string) error {
	name, err := w.text(ctx, tr("Model that sees pictures, `none` for none:", "Modelo que vê imagens, `nenhum` para nenhum:"), or(suggestion, noName()))
	if err != nil || isNoName(name) {
		return err
	}
	return w.trySeer(ctx, provider, name)
}

func (w *wizard) trySeer(ctx context.Context, provider, name string) error {
	w.set[visionSetting] = provider + ":" + name
	answer := ""
	err := w.try(ctx, tr("showing it a red picture", "mostrando uma imagem vermelha"), func(ctx context.Context, c config.Config) (err error) {
		answer, err = seeRed(ctx, c)
		return err
	})
	if err == nil {
		w.saw(name, answer)
		return nil
	}
	if !errors.Is(err, errSkipped) { // it may only be slow
		delete(w.set, visionSetting)
	}
	return w.passed(ctx, err)
}

func seeRed(ctx context.Context, c config.Config) (string, error) {
	return app.CheckVision(ctx, c, tr("Which color fills this picture? Answer with one word.", "Que cor preenche esta imagem? Responda com uma palavra."))
}

func (w *wizard) saw(name, answer string) {
	w.say(tr("%s looked at a red picture and said: %s", "O %s olhou uma imagem vermelha e disse: %s"), name, printable(answer))
}

// passed tells of a test that did not end well. Only the end of the setup is an error.
func (w *wizard) passed(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, errSkipped):
		w.say("%s", tr("Test skipped.", "Teste pulado."))
	default:
		w.failed(explained(err))
	}
	return nil
}

// localVision runs a model that sees in the Ollama of Docker.
func (w *wizard) localVision(ctx context.Context) error {
	err := w.docker(ctx)
	if err == nil {
		err = download(ctx, modelImage, w.interactive())
	}
	address := ""
	if err == nil {
		w.busy(tr("starting Ollama", "subindo o Ollama"))
		address, err = ensureOllama(ctx)
		w.rest()
	}
	if err == nil {
		err = pullModel(ctx, localSeer, w.interactive())
	}
	if err == nil {
		err = shrinkModel(ctx, address, localSeer, smallSeer, localSeerWindow)
	}
	if err != nil {
		return w.passed(ctx, err)
	}
	w.useContainer(modelContainer)
	w.set["OLLAMA_BASE_URL"] = address
	if err = w.trySeer(ctx, "ollama", smallSeer); w.set[visionSetting] == "" {
		w.closeEyes()
	}
	return err
}

// testVision shows a picture to the model that sees. One of this machine may take longer than the panel
// waits, so there it only has to be installed.
func (w *wizard) testVision(ctx context.Context) (string, error) {
	return w.with(func(ctx context.Context, c config.Config) error {
		if provider, name, _ := strings.Cut(w.value(visionSetting), ":"); provider == "ollama" {
			err := ping(ctx, or(w.value("OLLAMA_BASE_URL"), "http://localhost:11434/v1")+"/models/"+name)
			if err != nil {
				err = fmt.Errorf(tr("the model is not there, or Ollama is off: %w", "o modelo não está lá, ou o Ollama está desligado: %w"), err)
			}
			return err
		}
		_, err := seeRed(ctx, c)
		return err
	})(ctx)
}

// soon is how long a model has to answer when several are tried.
const soon = time.Minute

// fastest asks all the models at once, each one in the place of setting, and returns the first that
// answers. When none does, the error is one that passes with time, if there is one.
func (w *wizard) fastest(ctx context.Context, doing, setting, provider string, names []string, ask func(context.Context, config.Config) (string, error)) (name, answer string, err error) {
	configs := make([]config.Config, len(names))
	for i, n := range names {
		configs[i], err = localConfig(environment{lookup: func(s string) (string, bool) {
			if s == setting {
				return provider + ":" + n, true
			}
			return w.lookup(s)
		}})
		if err != nil {
			return "", "", err
		}
	}
	type result struct {
		of     int
		answer string
		err    error
	}
	err = w.watch(ctx, doing, stillWaiting(), func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, soon)
		defer cancel()
		results := make(chan result, len(names))
		for i, c := range configs {
			go func() {
				answer, err := ask(ctx, c)
				results <- result{i, answer, late(err)}
			}()
		}
		errs := make([]error, len(names))
		for range names {
			r := <-results
			if r.err == nil {
				name, answer = names[r.of], r.answer
				return nil
			}
			errs[r.of] = r.err
		}
		return errs[max(0, slices.IndexFunc(errs, passes))]
	})
	return name, answer, err
}

func stillWaiting() string {
	return tr("still waiting. Ctrl-C skips the test", "ainda esperando. Ctrl-C pula o teste")
}

// late says that a service took too long, instead of what Go calls that.
func late(err error) error {
	if errors.Is(err, context.DeadlineExceeded) && llm.KindOf(err) == "" {
		return &llm.Error{Kind: llm.ErrTimeout, Message: tr("no answer in time", "sem resposta no prazo"), Err: err}
	}
	return err
}

// passes tells that the failure is of the service, and may be over later.
func passes(err error) bool {
	var e *llm.Error
	return errors.As(err, &e) && e.Retryable()
}
