package main

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/config"
	"github.com/gustavoz65/jarvis-agent/internal/tools/media"
)

// media asks about pictures and speech, trying each one.
func (w *wizard) media(ctx context.Context) error {
	had := w.set["JARVIS_VISION_MODELS"]+w.set["JARVIS_IMAGE_PROVIDER"]+w.set["JARVIS_SPEECH_PROVIDER"] != ""
	yes, err := w.yes(ctx, tr("Set up pictures and speech? It can look at pictures, make them, and speak the answers.", "Configurar imagens e voz? Ele pode ver imagens, criar imagens e falar as respostas."), had)
	if err != nil {
		return err
	}
	if !yes {
		for _, name := range []string{"JARVIS_VISION_MODELS", "JARVIS_IMAGE_PROVIDER", "JARVIS_IMAGE_MODEL", "JARVIS_SPEECH_PROVIDER", "JARVIS_SPEECH_VOICE", speakSetting} {
			delete(w.set, name)
		}
		return nil
	}
	if err := w.vision(ctx); err != nil {
		return err
	}
	if w.set["NVIDIA_API_KEY"] != "" && w.set["JARVIS_WORKSPACE"] != "" { // the pictures go to the folder
		err := w.ability(ctx, tr("May it make pictures, with the FLUX model of NVIDIA?", "Ele pode criar imagens, com o modelo FLUX da NVIDIA?"), tr("making a picture", "criando uma imagem"),
			map[string]string{"JARVIS_IMAGE_PROVIDER": "nvidia", "JARVIS_IMAGE_MODEL": "black-forest-labs/flux.1-schnell"}, app.CheckPainter)
		if err != nil {
			return err
		}
	}
	return w.speech(ctx)
}

// speech picks one of the voices of this machine.
func (w *wizard) speech(ctx context.Context) error {
	yes, err := w.yes(ctx, tr("May it speak the answers aloud, with a voice of this computer? The audio is not stored.", "Ele pode falar as respostas em voz alta, com uma voz deste computador? O áudio não fica salvo."), true)
	if delete(w.set, speakSetting); err != nil || !yes {
		delete(w.set, "JARVIS_SPEECH_PROVIDER")
		return err
	}
	voices, err := media.Voices(ctx)
	if err != nil {
		w.failed(err)
		return nil
	}
	voices = suitable(voices)
	options, texts, def := []string{"1"}, []string{tr("The default of the system.", "A padrão do sistema.")}, "1"
	for i, v := range voices {
		options = append(options, strconv.Itoa(i+2))
		texts = append(texts, strings.TrimSpace(printable(fmt.Sprintf("%s  %s %s", v.Name, v.Language, v.About))))
		if v.Name == w.set["JARVIS_SPEECH_VOICE"] {
			def = options[i+1]
		}
	}
	w.options(texts)
	if runtime.GOOS == "windows" {
		w.say("%s", tr("Windows has more voices in Settings, Time & language, Speech.", "O Windows tem mais vozes em Configurações, Hora e idioma, Fala."))
	}
	for {
		choice, err := w.choose(ctx, tr("Which voice?", "Qual voz?"), def, options...)
		if err != nil {
			return err
		}
		name := ""
		if i, _ := strconv.Atoi(choice); i > 1 {
			name = voices[i-2].Name
		}
		w.busy(tr("speaking", "falando"))
		audio, err := media.System{Name: name}.Speak(ctx, tr("Hello. I am Jarvis. How can I help you?", "Olá. Eu sou o Jarvis. Como posso ajudar?"), "wav")
		if err == nil {
			err = media.Play(ctx, audio)
		}
		w.rest()
		if err != nil {
			w.failed(err)
			return nil
		}
		good, err := w.yes(ctx, tr("Did you hear it, and like it?", "Você ouviu, e gostou?"), true)
		if err != nil {
			return err
		}
		if good {
			w.set["JARVIS_SPEECH_PROVIDER"], w.set["JARVIS_SPEECH_VOICE"], w.set[speakSetting] = "system", name, "true"
			return nil
		}
		if again, err := w.yes(ctx, tr("Try another voice?", "Tentar outra voz?"), true); err != nil || !again {
			return err
		}
	}
}

// suitable picks the voices that speak the language of the user or British English, at most twelve.
func suitable(all []media.Installed) []media.Installed {
	mine := tr("en", "pt")
	rank := func(v media.Installed) int {
		language := strings.ToLower(v.Language)
		switch {
		case strings.HasPrefix(language, mine):
			return 0
		case strings.HasPrefix(language, "en-gb"):
			return 1
		}
		return 2
	}
	out := slices.DeleteFunc(slices.Clone(all), func(v media.Installed) bool { return rank(v) == 2 })
	slices.SortStableFunc(out, func(a, b media.Installed) int { return rank(a) - rank(b) })
	return out[:min(len(out), 12)]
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
