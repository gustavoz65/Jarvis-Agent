package screen

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// table is a screen without a machine: one window, whatever is asked.
type table struct {
	window Window
	id     int64
	did    []Action
}

func (d *table) Look(_ context.Context, s Search) (View, error) {
	d.id++
	return View{ID: d.id, Windows: []Window{d.window}, Window: &d.window, Elements: []Element{
		{Role: "field", Name: "Title", Value: "Trip"}, {Role: "button", Name: "Send", States: []string{"disabled"}}}}, nil
}
func (d *table) Picture(context.Context, int64) ([]byte, error) { return []byte("png"), nil }
func (d *table) Act(_ context.Context, a Action) (Window, error) {
	d.did = append(d.did, a)
	return d.window, nil
}
func (d *table) Open(_ context.Context, name string) (string, error) { return name, nil }

type eyes struct{ private bool }

func (e eyes) Look(_ context.Context, p []byte, q string) (string, error) {
	return string(p) + " " + q, nil
}
func (e eyes) Private() bool { return e.private }

func called(session uuid.UUID, args string) tools.Call {
	return tools.Call{Args: json.RawMessage(args), Principal: permissions.Principal{SessionID: session}}
}

func TestTheUserReadsWhatWillHappen(t *testing.T) {
	d := &table{window: Window{Title: "New message", App: "mail", Front: true}}
	s := &Screen{Desktop: d}
	l, a, session := &look{s}, &act{s}, uuid.New()
	run := func(args string) (string, error) {
		r, err := a.Execute(t.Context(), called(session, args))
		return r.Text, err
	}
	var f *tools.Failure
	if _, err := run(`{"action":"click","element":1}`); !errors.As(err, &f) || f.Kind != tools.KindConflict || len(d.did) > 0 {
		t.Errorf("without looking: %v", err)
	}
	r, err := l.Execute(t.Context(), called(session, `{}`))
	if err != nil || !strings.Contains(r.Text, `1. field "Title" = "Trip"`) || !strings.Contains(r.Text, `2. button "Send" (disabled)`) || !strings.Contains(r.Text, `"New message" (mail), in front`) {
		t.Fatalf("look: %v %s", err, r.Text)
	}
	for _, c := range []struct {
		app, args string
		verdict   permissions.Verdict
		reason    string
		rule      string
	}{
		{"mail", `{"action":"click","element":2}`, "", `click on button "Send" in "New message" (mail)`, "mail"},
		{"mail", `{"action":"type","element":1,"text":"hi"}`, "", `type the text on field "Title" in "New message" (mail)`, "mail"},
		{"mail", `{"action":"press","keys":"ctrl+enter"}`, "", `press ctrl+enter in "New message" (mail)`, "mail"},
		{"mail", `{"action":"press","keys":"win+r"}`, permissions.Ask, `press win+r in`, "mail"},
		{"mail", `{"action":"press","keys":"alt+tab"}`, permissions.Ask, `press alt+tab in`, "mail"},
		{"mail", `{"action":"press","keys":"volume_up","times":3}`, "", "press volume_up", "volume and music"},
		{"mail", `{"action":"type","text":"ghp_` + strings.Repeat("a1B2", 9) + `"}`, permissions.Deny, "credential", "mail"},
		{"windowsterminal", `{"action":"type","text":"dir"}`, permissions.Ask, "type the text", "windowsterminal"},
		{"explorer", `{"action":"double_click","element":1}`, permissions.Ask, "double click", "explorer"},
		{"windowsterminal", `{"action":"show"}`, "", "show", "windowsterminal"},
	} {
		d.window.App = c.app
		got := a.Assess(t.Context(), called(session, c.args))
		if got.Verdict != c.verdict || got.ReadOnly || !strings.Contains(got.Reason, c.reason) || a.Narrow(called(session, c.args)) != c.rule {
			t.Errorf("%s in %s: %+v, rule %q", c.args, c.app, got, a.Narrow(called(session, c.args)))
		}
	}
	d.window.App = "mail"
	if text, err := run(`{"action":"type","element":1,"text":"hi","clear":true}`); err != nil || !strings.Contains(text, `"New message" (mail)`) {
		t.Errorf("typed: %v %s", err, text)
	}
	if want := (Action{View: 1, Element: 1, Kind: "type", Text: "hi", Clear: true, Times: 1}); len(d.did) != 1 || d.did[0].View != want.View || d.did[0].Element != want.Element || d.did[0].Text != want.Text || !d.did[0].Clear {
		t.Errorf("did %+v", d.did)
	}
	for args, kind := range map[string]string{`{"action":"click"}`: tools.KindInvalidArguments, `{"action":"click","element":3}`: tools.KindNotFound, `{"action":"type"}`: tools.KindInvalidArguments,
		`{"action":"press","keys":"hello"}`: tools.KindInvalidArguments} {
		if _, err := run(args); !errors.As(err, &f) || f.Kind != kind {
			t.Errorf("%s: %v", args, err)
		}
	}
	if _, err := a.Execute(t.Context(), called(uuid.New(), `{"action":"click","element":1}`)); err == nil {
		t.Error("a conversation uses the look of another")
	}
	d.window.App = "keepass"
	if _, err := run(`{"action":"click","element":1}`); !errors.As(err, &f) || f.Kind != tools.KindDenied {
		t.Errorf("a program with passwords: %v", err)
	}
}

func TestPicturesOfTheScreenAsk(t *testing.T) {
	question := called(uuid.New(), `{"question":"which color?"}`)
	l := &look{&Screen{Desktop: &table{window: Window{Title: "x", App: "paint"}}}}
	if _, err := l.Execute(t.Context(), question); err == nil {
		t.Error("nobody can look at the picture")
	}
	l.s.Eyes = eyes{}
	if r, err := l.Execute(t.Context(), question); err != nil || !strings.Contains(r.Text, "In the picture: png which color?") || l.Assess(t.Context(), question).Verdict != "" {
		t.Errorf("a picture that stays here: %v %s", err, r.Text)
	}
	l.s.Eyes = eyes{private: true}
	if l.Assess(t.Context(), question).Verdict != permissions.Ask || l.Assess(t.Context(), called(uuid.New(), `{}`)).Verdict != "" {
		t.Error("a picture that leaves the machine does not ask, or the names of the elements do")
	}
}

func TestKeys(t *testing.T) {
	for keys, want := range map[string][]uint16{"enter": {keyEnter}, "Ctrl + S": {keyControl, 'S'}, "ctrl+shift+f5": {keyControl, keyShift, 0x74}, "alt+f4": {keyAlt, 0x73}, "7": {'7'}, "win": {keyWin}, "F12": {0x7b}} {
		if got, global, err := parseKeys(keys); err != nil || global || !slices.Equal(got, want) {
			t.Errorf("%s: %x %v %v", keys, got, global, err)
		}
	}
	for _, bad := range []string{"", "hello", "a+b", "ctrl+", "f25", "f1x", "enter+ctrl", "ctrl+ctrl"} {
		if got, _, err := parseKeys(bad); err == nil {
			t.Errorf("%q is %x", bad, got)
		}
	}
	if _, global, err := parseKeys("play_pause"); err != nil || !global {
		t.Errorf("play_pause: %v %v", global, err)
	}
}

func TestChooseAProgram(t *testing.T) {
	all := []string{"Calculator", "Google Chrome", "Google Drive", "Paint", "Paint 3D"}
	for wanted, want := range map[string]int{"calculator": 0, "chrome": 1, "paint": 3, "paint 3d": 4} {
		if got, err := choose(all, wanted); err != nil || got != want {
			t.Errorf("%s: %d %v", wanted, got, err)
		}
	}
	if _, err := choose(all, "google"); err == nil || !strings.Contains(err.Error(), "Google Chrome, Google Drive") {
		t.Errorf("two programs: %v", err)
	}
	if _, err := choose(all, "photoshop"); err == nil {
		t.Error("a program that is not there")
	}
}
