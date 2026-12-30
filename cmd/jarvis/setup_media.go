package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/config"
	"github.com/gustavoz65/jarvis-agent/internal/llm"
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
		for _, name := range []string{"JARVIS_VISION_MODELS", "JARVIS_IMAGE_PROVIDER", "JARVIS_IMAGE_MODEL", "JARVIS_SPEECH_PROVIDER", "JARVIS_SPEECH_VOICE", "JARVIS_SPEECH_API_KEY", keepSetting, speakSetting, speakAllSetting} {
			delete(w.set, name)
		}
		return nil
	}
	if err := w.vision(ctx); err != nil {
		return err
	}
	if w.set["NVIDIA_API_KEY"] != "" && w.set["JARVIS_WORKSPACE"] != "" { // the pictures go to the folder
		if err := w.painter(ctx); err != nil {
			return err
		}
	}
	return w.speech(ctx)
}

func (w *wizard) painter(ctx context.Context) error {
	return w.ability(ctx, tr("May it make pictures, with the FLUX model of NVIDIA?", "Ele pode criar imagens, com o modelo FLUX da NVIDIA?"), tr("making a picture", "criando uma imagem"),
		map[string]string{"JARVIS_IMAGE_PROVIDER": "nvidia", "JARVIS_IMAGE_MODEL": "black-forest-labs/flux.2-klein-4b"}, app.CheckPainter)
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
	services := voiceServices()
	options, texts, def := []string{"1"}, []string{tr("A voice of this computer: free, and nothing leaves it. The audio is not stored.", "Uma voz deste computador: de graça, e nada sai dele. O áudio não fica salvo.")}, "1"
	for i, s := range services {
		options = append(options, strconv.Itoa(i+2))
		texts = append(texts, fmt.Sprintf(tr("A voice of %s: more natural. It needs a key, and the text of the answers goes to their service.", "Uma voz da %s: mais natural. Precisa de uma chave, e o texto das respostas vai para o serviço deles."), s.name))
		if s.provider == before {
			def = options[i+1]
		}
	}
	w.options(texts)
	choice, err := w.choose(ctx, tr("Which one?", "Qual?"), def, options...)
	if err != nil {
		return err
	}
	voice := ""
	if before == "" || choice == def {
		voice = w.set["JARVIS_SPEECH_VOICE"]
	}
	delete(w.set, "JARVIS_SPEECH_VOICE")
	delete(w.set, keepSetting)
	if choice == "1" {
		return inOrder(ctx, func(ctx context.Context) error { return w.systemVoice(ctx, voice) }, w.longAnswers)
	}
	if choice != def { // those of another service
		for _, name := range []string{"JARVIS_SPEECH_MODEL", "JARVIS_SPEECH_BASE_URL", "JARVIS_SPEECH_API_KEY"} {
			delete(w.set, name)
		}
	}
	i, _ := strconv.Atoi(choice)
	return inOrder(ctx, func(ctx context.Context) error { return w.libraryVoice(ctx, services[i-2], voice) }, w.longAnswers)
}

// longAnswers asks how much of a long answer is said.
func (w *wizard) longAnswers(ctx context.Context) error {
	if w.set["JARVIS_SPEECH_PROVIDER"] == "" { // no voice was chosen
		return nil
	}
	w.say("%s", tr("Of a long answer, what does it say? The screen always has all of it.", "De uma resposta longa, o que ele fala? Na tela ela sempre aparece inteira."))
	w.options([]string{
		tr("A summary of one or two sentences. It is heard sooner, and spends less of the credit of the voice.", "Um resumo de uma ou duas frases. Você ouve mais rápido e gasta menos crédito da voz."),
		tr("All of it.", "Tudo."),
	})
	def := "1"
	if w.set[speakAllSetting] == "true" {
		def = "2"
	}
	choice, err := w.choose(ctx, tr("Which one?", "Qual?"), def, "1", "2")
	if err != nil {
		return err
	}
	if delete(w.set, speakAllSetting); choice == "2" {
		w.set[speakAllSetting] = "true"
	}
	return nil
}

const keepSetting = "JARVIS_SPEECH_KEEP_MB"

// voiceService is a service with a library of voices.
type voiceService struct {
	provider, name string
	start          string // where a key and a voice come from
	id             *regexp.Regexp
	length         int
	copies         string // whose voice one of them may be
}

func voiceServices() []voiceService {
	return []voiceService{
		{"fish", "Fish Audio",
			tr("Create a key at https://fish.audio/app/api-keys and choose a voice at https://fish.audio/discovery.", "Crie uma chave em https://fish.audio/app/api-keys e escolha uma voz em https://fish.audio/discovery."),
			regexp.MustCompile(`\b[0-9a-f]{32}\b`), 32,
			tr("Anybody can publish a voice there, also a copy of somebody else's.", "Qualquer um pode publicar uma voz lá, até a cópia da voz de outra pessoa.")},
		{"elevenlabs", "ElevenLabs",
			tr("At https://elevenlabs.io, open \"MCP and API\" at the bottom of the menu and create a key that may use Text to Speech and read Voices. The id of a voice is in its menu, under Voices.",
				"Em https://elevenlabs.io, abra \"MCP and API\" no fim do menu e crie uma chave que possa usar Text to Speech e ler Voices. O código de uma voz fica no menu dela, em Voices."),
			regexp.MustCompile(`\b[0-9A-Za-z]{20}\b`), 20,
			tr("A voice there may be a copy of somebody's.", "Uma voz de lá pode ser a cópia da voz de alguém.")},
	}
}

// voiceOrigin explains the word with which a service tells how a voice was made.
func voiceOrigin(made string) string {
	switch made {
	case "premade":
		return tr("It is one of the service itself.", "É uma voz do próprio serviço.")
	case "generated":
		return tr("It was generated from a description, not copied from a person.", "Foi criada a partir de uma descrição, não copiada de uma pessoa.")
	case "cloned":
		return tr("It is a copy made from a recording. The service does not say whose voice it is.", "É uma cópia feita a partir de uma gravação. O serviço não diz de quem é a voz.")
	case "professional":
		return tr("It is a copy of the voice of a person.", "É a cópia da voz de uma pessoa.")
	}
	return ""
}

// voiceProblem explains a failure of the service that speaks.
func voiceProblem(err error) error {
	return serviceProblem(err, tr("The voice service", "O serviço de voz"))
}

// serviceProblem explains a failure of the service with that name, which opens the sentence.
func serviceProblem(err error, name string) error {
	var e *llm.Error
	if !errors.As(err, &e) {
		return err
	}
	var text string
	switch e.Kind {
	case llm.ErrAuth:
		text = name + tr(" refused the key, or the key may not do this.", " não aceitou a chave, ou a chave não tem permissão para isso.")
	case llm.ErrBilling:
		text = name + tr(" says that there is no credit left, or that the plan does not include this.", " diz que acabou o crédito, ou que o plano não inclui isso.")
	case llm.ErrModelNotFound:
		text = name + tr(" did not find what was chosen.", " não achou o que foi escolhido.")
	case llm.ErrRateLimit:
		text = name + tr(" refused: too many requests. Wait a little.", " recusou: pedidos demais. Espere um pouco.")
	case llm.ErrTimeout, llm.ErrNetwork:
		text = name + tr(" did not answer.", " não respondeu.")
	default:
		return err
	}
	return fmt.Errorf("%s (%s)", text, e.Message)
}

// libraryVoice uses a voice of the library of a service.
func (w *wizard) libraryVoice(ctx context.Context, s voiceService, voice string) error {
	w.say("%s", s.start)
	for ask := true; ; {
		if ask {
			if err := w.credential(ctx, "JARVIS_SPEECH_API_KEY", fmt.Sprintf(tr("Key of %s:", "Chave da %s:"), s.name)); err != nil {
				return err
			}
		}
		pasted, err := w.text(ctx, tr("Id of the voice, or the address of its page:", "Código da voz, ou o endereço da página dela:"), voice)
		if err != nil {
			return err
		}
		good := false
		if voice, ask = s.id.FindString(pasted), false; voice == "" {
			w.say(tr("An id has %d letters and digits.", "O código tem %d letras e números."), s.length)
		} else if good, ask, err = w.tryVoice(ctx, s, voice); err != nil {
			return err
		}
		if good {
			break
		}
		if again, err := w.yes(ctx, tr("Try again?", "Tentar de novo?"), true); err != nil || !again {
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
	w.set["JARVIS_SPEECH_PROVIDER"], w.set["JARVIS_SPEECH_VOICE"], w.set[speakSetting] = s.provider, voice, "true"
	return nil
}

// tryVoice says whose voice it is, and lets the user hear it. It also tells whether the key was refused.
func (w *wizard) tryVoice(ctx context.Context, s voiceService, id string) (good, refused bool, err error) {
	cfg, err := configWithoutDatabase(environment{lookup: func(name string) (string, bool) {
		if v, ok := map[string]string{"JARVIS_SPEECH_PROVIDER": s.provider, "JARVIS_SPEECH_VOICE": id}[name]; ok {
			return v, true
		}
		return w.lookup(name)
	}})
	if err != nil {
		w.failed(err)
		return false, false, nil
	}
	// Without the permission to read about voices a key may still speak, so this is not the end.
	about, made, err := app.AboutVoice(ctx, cfg)
	if err != nil {
		if ctx.Err() != nil {
			return false, false, ctx.Err()
		}
		w.say(tr("  The service did not say whose voice it is: %v", "  O serviço não disse de quem é a voz: %v"), printable(voiceProblem(err).Error()))
	} else {
		w.say("  %.500s", printable(strings.Join(strings.Fields(about), " ")))
		if origin := voiceOrigin(made); origin != "" {
			w.say("  %s", origin)
		}
	}
	w.say("%s %s", s.copies, tr("Only use one that is original, or that its owner allows.", "Só use uma que seja original, ou que o dono permita."))
	if allowed, err := w.yes(ctx, tr("Is this one?", "É o caso desta?"), false); err != nil || !allowed {
		return false, false, err
	}
	voice, err := app.NewVoice(cfg)
	if err != nil {
		return false, false, err
	}
	good, err = w.hear(ctx, voice)
	var e *llm.Error
	service := errors.As(err, &e)
	if err != nil && ctx.Err() == nil && (service || !errors.Is(err, io.EOF)) { // the end of the input ends the setup
		w.failed(voiceProblem(err))
		return false, service && e.Kind == llm.ErrAuth, nil
	}
	return good, false, err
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
	w.failed(explained(err))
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

// seers are models that see pictures. NVIDIA does not give every account the same ones, and turns them off
// with time.
var seers = map[string][]string{
	"nvidia": {"nvidia/nemotron-3.5-super-vl-120b-a12b", "nvidia/nemotron-3-nano-omni-30b-a3b-reasoning", "google/gemma-3-12b-it"},
	"ollama": {"qwen3-vl:4b"},
}

func (w *wizard) vision(ctx context.Context) error {
	provider := w.set["JARVIS_LLM_PROVIDER"]
	stored := ""
	if p, m, _ := strings.Cut(w.set["JARVIS_VISION_MODELS"], ":"); p == provider {
		stored = m
	}
	var failed []string
	if provider != "ollama" {
		w.say("%s", tr("The pictures go to the service of the model as they are, so it asks you each time.", "As imagens vão para o serviço do modelo como estão, então ele pede a sua permissão a cada vez."))
	}
	for {
		name, err := w.text(ctx, tr("Model that sees pictures, `none` for none:", "Modelo que vê imagens, `nenhum` para nenhum:"), or(suggested(stored, seers[provider], failed), noName()))
		if err != nil {
			return err
		}
		if delete(w.set, "JARVIS_VISION_MODELS"); isNoName(name) {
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
		w.failed(explained(err))
		failed = append(failed, name)
		again, askErr := w.yes(ctx, tr("Try another model?", "Tentar outro modelo?"), true)
		if askErr != nil || !again {
			return askErr
		}
	}
}
