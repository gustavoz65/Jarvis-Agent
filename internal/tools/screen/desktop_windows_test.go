package screen

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The tests share the one screen, so they do not run in parallel.

func screenOf(t *testing.T) Desktop {
	t.Helper()
	d, err := NewDesktop()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func start(t *testing.T, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
}

// wait looks until a window has what a test needs.
func wait(t *testing.T, d Desktop, s Search, what string, ok func(View) bool) View {
	t.Helper()
	var v View
	var err error
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if v, err = d.Look(t.Context(), s); err == nil && v.Window != nil && ok(v) {
			return v
		}
	}
	t.Fatalf("no %s: %v\n%s", what, err, v)
	return v
}

// number returns the position of an element, as the model names it.
func number(t *testing.T, v View, role, name string) int {
	t.Helper()
	i := slices.IndexFunc(v.Elements, func(e Element) bool { return e.Role == role && strings.HasPrefix(e.Name, name) })
	if i < 0 {
		t.Fatalf("no %s %q in\n%s", role, name, v)
	}
	return i + 1
}

func do(t *testing.T, d Desktop, a Action) Window {
	t.Helper()
	w, err := d.Act(t.Context(), a)
	if err != nil {
		t.Fatalf("%s: %v", a.Kind, err)
	}
	return w
}

func TestNotepad(t *testing.T) {
	d := screenOf(t)
	file := filepath.Join(t.TempDir(), "shopping list.txt")
	if err := os.WriteFile(file, []byte("milk"), 0o600); err != nil {
		t.Fatal(err)
	}
	start(t, "notepad.exe", file)
	search := Search{Window: "shopping list"}
	v := wait(t, d, search, "text", func(v View) bool { return strings.Contains(v.String(), "milk") })
	t.Logf("\n%s", v)
	if v.Window.App != "notepad" {
		t.Errorf("the program is %q", v.Window.App)
	}
	i := slices.IndexFunc(v.Elements, func(e Element) bool { return e.Value == "milk" }) + 1
	do(t, d, Action{View: v.ID, Kind: "type", Element: i, Clear: true, Text: "café\n12 ovos 🥚", Times: 1})
	if w := do(t, d, Action{View: v.ID, Kind: "press", Keys: []uint16{keyControl, 'S'}, Times: 1}); w.App != "notepad" || !w.Front {
		t.Errorf("in front: %+v", w)
	}
	var b []byte
	for range 50 {
		if b, _ = os.ReadFile(file); bytes.Contains(b, []byte("ovos")) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got := strings.ReplaceAll(strings.TrimPrefix(string(b), "\ufeff"), "\r\n", "\n"); got != "café\n12 ovos 🥚" {
		t.Errorf("the file has %q", got)
	}
	raw, err := d.Picture(t.Context(), v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if out := os.Getenv("JARVIS_TEST_PICTURE"); out != "" {
		_ = os.WriteFile(out, raw, 0o600)
	}
	if p, err := png.Decode(bytes.NewReader(raw)); err != nil || p.Bounds().Dx() < 100 || blank(p.(*image.RGBA)) {
		t.Errorf("the picture shows nothing: %v", err)
	}
	if _, err := d.Act(t.Context(), Action{View: v.ID - 1, Kind: "type", Text: "x"}); err == nil {
		t.Error("an old look can still be used")
	}
	if _, err := d.Look(t.Context(), Search{Window: "notepad", Refuse: []string{"notepad"}}); err == nil {
		t.Error("a program that is refused was read")
	}
	if v, err := d.Look(t.Context(), Search{Skip: []string{"notepad"}}); err != nil || v.Window != nil && v.Window.App == "notepad" {
		t.Errorf("a program that is not meant was read: %v %v", v.Window, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.Look(ctx, search); err == nil {
		t.Error("it goes on after the end")
	}
}

func TestAWindowWithEverything(t *testing.T) {
	d := screenOf(t)
	log := filepath.Join(t.TempDir(), "log.txt")
	start(t, "powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", `testdata\form.ps1`, "-Log", log)
	happened := func(what string) {
		t.Helper()
		var b []byte
		for range 50 {
			if b, _ = os.ReadFile(log); strings.Contains(string(b), what) {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Errorf("%q did not happen: %s", what, b)
	}
	form := Search{Window: "order of ana"}
	see := func() View {
		t.Helper()
		return wait(t, d, form, "form", func(v View) bool { return strings.Contains(v.String(), "Paper") })
	}
	v := see()
	t.Logf("\n%s", v)
	at := func(role, name string) Element { t.Helper(); return v.Elements[number(t, v, role, name)-1] }
	if e := at("field", "City"); e.Value != "Lisboa" {
		t.Errorf("the field: %+v", e)
	}
	if strings.Contains(v.String(), "correct horse") || !slices.Contains(at("field", "Secret word").States, "password") {
		t.Error("a password was read")
	}
	if !slices.Contains(at("checkbox", "Fast").States, "off") || !slices.Contains(at("button", "Later").States, "disabled") {
		t.Error("the states are missing")
	}
	if _, err := d.Act(t.Context(), Action{View: v.ID, Kind: "click", Element: number(t, v, "button", "Later")}); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("a disabled button: %v", err)
	}
	do(t, d, Action{View: v.ID, Kind: "click", Element: number(t, v, "checkbox", "Fast")})
	do(t, d, Action{View: v.ID, Kind: "type", Element: number(t, v, "field", "City"), Clear: true, Text: "São Luís"})
	w := do(t, d, Action{View: v.ID, Kind: "click", Element: number(t, v, "button", "Save")})
	happened("saved São Luís True")
	if w.Title != "Done" {
		t.Errorf("in front after saving: %s", w)
	}
	dialog := wait(t, d, Search{Window: "done"}, "message", func(v View) bool { return strings.Contains(v.String(), "All is saved") })
	do(t, d, Action{View: dialog.ID, Kind: "click", Element: number(t, dialog, "button", "OK")})
	happened("closed the message")

	v = see()
	if !slices.Contains(at("checkbox", "Fast").States, "on") {
		t.Error("the checkbox is still off")
	}
	paper := number(t, v, "text", "Paper")
	do(t, d, Action{View: v.ID, Kind: "double_click", Element: paper, Times: 1})
	happened("double")
	do(t, d, Action{View: v.ID, Kind: "right_click", Element: paper, Times: 1})
	v = wait(t, d, form, "menu", func(v View) bool { return strings.Contains(v.String(), "Clear everything") })
	do(t, d, Action{View: v.ID, Kind: "click", Element: number(t, v, "menu item", "Clear")})
	happened("cleared")

	v = see()
	do(t, d, Action{View: v.ID, Kind: "scroll_down", Element: number(t, v, "item", "row 2"), Times: 5})
	v = wait(t, d, form, "other rows", func(v View) bool { return !strings.Contains(v.String(), `"row 2"`) })

	do(t, d, Action{View: v.ID, Kind: "click", Element: number(t, v, "button", "Change")})
	if _, err := d.Act(t.Context(), Action{View: v.ID, Kind: "click", Element: number(t, v, "button", "Save")}); err == nil || !strings.Contains(err.Error(), "Delete") {
		t.Errorf("a button that became another: %v", err)
	}
	do(t, d, Action{View: v.ID, Kind: "press", Keys: []uint16{keyAlt, 0x73}, Times: 1})
	time.Sleep(time.Second)
	if _, err := d.Act(t.Context(), Action{View: v.ID, Kind: "type", Text: "x"}); err == nil || !strings.Contains(err.Error(), "was closed") {
		t.Errorf("a window that is gone: %v", err)
	}
}

func TestOpen(t *testing.T) {
	d := screenOf(t)
	if _, err := d.Open(t.Context(), "no such program"); err == nil || !strings.Contains(err.Error(), "no installed program") {
		t.Errorf("a program that is not there: %v", err)
	}
	name, err := d.Open(t.Context(), "character map")
	if err != nil {
		t.Fatal(err)
	}
	v := wait(t, d, Search{Window: "character map"}, "window of "+name, func(View) bool { return true })
	do(t, d, Action{View: v.ID, Kind: "press", Keys: []uint16{keyAlt, 0x73}, Times: 1})
}
