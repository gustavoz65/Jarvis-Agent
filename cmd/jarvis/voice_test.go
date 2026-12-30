package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWhatIsRead(t *testing.T) {
	answer := "## Pronto\n\nLiguei a **luz** da `sala` às 19h30. 😄 Veja [o guia](https://a.test/x) ou https://docs.test/abc?d=1.\n\n" +
		"```go\nfunc main() {}\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n- Primeiro item\n- snake_case fica\n\n---\nFim"
	got := strings.Join(parts(spoken(answer)), "\n")
	want := "Pronto. Liguei a luz da sala às 19h30. Veja o guia ou docs.test.\nPrimeiro item. snake_case fica. Fim."
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	long := parts(strings.Repeat("palavra ", 200))
	if len(long) < 4 || len(long[0]) > partTo+20 {
		t.Errorf("a long text has %d parts, the first with %d letters", len(long), len(long[0]))
	}
	if p := parts(spoken("```\ncode\n```\n...")); len(p) != 0 {
		t.Errorf("nothing to read, but got %q", p)
	}
}

type echo struct{ err error }

func (echo) Formats() []string { return []string{"wav"} }
func (e echo) Speak(_ context.Context, text, _ string) ([]byte, error) {
	return []byte(text), e.err
}

func TestSpeakingGoesOnUntilSomebodyTalks(t *testing.T) {
	var heard []string
	release := make(chan struct{}, 10)
	a := &aloud{voice: echo{}, play: func(ctx context.Context, audio []byte) error {
		select {
		case <-release:
			heard = append(heard, string(audio))
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	turn, end := context.WithCancel(t.Context())
	a.say(turn, "", "One.")
	a.say(turn, "", "Two.")
	end() // the turn is over, and the voice goes on
	release <- struct{}{}
	release <- struct{}{}
	a.finish()
	if !slices.Equal(heard, []string{"One.", "Two."}) || a.problem() != nil {
		t.Errorf("heard %q", heard)
	}
	a.say(t.Context(), "", "Three.")
	a.say(t.Context(), "", "Four.")
	quiet := time.AfterFunc(5*time.Second, func() { panic("hush does not end what is being said") })
	a.hush()
	quiet.Stop()
	a.hush()
	if len(heard) != 2 || a.problem() != nil {
		t.Errorf("after hush: %q", heard)
	}

	a.voice = echo{errors.New("no voice")}
	a.say(t.Context(), "", "Five.")
	a.say(t.Context(), "", "Six.")
	a.finish()
	if err := a.problem(); err == nil || a.problem() != nil {
		t.Errorf("the problem is told once: %v", err)
	}
	var off *aloud
	off.say(t.Context(), "", "x")
	off.finish()
	off.hush()
}

// Of a long answer only a summary is said, or its beginning when there is no summary. A short one is said whole.
func TestLongAnswersAreShort(t *testing.T) {
	long := strings.Repeat("Uma frase com algum tamanho, que explica mais um pouco do assunto. ", 12)
	table := "Aqui estão:\n\n| cidade | graus |\n|---|---|\n| Cuiabá | 38 |\n"
	asked := 0
	brief := func(answer string, err error) func(context.Context, string, string) (string, error) {
		return func(_ context.Context, question, given string) (string, error) {
			if asked++; question != "what?" || given != long && given != table {
				t.Errorf("it was asked to shorten %q of %q", given, question)
			}
			return answer, err
		}
	}
	whole := parts(spoken(long))
	secret := "A chave é nvapi-" + strings.Repeat("aB3", 20) + "."
	for name, c := range map[string]struct {
		brief  func(context.Context, string, string) (string, error)
		answer string
		want   []string
		asked  int
	}{
		"short":             {brief("no", nil), "São 22 graus.", []string{"São 22 graus."}, 0},
		"long":              {brief("**Deu certo**, com 3 avisos.", nil), long, []string{"Deu certo, com 3 avisos."}, 1},
		"a table":           {brief("Em Cuiabá faz 38 graus.", nil), table, []string{"Em Cuiabá faz 38 graus."}, 1},
		"no summary":        {brief("", errors.New("no model")), long, whole[:5], 1},
		"an empty one":      {brief("```\nx\n```", nil), long, whole[:5], 1},
		"one that is long":  {brief(long, nil), long, whole[:5], 1},
		"all of it":         {nil, long, whole, 0},
		"a secret in there": {brief(secret, nil), long, []string{}, 1},
	} {
		asked = 0
		a := &aloud{brief: c.brief}
		if got := a.script(t.Context(), utterance{"what?", c.answer}); !slices.Equal(got, c.want) || asked != c.asked {
			t.Errorf("%s: it says %q after asking %d times", name, got, asked)
		}
	}
}

// A formula is said as it reads, not as LaTeX.
func TestSpokenFormula(t *testing.T) {
	if got := spoken(`A derivada $\frac{\partial f}{\partial x}$ mede.`); got != "A derivada ∂f/∂x mede." {
		t.Errorf("spoken = %q", got)
	}
}
