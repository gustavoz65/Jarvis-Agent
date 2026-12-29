package main

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/config"
)

// media asks about pictures and speech, trying each one.
func (w *wizard) media(ctx context.Context) error {
	had := w.set["JARVIS_VISION_MODELS"]+w.set["JARVIS_IMAGE_PROVIDER"]+w.set["JARVIS_SPEECH_PROVIDER"] != ""
	yes, err := w.yes(ctx, tr("Set up pictures and speech? It can look at pictures, make them, and record audio.", "Configurar imagens e voz? Ele pode ver imagens, criar imagens e gravar áudio."), had)
	if err != nil {
		return err
	}
	if !yes {
		for _, name := range []string{"JARVIS_VISION_MODELS", "JARVIS_IMAGE_PROVIDER", "JARVIS_IMAGE_MODEL", "JARVIS_SPEECH_PROVIDER", "JARVIS_SPEECH_VOICE"} {
			delete(w.set, name)
		}
		return nil
	}
	if err := w.vision(ctx); err != nil || w.set["JARVIS_WORKSPACE"] == "" { // what it makes goes to the folder
		return err
	}
	if w.set["NVIDIA_API_KEY"] != "" {
		err := w.ability(ctx, tr("May it make pictures, with the FLUX model of NVIDIA?", "Ele pode criar imagens, com o modelo FLUX da NVIDIA?"), tr("making a picture", "criando uma imagem"),
			map[string]string{"JARVIS_IMAGE_PROVIDER": "nvidia", "JARVIS_IMAGE_MODEL": "black-forest-labs/flux.1-schnell"}, app.CheckPainter)
		if err != nil {
			return err
		}
	}
	voice := map[string]string{"JARVIS_SPEECH_PROVIDER": "system", "JARVIS_SPEECH_VOICE": ""}
	if portuguese && runtime.GOOS == "linux" {
		voice["JARVIS_SPEECH_VOICE"] = "pt-br"
	}
	return w.ability(ctx, tr("May it record audio with the voice of this computer? Nothing leaves it.", "Ele pode gravar áudio com a voz deste computador? Nada sai dele."), tr("trying the voice", "testando a voz"), voice, app.CheckVoice)
}

// ability turns on a tool that has nothing to choose, when it works.
func (w *wizard) ability(ctx context.Context, question, doing string, values map[string]string, check func(context.Context, config.Config) error) error {
	for name := range values {
		delete(w.set, name)
	}
	yes, err := w.yes(ctx, question, true)
	if err != nil || !yes {
		return err
	}
	for name, v := range values {
		if v != "" {
			w.set[name] = v
		}
	}
	if err = w.try(ctx, doing, check); err == nil {
		w.say("%s", tr("It works.", "Funciona."))
		return nil
	}
	w.failed(err)
	keep, err := w.yes(ctx, tr("Leave it on anyway?", "Deixar ligado mesmo assim?"), false)
	if !keep {
		for name := range values {
			delete(w.set, name)
		}
	}
	return err
}

func (w *wizard) try(ctx context.Context, doing string, check func(context.Context, config.Config) error) error {
	cfg, err := localConfig(environment{lookup: w.lookup})
	if err != nil {
		return err
	}
	w.busy(doing)
	defer w.rest()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return check(ctx, cfg)
}

func (w *wizard) vision(ctx context.Context) error {
	provider := w.set["JARVIS_LLM_PROVIDER"]
	model := map[string]string{"nvidia": "google/gemma-3-12b-it", "ollama": "qwen3-vl:4b"}[provider]
	if p, m, _ := strings.Cut(w.set["JARVIS_VISION_MODELS"], ":"); p == provider {
		model = m
	}
	if provider != "ollama" {
		w.say("%s", tr("The pictures go to the service of the model as they are, so it asks you each time.", "As imagens vão para o serviço do modelo como estão, então ele pede a sua permissão a cada vez."))
	}
	for {
		name, err := w.text(ctx, tr("Model that sees pictures, `none` for none:", "Modelo que vê imagens, `none` para nenhum:"), model)
		if err != nil {
			return err
		}
		if delete(w.set, "JARVIS_VISION_MODELS"); name == "none" || name == "" {
			return nil
		}
		w.set["JARVIS_VISION_MODELS"] = fmt.Sprintf("%s:%s", provider, name)
		if strings.Contains(w.set["JARVIS_CONTAINERS"], modelContainer) {
			err = pullModel(ctx, name, w.interactive())
		}
		answer := ""
		if err == nil {
			err = w.try(ctx, tr("showing it a red picture", "mostrando uma imagem vermelha"), func(ctx context.Context, c config.Config) (err error) {
				answer, err = app.CheckVision(ctx, c)
				return err
			})
		}
		if err == nil {
			w.say(tr("It looked at a red picture and said: %s", "Ele olhou uma imagem vermelha e disse: %s"), printable(answer))
			return nil
		}
		w.failed(err)
		again, askErr := w.yes(ctx, tr("Try another model?", "Tentar outro modelo?"), true)
		if askErr != nil || !again {
			return askErr
		}
	}
}
