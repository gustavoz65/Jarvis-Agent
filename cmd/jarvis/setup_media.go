package main

import (
	"context"
	"fmt"
	"regexp"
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
		for _, name := range []string{"JARVIS_VISION_MODELS", "JARVIS_IMAGE_PROVIDER", "JARVIS_IMAGE_MODEL", "JARVIS_SPEECH_PROVIDER", "JARVIS_SPEECH_VOICE", "JARVIS_SPEECH_API_KEY", keepSetting, speakSetting} {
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

// speech picks who speaks the answers.
func (w *wizard) speech(ctx context.Context) error {
	yes, err := w.yes(ctx, tr("May it speak the answers aloud?", "Ele pode falar as respostas em voz alta?"), true)
	before := w.set["JARVIS_SPEECH_PROVIDER"]
	delete(w.set, speakSetting)
	delete(w.set, "JARVIS_SPEECH_PROVIDER")
	if err != nil || !yes {
		return err
	}
	w.options([]string{
		tr("A voice of this computer: free, and nothing leaves it. The audio is not stored.", "Uma voz deste computador: de graça, e nada sai dele. O áudio não fica salvo."),
		tr("A voice of Fish Audio: more natural. It needs a key, and the text of the answers goes to their service.", "Uma voz da Fish Audio: mais natural. Precisa de uma chave, e o texto das respostas vai para o serviço deles."),
	})
	choice, err := w.choose(ctx, tr("Which one?", "Qual?"), map[bool]string{true: "2", false: "1"}[before == "fish"], "1", "2")
	if err != nil {
		return err
	}
	voice := ""
	if before == "" || (before == "fish") == (choice == "2") {
		voice = w.set["JARVIS_SPEECH_VOICE"]
	}
	delete(w.set, "JARVIS_SPEECH_VOICE")
	delete(w.set, keepSetting)
	if choice == "2" {
		if before != "fish" { // those of another service
			for _, name := range []string{"JARVIS_SPEECH_MODEL", "JARVIS_SPEECH_BASE_URL", "JARVIS_SPEECH_API_KEY"} {
				delete(w.set, name)
			}
		}
		return w.fishVoice(ctx, voice)
	}
	return w.systemVoice(ctx, voice)
}

const keepSetting = "JARVIS_SPEECH_KEEP_MB"

var fishID = regexp.MustCompile(`\b[0-9a-f]{32}\b`)

// fishVoice uses a voice of the library of Fish Audio.
func (w *wizard) fishVoice(ctx context.Context, voice string) error {
	w.say("%s", tr("Create a key at https://fish.audio/app/api-keys and choose a voice at https://fish.audio/discovery.", "Crie uma chave em https://fish.audio/app/api-keys e escolha uma voz em https://fish.audio/discovery."))
	if err := w.credential(ctx, "JARVIS_SPEECH_API_KEY", tr("Key of Fish Audio:", "Chave da Fish Audio:")); err != nil {
		return err
	}
	for {
		pasted, err := w.text(ctx, tr("Id of the voice, or the address of its page:", "Código da voz, ou o endereço da página dela:"), voice)
		if err != nil {
			return err
		}
		good := false
		if voice = fishID.FindString(pasted); voice == "" {
			w.say("%s", tr("An id has 32 letters and digits.", "O código tem 32 letras e números."))
		} else if good, err = w.tryFish(ctx, voice); err != nil {
			return err
		}
		if good {
			break
		}
		if again, err := w.yes(ctx, tr("Try another voice?", "Tentar outra voz?"), true); err != nil || !again {
			return err
		}
	}
	keep, err := w.yes(ctx, tr("Keep the audio on this computer, so that a repeated sentence is not made again? At most 200 MB: then the oldest go. /forget erases them.", "Guardar os áudios neste computador, para não gerar de novo uma frase repetida? No máximo 200 MB: depois, os mais antigos saem. /esquecer apaga tudo."), true)
	if err != nil {
		return err
	}
	if keep {
		w.set[keepSetting] = "200"
	}
	w.set["JARVIS_SPEECH_PROVIDER"], w.set["JARVIS_SPEECH_VOICE"], w.set[speakSetting] = "fish", voice, "true"
	return nil
}

// tryFish says whose voice it is, and lets the user hear it.
func (w *wizard) tryFish(ctx context.Context, id string) (bool, error) {
	cfg, err := voiceConfig(environment{lookup: func(name string) (string, bool) {
		if v, ok := map[string]string{"JARVIS_SPEECH_PROVIDER": "fish", "JARVIS_SPEECH_VOICE": id}[name]; ok {
			return v, true
		}
		return w.lookup(name)
	}})
	about := ""
	if err == nil {
		about, err = app.AboutVoice(ctx, cfg)
	}
	if err != nil {
		w.failed(err)
		return false, nil
	}
	w.say("  %.500s", printable(strings.Join(strings.Fields(about), " ")))
	w.say("%s", tr("Anybody can publish a voice there, also a copy of somebody else's. Only use one that is original, or that its owner allows.", "Qualquer um pode publicar uma voz lá, até a cópia da voz de outra pessoa. Só use uma que seja original, ou que o dono permita."))
	if allowed, err := w.yes(ctx, tr("Is this one?", "É o caso desta?"), false); err != nil || !allowed {
		return false, err
	}
	voice, err := app.NewVoice(cfg)
	if err != nil {
		return false, err
	}
	good, err := w.hear(ctx, voice)
	if err != nil && ctx.Err() == nil {
		w.failed(err)
		return false, nil
	}
	return good, err
}

// hear says a sentence and asks if it was good.
func (w *wizard) hear(ctx context.Context, voice media.Voice) (bool, error) {
	w.busy(tr("speaking", "falando"))
	audio, err := voice.Speak(ctx, tr("Hello. I am Jarvis. How can I help you?", "Olá. Eu sou o Jarvis. Como posso ajudar?"), "wav")
	if err == nil {
		err = media.Play(ctx, audio)
	}
	if w.rest(); err != nil {
		return false, err
	}
	return w.yes(ctx, tr("Did you hear it, and like it?", "Você ouviu, e gostou?"), true)
}

// systemVoice picks one of the voices of this machine.
func (w *wizard) systemVoice(ctx context.Context, before string) error {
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
		if v.Name == before {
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
		good, err := w.hear(ctx, media.System{Name: name})
		if err != nil && ctx.Err() == nil {
			w.failed(err)
			return nil
		}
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
