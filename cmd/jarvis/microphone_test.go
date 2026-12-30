package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/tools/media"
)

// speech is what a microphone gives while somebody says something: noise, a voice, and noise.
func speech(lasts time.Duration) []byte {
	var b []byte
	at := func(d time.Duration) int { return int(d.Seconds() * media.SampleRate) }
	for i := range at(lasts + 5*time.Second) {
		v := 0.001
		if i%2 == 0 {
			v = -v
		}
		if t := float64(i) / media.SampleRate; i > at(time.Second) && i < at(time.Second+lasts) {
			v += 0.3 * math.Sin(2*math.Pi*180*t) * math.Abs(math.Sin(2*math.Pi*2*t))
		}
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(math.MaxInt16*v)))
	}
	return b
}

// earOf answers with one text after the other.
type earOf []string

func (e *earOf) Transcribe(ctx context.Context, audio []byte, language string) (string, error) {
	if len(audio) < media.SampleRate || language != tr("en", "pt") || len(*e) == 0 {
		return "", errors.New("nothing was expected")
	}
	text := (*e)[0]
	*e = (*e)[1:]
	return text, ctx.Err()
}

func newListener(t *testing.T, ear media.Ear, sounds ...[]byte) *chatter {
	t.Helper()
	box := newTalk(t, true)
	return &chatter{console: &console{screen: box.screen}, api: &remote{}, settled: func() {}, listening: true, microphone: &microphone{ear, func(context.Context) (io.ReadCloser, error) {
		if len(sounds) == 0 {
			return nil, media.ErrMicrophoneRefused
		}
		sound := sounds[0]
		sounds = sounds[1:]
		return io.NopCloser(bytes.NewReader(sound)), nil
	}}}
}

func TestConversationByVoice(t *testing.T) {
	t.Parallel()
	c := newListener(t, &earOf{" What time is it? ", "", "/quit"}, speech(time.Second), speech(time.Second), speech(time.Second))
	for _, want := range []string{"What time is it?", "quit"} { // what is said is not a command
		if got, err := c.listen(t.Context()); got != want || err != nil || !c.listening {
			t.Fatalf("%q %v, want %q", got, err, want)
		}
	}
	c.talk.typed("typed\r")
	if got, err := c.listen(t.Context()); got != "typed" || err != nil {
		t.Errorf("%q %v", got, err)
	}
	if got, err := c.heard(t.Context()); got != "" || err != nil || c.listening { // it fails: the keyboard is left
		t.Errorf("a microphone that fails: %q %v, listening %v", got, err, c.listening)
	}
}

// endless is a room where nobody speaks.
type endless struct{ read chan struct{} }

func (e endless) Read(p []byte) (int, error) {
	time.Sleep(time.Millisecond)
	select {
	case e.read <- struct{}{}:
	default:
	}
	for i := range p {
		p[i] = byte(i % 3)
	}
	return len(p), nil
}
func (endless) Close() error { return nil }

func TestTheKeyboardWins(t *testing.T) {
	t.Parallel()
	room := endless{make(chan struct{}, 1)}
	c := newListener(t, &earOf{})
	c.microphone.open = func(context.Context) (io.ReadCloser, error) { return room, nil }
	listen := func(keys string) (string, error) {
		select {
		case <-room.read: // of the last time
		default:
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			<-room.read
			c.talk.typed(keys)
		}()
		text, err := c.heard(t.Context())
		<-done
		return text, err
	}
	if text, err := listen("h"); text != "" || err != nil || !c.listening || c.talk.edit.Text() != "h" {
		t.Errorf("typing: %q %v, listening %v, the box has %q", text, err, c.listening, c.talk.edit.Text())
	}
	c.talk.typed("i\r")
	if text, err := c.listen(t.Context()); text != "hi" || err != nil || !c.listening {
		t.Errorf("what was typed: %q %v, listening %v", text, err, c.listening)
	}
	if text, err := listen("\x1b"); text != "" || err != nil || c.listening {
		t.Errorf("Esc: %q %v, listening %v", text, err, c.listening)
	}
	c.listening = true
	if text, err := listen("\r"); text != "" || err != nil || c.listening { // before anything was said
		t.Errorf("Enter: %q %v, listening %v", text, err, c.listening)
	}
	c.listening = true
	if text, err := listen("\x04"); text != "" || err != nil {
		t.Errorf("leaving: %q %v", text, err)
	}
	if _, err := c.listen(t.Context()); !errors.Is(err, io.EOF) {
		t.Errorf("leaving: %v", err)
	}
}

func TestTabOpensTheMicrophone(t *testing.T) {
	t.Parallel()
	box := newTalk(t, true)
	if box.typed("\t"); len(box.queue) != 0 || strings.Contains(box.shown(), "tab") {
		t.Errorf("without a microphone: %q\n%s", box.queue, box.shown())
	}
	box.hears = true
	if !strings.Contains(box.shown(), "tab") {
		t.Errorf("nothing tells about the key:\n%s", box.shown())
	}
	box.typed("x\t\x7f\t\t") // not while something is typed, and only once
	if len(box.queue) != 1 || !slices.Contains(listenWords, box.queue[0]) {
		t.Errorf("%q", box.queue)
	}
}

func TestSpeechIsHeardBeforeTheMicrophoneOpens(t *testing.T) {
	t.Parallel()
	var order []string
	c := newListener(t, &earOf{"next"}, speech(time.Second))
	open := c.microphone.open
	c.microphone.open = func(ctx context.Context) (io.ReadCloser, error) {
		order = append(order, "opened")
		return open(ctx)
	}
	c.voice = &aloud{voice: loud{}, play: func(context.Context, []byte) error {
		time.Sleep(50 * time.Millisecond)
		order = append(order, "played")
		return nil
	}}
	c.voice.say(t.Context(), "", "An answer.")
	if text, err := c.heard(t.Context()); text != "next" || err != nil || !slices.Equal(order, []string{"played", "opened"}) {
		t.Errorf("%q %v %q", text, err, order)
	}
}

type loud struct{}

func (loud) Speak(context.Context, string, string) ([]byte, error) { return []byte("sound"), nil }
func (loud) Formats() []string                                     { return []string{"wav"} }

// The setup tries the microphone with the service, asks for another key when the one of the voice may not do it,
// and forgets everything when the user says no.
func TestSetupOfTheMicrophone(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the program that records is replaced only on Linux")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "speech"), speech(time.Second), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "parec"), []byte("#!/bin/sh\n/bin/cat "+filepath.Join(bin, "speech")+"\n"), 0o700); err != nil { //nolint:gosec // a program
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _, err := r.FormFile("file")
		switch {
		case r.URL.Path == "/v1/speech-to-text" && r.Header.Get("Xi-Api-Key") == "speaks":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":{"status":"missing_permissions","message":"no permission for this"}}`))
		case r.URL.Path == "/v1/speech-to-text" && r.Header.Get("Xi-Api-Key") == "hears" && r.FormValue("model_id") == "scribe_v3" && err == nil,
			r.URL.Path == "/own/audio/transcriptions" && r.Header.Get("Authorization") == "" && r.FormValue("model") == "small" && err == nil:
			_, _ = w.Write([]byte(`{"text":"Good morning, Jarvis."}`))
		default:
			t.Errorf("%s %v %v", r.URL, r.Form, err)
		}
	}))
	defer srv.Close()
	run := func(set map[string]string, address string, answers ...string) (map[string]string, string) {
		t.Helper()
		var out bytes.Buffer
		env := environment{in: strings.NewReader(strings.Join(answers, "\n") + "\n"), out: &out, settings: &settings{env: func(name string) (string, bool) {
			if name != "JARVIS_SPEECH_BASE_URL" {
				return "", false
			}
			return address, address != ""
		}}}
		w := &wizard{env: env, console: newConsole(env), set: set}
		if err := w.hearing(t.Context()); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		return w.set, out.String()
	}
	voice := map[string]string{"JARVIS_SPEECH_PROVIDER": "elevenlabs", "JARVIS_SPEECH_API_KEY": "speaks", "JARVIS_SPEECH_VOICE": "v"}
	set, out := run(voice, srv.URL, "y", "1", "y", "hears", "y")
	if set[listenSetting] != "elevenlabs" || set["JARVIS_LISTEN_API_KEY"] != "hears" || !strings.Contains(out, "no permission for this") || !strings.Contains(out, "Good morning, Jarvis.") {
		t.Errorf("%v\n%s", set, out)
	}
	if set, out = run(set, "", "n"); set[listenSetting] != "off" {
		t.Errorf("%v\n%s", set, out)
	}
	if m, err := newMicrophone(environment{lookup: func(name string) (string, bool) { v, ok := set[name]; return v, ok }}); m != nil || err != nil {
		t.Errorf("it still hears: %v %v", m, err)
	}
	if set, out = run(map[string]string{}, "", "y", "2", srv.URL+"/own", "small", "", "y"); set[listenSetting] != "openai" || set["JARVIS_LISTEN_MODEL"] != "small" {
		t.Errorf("%v\n%s", set, out)
	}
	if set, out = run(set, "", "n"); set[listenSetting] != "" {
		t.Errorf("%v\n%s", set, out)
	}
}
