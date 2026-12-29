// Package screen lets the agent see and use the programs on the screen of the machine it runs on. It
// reads the names of buttons and fields the way screen readers do, so the model does not need to see.
package screen

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/security"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// Window is a window of a program.
type Window struct {
	Title     string
	App       string // name of the program, in small letters and without extension
	Front     bool
	Minimized bool
}

// Element is something in a window that has a name or can be used.
type Element struct {
	Role   string
	Name   string
	Value  string
	States []string // such as disabled or checked
}

// View is what a look found. Its elements are numbered from 1.
type View struct {
	ID       int64
	Windows  []Window
	Window   *Window // the one that the elements are of
	Elements []Element
	Cut      bool // there were more elements
}

// Search says what to look at.
type Search struct {
	Window string   // part of a title, or a program; empty for the window in front
	Find   string   // only elements with this text
	Skip   []string // programs that are not meant when Window is empty
	Refuse []string // programs that are never looked at
}

// Action is something to do in the window of a view.
type Action struct {
	View    int64
	Element int // 0 for the window
	Kind    string
	Text    string
	Clear   bool
	Keys    []uint16
	Times   int
	Global  bool // the keys are for the machine and not for a window
}

// Desktop is the screen of a machine.
type Desktop interface {
	Look(ctx context.Context, s Search) (View, error)
	// Picture is a PNG of the window of a view, also when others cover it.
	Picture(ctx context.Context, view int64) ([]byte, error)
	// Act does something and returns the window that is in front afterwards.
	Act(ctx context.Context, a Action) (Window, error)
	// Open starts an installed program and returns its full name.
	Open(ctx context.Context, name string) (string, error)
}

// Eyes answers questions about pictures.
type Eyes interface {
	Look(ctx context.Context, picture []byte, question string) (string, error)
	Private() bool // pictures leave this machine, so the user decides
}

// Screen has the tools. Eyes is nil when no model looks at pictures.
type Screen struct {
	Desktop Desktop
	Eyes    Eyes

	mu    sync.Mutex
	views map[uuid.UUID]View // the last one of each conversation
}

// Tools returns the tools of this package.
func (s *Screen) Tools() []tools.Tool { return []tools.Tool{&look{s}, &act{s}, &open{s}} }

// Programs that hold passwords are neither read nor used.
var private = []string{"1password", "bitwarden", "consent", "credentialuibroker", "dashlane", "enpass", "keepass", "keepassxc", "lastpass", "logonui", "protonpass"}

// In these programs, text can become a command, so no rule of the user spares a question.
var shells = []string{"alacritty", "bash", "cmd", "conhost", "explorer", "hyper", "mintty", "openconsole", "powershell", "powershell_ise", "putty", "pwsh", "regedit",
	"searchhost", "shellexperiencehost", "startmenuexperiencehost", "taskmgr", "wezterm-gui", "windowsterminal", "wsl", "wslhost"}

// terminals are where the conversation itself may be.
var terminals = []string{"alacritty", "cmd", "conhost", "hyper", "mintty", "openconsole", "powershell", "pwsh", "wezterm-gui", "windowsterminal"}

func (s *Screen) last(c tools.Call) (View, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.views[c.Principal.SessionID]
	return v, ok && v.Window != nil
}

func definition(id string, effect permissions.Effect, description, parameters string) tools.Definition {
	return tools.Definition{ID: id, Effect: effect, Location: tools.Local, Untrusted: true, Timeout: 2 * time.Minute,
		Permissions: []string{permissions.ScreenControl}, Description: description, Parameters: parameters}
}

type look struct{ s *Screen }

func (*look) Definition() tools.Definition {
	return definition("screen.look", permissions.Read,
		"See what is on the screen of the user's computer: the open windows, and the numbered elements of one of them, to use with screen_act. For websites prefer the browser tools, and for files the file tools.",
		`{"type":"object","additionalProperties":false,"properties":{
			"window":{"type":"string","description":"Part of the title, or the program. Empty takes the window in front"},
			"find":{"type":"string","description":"Only list elements with this text"},
			"question":{"type":"string","maxLength":4000,"description":"Also take a picture of the window and answer this about it. Only for what the elements do not say"}}}`)
}

type lookArgs struct{ Window, Find, Question string }

// Assess implements tools.Assessor.
func (l *look) Assess(_ context.Context, c tools.Call) tools.Assessment {
	var a lookArgs
	_ = c.Bind(&a) // validated before
	if a.Question != "" && l.s.Eyes != nil && l.s.Eyes.Private() {
		return tools.Assessment{Verdict: permissions.Ask, Reason: "a picture of the window is sent as it is to the service of the model"}
	}
	return tools.Assessment{}
}

func (l *look) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	var a lookArgs
	if err := c.Bind(&a); err != nil {
		return tools.Result{}, err
	}
	if a.Question != "" && l.s.Eyes == nil {
		return tools.Result{}, tools.Failf(tools.KindUnavailable, "no model that looks at pictures is configured. Look without a question, or tell the user about `jarvis setup`")
	}
	v, err := l.s.Desktop.Look(ctx, Search{Window: a.Window, Find: a.Find, Skip: terminals, Refuse: private})
	if err != nil {
		return tools.Result{}, err
	}
	l.s.mu.Lock()
	if l.s.views == nil || len(l.s.views) > 100 { // old conversations
		l.s.views = map[uuid.UUID]View{}
	}
	l.s.views[c.Principal.SessionID] = v
	l.s.mu.Unlock()
	text := v.String()
	if a.Question != "" && v.Window != nil {
		picture, err := l.s.Desktop.Picture(ctx, v.ID)
		if err != nil {
			return tools.Result{}, err
		}
		answer, err := l.s.Eyes.Look(ctx, picture, a.Question)
		if err != nil {
			return tools.Result{}, err
		}
		text += "\nIn the picture: " + answer
	}
	return tools.Text(text), nil
}

// String is what the model reads.
func (v View) String() string {
	if len(v.Windows) == 0 {
		return "No window is open."
	}
	var b strings.Builder
	b.WriteString("Windows, from front to back:\n")
	for _, w := range v.Windows {
		fmt.Fprintf(&b, "- %s", w)
		if w.Front {
			b.WriteString(", in front")
		}
		if w.Minimized {
			b.WriteString(", minimized")
		}
		b.WriteString("\n")
	}
	if v.Window == nil {
		return b.String()
	}
	fmt.Fprintf(&b, "Elements of %s:\n", v.Window)
	for i, e := range v.Elements {
		fmt.Fprintf(&b, "%d. %s", i+1, e)
		if e.Value != "" && e.Value != e.Name {
			fmt.Fprintf(&b, " = %q", e.Value)
		}
		if len(e.States) > 0 {
			fmt.Fprintf(&b, " (%s)", strings.Join(e.States, ", "))
		}
		b.WriteString("\n")
	}
	switch {
	case v.Cut:
		b.WriteString("There are more. Use find to see others.\n")
	case v.Window.Minimized:
		b.WriteString("It is minimized. Bring it up with the action show, and look again.\n")
	case len(v.Elements) == 0:
		b.WriteString("None. It may still be opening, or not tell what it shows.\n")
	}
	return b.String()
}

func (w Window) String() string { return fmt.Sprintf("%q (%s)", w.Title, w.App) }

func (e Element) String() string { return strings.TrimSpace(fmt.Sprintf("%s %q", e.Role, e.Name)) }

type act struct{ s *Screen }

func (*act) Definition() tools.Definition {
	return definition("screen.act", permissions.Write,
		"Do one thing in the window of the last screen_look, then look again to see what happened. type writes text, where a line break presses Enter. press sends keys, such as enter, ctrl+s or alt+f4; volume_up, volume_down, volume_mute, play_pause, next_track and previous_track work without looking first.",
		`{"type":"object","additionalProperties":false,"required":["action"],"properties":{
			"action":{"type":"string","enum":["click","double_click","right_click","type","press","scroll_up","scroll_down","show"],"description":"show brings the window to the front"},
			"element":{"type":"integer","minimum":1,"description":"Number in the last look. Clicks need one; without it, type and press go to where the cursor is"},
			"text":{"type":"string","maxLength":5000,"description":"What to type"},
			"clear":{"type":"boolean","description":"When typing, replace what is in the field"},
			"keys":{"type":"string","maxLength":60,"description":"What to press"},
			"times":{"type":"integer","minimum":1,"maximum":50,"description":"How often to press, or how far to scroll"}}}`)
}

type actArgs struct {
	Action  string
	Element int
	Text    string
	Clear   bool
	Keys    string
	Times   int
}

// plan turns a call into an action. The error says what is wrong with the call.
func (t *act) plan(c tools.Call) (a actArgs, do Action, v View, err error) {
	_ = c.Bind(&a) // validated before
	do = Action{Element: a.Element, Kind: a.Action, Text: a.Text, Clear: a.Clear, Times: max(a.Times, 1)}
	bad := func(format string, args ...any) error {
		return tools.Failf(tools.KindInvalidArguments, format, args...)
	}
	switch {
	case a.Action == "press":
		if do.Keys, do.Global, err = parseKeys(a.Keys); err != nil {
			return a, do, v, bad("%v", err)
		}
		if do.Global {
			return a, do, v, nil
		}
	case a.Action == "type" && a.Text == "" && !a.Clear:
		return a, do, v, bad("there is no text to type")
	case strings.HasSuffix(a.Action, "click") && a.Element == 0:
		return a, do, v, bad("say which element to click")
	}
	v, ok := t.s.last(c)
	switch {
	case !ok:
		return a, do, v, tools.Failf(tools.KindConflict, "look at the window first, with screen_look")
	case a.Element > len(v.Elements):
		return a, do, v, tools.Failf(tools.KindNotFound, "the last look has %d elements", len(v.Elements))
	case slices.Contains(private, v.Window.App):
		return a, do, v, tools.Failf(tools.KindDenied, "programs with passwords are left alone")
	}
	do.View = v.ID
	return a, do, v, nil
}

// Narrow implements tools.Narrower: a rule can be for one program.
func (t *act) Narrow(c tools.Call) string {
	_, do, v, err := t.plan(c)
	switch {
	case err != nil:
		return ""
	case do.Global:
		return "volume and music"
	}
	return v.Window.App
}

// Assess implements tools.Assessor. The user reads what the numbers of the call mean.
func (t *act) Assess(_ context.Context, c tools.Call) tools.Assessment {
	a, do, v, err := t.plan(c)
	if err != nil {
		return tools.Assessment{ReadOnly: true} // it will be refused, so there is nothing to approve
	}
	if do.Global {
		return tools.Assessment{Reason: "press " + a.Keys}
	}
	if security.HasSecret(a.Text) {
		return tools.Assessment{Verdict: permissions.Deny, Reason: "the text seems to be a credential"}
	}
	what := strings.ReplaceAll(a.Action, "_", " ")
	switch a.Action {
	case "type":
		what = "type the text"
	case "press":
		what = "press " + a.Keys
	}
	if a.Element > 0 {
		what += fmt.Sprintf(" on %s", v.Elements[a.Element-1])
	}
	r := tools.Assessment{Reason: fmt.Sprintf("%s in %s", what, v.Window)}
	if a.Action != "show" && slices.Contains(shells, v.Window.App) || leaves(do.Keys) {
		r.Verdict = permissions.Ask // it can start any program
	}
	return r
}

func (t *act) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	_, do, _, err := t.plan(c)
	if err != nil {
		return tools.Result{}, err
	}
	front, err := t.s.Desktop.Act(ctx, do)
	if err != nil {
		return tools.Result{}, err
	}
	if do.Global {
		return tools.Text("Pressed."), nil
	}
	return tools.Text(fmt.Sprintf("Sent. In front now: %s. Look again to see what it did.", front)), nil
}

type open struct{ s *Screen }

func (*open) Definition() tools.Definition {
	d := definition("screen.open", permissions.Write, "Start a program installed on the user's computer, by its name in the start menu, such as Spotify or Calculator.",
		`{"type":"object","additionalProperties":false,"required":["program"],"properties":{"program":{"type":"string","minLength":1,"maxLength":200}}}`)
	d.Untrusted = false
	return d
}

func (*open) program(c tools.Call) string {
	var a struct{ Program string }
	_ = c.Bind(&a) // validated before
	return strings.ToLower(strings.Join(strings.Fields(a.Program), " "))
}

// Narrow implements tools.Narrower.
func (o *open) Narrow(c tools.Call) string { return o.program(c) }

func (o *open) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	name, err := o.s.Desktop.Open(ctx, o.program(c))
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text(name + " is starting. Look at the screen to see when it is open."), nil
}

// choose finds a program by name. Close matches are listed, not guessed.
func choose(names []string, wanted string) (int, error) {
	var close []string
	found := -1
	for i, name := range names {
		if strings.EqualFold(name, wanted) {
			return i, nil
		}
		if strings.Contains(strings.ToLower(name), wanted) {
			close, found = append(close, name), i
		}
	}
	switch {
	case len(close) == 1:
		return found, nil
	case len(close) == 0:
		return 0, tools.Failf(tools.KindNotFound, "no installed program is called %q", wanted)
	}
	return 0, tools.Failf(tools.KindNotFound, "several programs match %q: %s", wanted, strings.Join(close[:min(len(close), 20)], ", "))
}
