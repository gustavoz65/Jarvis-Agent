package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/llm"
	"github.com/gustavoz65/jarvis-agent/internal/tools/media"
)

const (
	listenSetting  = "JARVIS_LISTEN_PROVIDER"
	understandTime = 45 * time.Second // to write down what was said
)

// listenWords are the command that opens the microphone. Tab writes it.
var listenWords = []string{"/listen", "/ouvir"}

// microphone is how the user speaks to it. It is open only while it says so on the screen.
type microphone struct {
	ear  media.Ear
	open func(context.Context) (io.ReadCloser, error)
}

// newMicrophone returns nil when nobody writes down what is said.
func newMicrophone(env environment) (*microphone, error) {
	listen, _ := env.lookup(listenSetting)
	speech, _ := env.lookup("JARVIS_SPEECH_PROVIDER")
	if listen == "" && speech != "elevenlabs" {
		return nil, nil // the rest of the configuration may be of a server
	}
	cfg, err := configWithoutDatabase(env)
	if err != nil {
		return nil, err
	}
	ear, err := app.NewEar(cfg)
	if err != nil || ear == nil {
		return nil, err
	}
	return &microphone{ear, media.OpenMicrophone}, nil
}

// record hears one speech, and shows how loud it is. The audio is only in memory.
func (m *microphone) record(ctx context.Context, s *screen, enough <-chan struct{}) ([]byte, error) {
	s.busy(tr("opening the microphone", "abrindo o microfone"))
	defer s.rest()
	sound, err := m.open(ctx)
	if err != nil {
		return nil, err
	}
	defer sound.Close()
	levels := make([]float64, meterBars*meterFrames)
	return media.Listen(ctx, sound, enough, func(loud float64) {
		levels = append(levels[1:], loud)
		s.relabel(tr("Listening", "Ouvindo") + " " + meter(levels))
	})
}

const (
	meterBars   = 8
	meterFrames = 3 // in each bar
)

// meter draws how loud the last moments were.
func meter(levels []float64) string {
	bars := []rune("▁▂▃▄▅▆▇█")
	var b strings.Builder
	for part := range slices.Chunk(levels, meterFrames) {
		b.WriteRune(bars[int(slices.Max(part)*float64(len(bars)-1)+0.5)])
	}
	return b.String()
}

// understand returns the words of an audio.
func (m *microphone) understand(ctx context.Context, audio []byte) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, understandTime)
	defer cancel()
	text, err := m.ear.Transcribe(ctx, audio, tr("en", "pt"))
	return strings.TrimLeft(strings.TrimSpace(text), "/ "), err // what is said is never a command
}

// microphoneProblem explains why it does not hear.
func microphoneProblem(err error) error {
	where := ""
	if runtime.GOOS == "windows" {
		where = tr(" In Windows, see Settings, Privacy & security, Microphone: desktop apps have to be allowed.", " No Windows, veja em Configurações, Privacidade e segurança, Microfone: os aplicativos da área de trabalho precisam estar permitidos.")
	}
	switch {
	case errors.Is(err, media.ErrMuted):
		return errors.New(tr("The microphone gives only silence. See if it is muted.", "O microfone só manda silêncio. Veja se ele não está mudo.") + where)
	case errors.Is(err, media.ErrMicrophoneRefused):
		return errors.New(tr("The system did not let me use the microphone.", "O sistema não me deixou usar o microfone.") + where)
	case errors.Is(err, media.ErrNoMicrophone):
		_, detail, _ := strings.Cut(err.Error(), media.ErrNoMicrophone.Error()+": ")
		if detail != "" {
			detail = " (" + printable(detail) + ")"
		}
		return errors.New(tr("I found no microphone on this computer.", "Não achei um microfone neste computador.") + detail)
	}
	return serviceProblem(err, tr("The service that understands speech", "O serviço que entende a fala"))
}

// startListening makes the conversation go by voice, until Esc or a long silence.
func (c *chatter) startListening(context.Context) error {
	if c.talk == nil {
		return errors.New(tr("the microphone works in the terminal", "o microfone funciona no terminal"))
	}
	var err error
	if c.microphone, err = newMicrophone(c.env); err != nil {
		return err
	}
	if c.microphone == nil {
		return errors.New(tr("Nobody was chosen to understand what you say. Run `jarvis setup microphone`.", "Falta escolher quem entende o que você fala. Rode `jarvis setup microfone`."))
	}
	c.setListening(true)
	return nil
}

func (c *chatter) setListening(on bool) {
	c.listening = on
	c.showStatus(0)
}

// heard is what the user says, while the conversation goes by voice. It is empty when the user prefers to
// type, and when the microphone was closed.
func (c *chatter) heard(ctx context.Context) (string, error) {
	const enough = 3 // sounds without words
	for sounds := 0; c.listening && !c.talk.wanted(); {
		text, err := c.hear(ctx)
		switch {
		case ctx.Err() != nil:
			return "", ctx.Err()
		case text != "":
			return text, nil
		case c.talk.wanted(): // the keyboard
			return "", nil
		case errors.Is(err, context.Canceled): // Esc
			c.setListening(false)
		case errors.Is(err, errQuiet):
			c.setListening(false)
			c.printf("\n%s\n", muted.Render(tr("  The microphone is closed. Tab opens it again.", "  Fechei o microfone. Tab abre de novo.")))
		case err != nil:
			c.setListening(false)
			c.space()
			c.problem(microphoneProblem(err))
		default:
			if sounds++; sounds == enough {
				c.setListening(false)
				c.printf("\n%s\n", muted.Render(tr("  I hear sounds, but no words. The microphone is closed; Tab opens it again.", "  Ouço sons, mas nenhuma palavra. Fechei o microfone; Tab abre de novo.")))
			}
		}
	}
	return "", nil
}

// errQuiet says that nobody spoke.
var errQuiet = errors.New("nobody spoke")

// hear waits for the end of what is being said aloud, and then for the user.
func (c *chatter) hear(ctx context.Context) (text string, err error) {
	if c.voice.speaking() {
		_ = c.talk.byVoice(ctx, nil, func(ctx context.Context) error {
			stop := context.AfterFunc(ctx, c.voice.silence)
			defer stop()
			c.busy(tr("Speaking", "Falando"))
			defer c.rest()
			c.voice.finish()
			return nil
		})
		if ctx.Err() != nil || c.talk.wanted() {
			return "", ctx.Err()
		}
	}
	var audio []byte
	enough := make(chan struct{})
	err = c.talk.byVoice(ctx, enough, func(ctx context.Context) error {
		audio, err = c.microphone.record(ctx, c.screen, enough)
		return err
	})
	if err != nil {
		return "", err
	}
	if audio == nil {
		return "", errQuiet
	}
	err = c.talk.during(ctx, func(ctx context.Context) error {
		c.busy(tr("Understanding", "Entendendo"))
		defer c.rest()
		text, err = c.microphone.understand(ctx, audio)
		return err
	})
	return text, err
}

func (w *wizard) microphoneNow() (string, bool) {
	provider := w.value(listenSetting)
	switch voice := w.value("JARVIS_SPEECH_PROVIDER"); {
	case provider == "off", provider == "" && voice != "elevenlabs":
		return "", false
	case provider == "openai":
		return vendorName(provider), true
	case voice == "elevenlabs" && w.value("JARVIS_LISTEN_API_KEY") == "":
		return tr("ElevenLabs, with the key of the voice", "ElevenLabs, com a chave da voz"), true
	}
	return "ElevenLabs", true
}

// testMicrophone neither records nor asks the service, which charges for it.
func (w *wizard) testMicrophone(context.Context) (string, error) {
	if err := media.FindMicrophone(); err != nil {
		return "", microphoneProblem(err)
	}
	if _, err := newMicrophone(environment{lookup: w.effective}); err != nil {
		return "", err
	}
	return tr("in the conversation, Tab opens it", "na conversa, Tab abre"), errUntested
}

// hearing picks who writes down what the user says, and tries it.
func (w *wizard) hearing(ctx context.Context) error {
	yes, err := w.yes(ctx, tr("Talk to it through the microphone? In the conversation you press Tab and speak.", "Falar com ele pelo microfone? Na conversa, você aperta Tab e fala."), true)
	if err != nil {
		return err
	}
	shared := w.set["JARVIS_SPEECH_PROVIDER"] == "elevenlabs" // one key does both
	before := w.set[listenSetting]
	if delete(w.set, listenSetting); !yes {
		if shared {
			w.set[listenSetting] = "off"
		}
		return nil
	}
	if err := media.FindMicrophone(); err != nil {
		w.failed(microphoneProblem(err))
	}
	w.options([]string{
		tr("ElevenLabs: understands well, and charges for the time that you speak. The audio goes to their service.", "ElevenLabs: entende bem, e cobra pelo tempo que você fala. O áudio vai para o serviço deles."),
		tr("Another service with the API of OpenAI, such as a Whisper that runs on this computer.", "Outro serviço com a API da OpenAI, como um Whisper que roda neste computador."),
	})
	def := "1"
	if before == "openai" {
		def = "2"
	}
	choice, err := w.choose(ctx, tr("Which one?", "Qual?"), def, "1", "2")
	if err != nil {
		return err
	}
	provider := map[string]string{"1": "elevenlabs", "2": "openai"}[choice]
	if choice != def {
		for _, name := range []string{"JARVIS_LISTEN_API_KEY", "JARVIS_LISTEN_BASE_URL", "JARVIS_LISTEN_MODEL"} {
			delete(w.set, name)
		}
	}
	for ask := true; ; {
		if ask {
			if err := w.hearingService(ctx, provider, shared); err != nil {
				return err
			}
		}
		good, refused, err := w.tryMicrophone(ctx, provider)
		if err != nil {
			return err
		}
		if good {
			w.set[listenSetting] = provider
			return nil
		}
		if again, err := w.yes(ctx, tr("Try again?", "Tentar de novo?"), true); err != nil || !again {
			return err
		}
		ask, shared = refused || provider == "openai", shared && !refused
	}
}

// hearingService asks for what the service needs.
func (w *wizard) hearingService(ctx context.Context, provider string, shared bool) error {
	if provider == "elevenlabs" {
		if shared && w.set["JARVIS_LISTEN_API_KEY"] == "" {
			w.say("%s", tr("It uses the key of the voice, which needs the permission Speech to Text.", "Ele usa a chave da voz, que precisa da permissão Speech to Text."))
			return nil
		}
		w.say("%s", tr("At https://elevenlabs.io, open \"MCP and API\" at the bottom of the menu and create a key that may use Speech to Text.", "Em https://elevenlabs.io, abra \"MCP and API\" no fim do menu e crie uma chave que possa usar Speech to Text."))
		return w.credential(ctx, "JARVIS_LISTEN_API_KEY", fmt.Sprintf(tr("Key of %s:", "Chave da %s:"), "ElevenLabs"))
	}
	for _, q := range [][3]string{
		{"JARVIS_LISTEN_BASE_URL", tr("Address of the service:", "Endereço do serviço:"), "http://localhost:8000/v1"},
		{"JARVIS_LISTEN_MODEL", tr("Model:", "Modelo:"), "whisper-1"},
	} {
		a, err := w.text(ctx, q[1], or(w.set[q[0]], q[2]))
		if err != nil {
			return err
		}
		w.set[q[0]] = a
	}
	return w.credential(ctx, "JARVIS_LISTEN_API_KEY", tr("Key (Enter if it needs none):", "Chave (Enter se não precisar):"))
}

// tryMicrophone writes down a sentence of the user. It also tells whether the key was refused.
func (w *wizard) tryMicrophone(ctx context.Context, provider string) (good, refused bool, err error) {
	m, err := newMicrophone(environment{lookup: func(name string) (string, bool) {
		if name == listenSetting {
			return provider, true
		}
		return w.lookup(name)
	}})
	if err != nil {
		w.failed(err)
		return false, true, nil
	}
	w.say("%s", tr("Say a sentence now.", "Fale uma frase agora."))
	audio, err := m.record(ctx, w.screen, nil)
	text := ""
	if err == nil && audio == nil {
		err = errors.New(tr("I heard nobody speak.", "Não ouvi ninguém falar."))
	} else if err == nil {
		w.busy(tr("understanding", "entendendo"))
		text, err = m.understand(ctx, audio)
		w.rest()
	}
	if ctx.Err() != nil {
		return false, false, ctx.Err()
	}
	if err != nil {
		w.failed(microphoneProblem(err))
		var e *llm.Error
		return false, errors.As(err, &e) && e.Kind == llm.ErrAuth, nil
	}
	w.say(tr("I heard: “%s”", "Ouvi: “%s”"), printable(text))
	good, err = w.yes(ctx, tr("Is that right?", "É isso?"), true)
	return good, false, err
}
