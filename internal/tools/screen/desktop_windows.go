package screen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")
)

// desktop does one thing at a time: there is one screen, one mouse and one keyboard.
type desktop struct {
	busy             chan struct{}
	uia, cache, view *unknown

	id       int64
	window   *windowInfo
	elements []found
}

type windowInfo struct {
	Window
	handle windows.HWND
	pid    uint32
}

type found struct {
	*unknown
	Element
}

// NewDesktop returns the screen of this machine.
func NewDesktop() (Desktop, error) {
	const perMonitorV2 = ^uintptr(3) // -4: coordinates are those of the screen, whatever its scale
	if p := user32.NewProc("SetProcessDpiAwarenessContext"); p.Find() == nil {
		_, _, _ = p.Call(perMonitorV2)
	}
	return &desktop{busy: make(chan struct{}, 1)}, nil
}

// lock waits for the screen, and starts reading it the first time.
func (d *desktop) lock(ctx context.Context) (unlock func(), err error) {
	select {
	case d.busy <- struct{}{}:
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
	unlock = func() { <-d.busy }
	if d.uia == nil {
		if d.uia, d.cache, d.view, err = reader(); err != nil {
			unlock()
			return nil, tools.Failf(tools.KindUnavailable, "%v", err)
		}
	}
	return unlock, nil
}

var (
	enumerated []windows.HWND
	enumerate  = sync.OnceValue(func() uintptr {
		return windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
			enumerated = append(enumerated, h)
			return 1
		})
	})
)

// visible returns the windows that a person sees, from front to back. The caller holds the lock.
func visible() []windows.HWND {
	enumerated = nil
	_ = windows.EnumWindows(enumerate(), nil)
	return slices.DeleteFunc(slices.Clone(enumerated), func(h windows.HWND) bool {
		const cloaked = 14 // of a program that is suspended or on another desktop
		var hidden uint32
		_ = windows.DwmGetWindowAttribute(h, cloaked, unsafe.Pointer(&hidden), 4)
		return !windows.IsWindowVisible(h) || hidden != 0
	})
}

func title(h windows.HWND) string {
	buf := make([]uint16, 512)
	n, _, _ := user32.NewProc("GetWindowTextW").Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func class(h windows.HWND) string {
	buf := make([]uint16, 256)
	n, _ := windows.GetClassName(h, &buf[0], int32(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func owner(h windows.HWND) (pid uint32) {
	_, _ = windows.GetWindowThreadProcessId(h, &pid)
	return pid
}

func rectangle(h windows.HWND) (r image.Rectangle) {
	var b [4]int32
	_, _, _ = user32.NewProc("GetWindowRect").Call(uintptr(h), uintptr(unsafe.Pointer(&b)))
	return image.Rect(int(b[0]), int(b[1]), int(b[2]), int(b[3]))
}

func program(pid uint32) string {
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "unknown"
	}
	defer windows.CloseHandle(p) //nolint:errcheck // only read
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(p, 0, &buf[0], &n) != nil {
		return "unknown"
	}
	return strings.TrimSuffix(strings.ToLower(filepath.Base(windows.UTF16ToString(buf[:n]))), ".exe")
}

func inspect(h windows.HWND) windowInfo {
	w := windowInfo{handle: h, pid: owner(h)}
	w.Title, w.App, w.Front = title(h), program(w.pid), h == windows.GetForegroundWindow()
	iconic, _, _ := user32.NewProc("IsIconic").Call(uintptr(h))
	w.Minimized = iconic != 0
	if w.App == "applicationframehost" { // it frames the windows of programs from the store
		core, _ := windows.UTF16PtrFromString("Windows.UI.Core.CoreWindow")
		if inner, _, _ := user32.NewProc("FindWindowExW").Call(uintptr(h), 0, uintptr(unsafe.Pointer(core)), 0); inner != 0 {
			w.App = program(owner(windows.HWND(inner)))
		}
	}
	return w
}

func openWindows() []windowInfo {
	var out []windowInfo
	for _, h := range visible() {
		const styles, toolWindow = ^uintptr(19), 0x80 // GWL_EXSTYLE is -20
		style, _, _ := user32.NewProc("GetWindowLongPtrW").Call(uintptr(h), styles)
		if w := inspect(h); w.Title != "" && style&toolWindow == 0 && class(h) != "Progman" {
			out = append(out, w)
		}
	}
	return out
}

func pick(all []windowInfo, s Search) (*windowInfo, error) {
	wanted := strings.ToLower(s.Window)
	i := slices.IndexFunc(all, func(w windowInfo) bool {
		if wanted == "" {
			return !w.Minimized && !slices.Contains(s.Skip, w.App) && !slices.Contains(s.Refuse, w.App)
		}
		return strings.Contains(strings.ToLower(w.Title), wanted) || strings.Contains(w.App, wanted)
	})
	if i < 0 && wanted == "" {
		return nil, nil //nolint:nilnil // no window is no failure
	} else if i < 0 {
		var open []string
		for _, w := range all {
			open = append(open, w.String())
		}
		return nil, tools.Failf(tools.KindNotFound, "no window matches %q. Open are: %s", s.Window, strings.Join(open, ", "))
	}
	if slices.Contains(s.Refuse, all[i].App) {
		return nil, tools.Failf(tools.KindDenied, "%s holds passwords, so it is not read", all[i].App)
	}
	return &all[i], nil
}

func (d *desktop) Look(ctx context.Context, s Search) (View, error) {
	unlock, err := d.lock(ctx)
	if err != nil {
		return View{}, err
	}
	defer unlock()
	all := openWindows()
	w, err := pick(all, s)
	if err != nil {
		return View{}, err
	}
	for _, e := range d.elements {
		e.release()
	}
	d.id++
	d.window, d.elements = w, nil
	v := View{ID: d.id}
	for _, w := range all {
		v.Windows = append(v.Windows, w.Window)
	}
	if w == nil {
		return v, nil
	}
	v.Window = &w.Window
	if w.Minimized {
		return v, nil
	}
	handles := []windows.HWND{w.handle}
	for _, h := range visible() { // open menus and lists are windows of their own
		if h != w.handle && owner(h) == w.pid && title(h) == "" && !rectangle(h).Empty() && len(handles) < 5 {
			handles = append(handles, h)
		}
	}
	for _, h := range handles {
		if err := ctx.Err(); err != nil {
			return View{}, err
		}
		if err := d.read(h, strings.ToLower(s.Find), &v); err != nil && h == w.handle {
			return View{}, tools.Failf(tools.KindFailed, "%s could not be read: %v", w, err)
		}
	}
	return v, nil
}

const maxElements = 250

var roles = map[int32]string{50000: "button", 50002: "checkbox", 50003: "list to choose from", 50004: "field", 50005: "link", 50007: "item", 50011: "menu item",
	50013: "option", 50015: "slider", 50016: "number field", 50019: "tab", 50020: "text", 50024: "tree item", 50025: "part", 50006: "picture", 50029: "row", 50030: "document",
	50031: "button", 50035: "column"}

// read adds the elements of a window to a view.
func (d *desktop) read(h windows.HWND, find string, v *View) error {
	top, err := d.uia.child(uiaElementFromHandle, uintptr(h))
	if err != nil {
		return err
	}
	defer top.release()
	list, err := top.child(elementFindAll, descendants, uintptr(unsafe.Pointer(d.view)), uintptr(unsafe.Pointer(d.cache)))
	if errors.Is(err, errNone) {
		return nil
	} else if err != nil {
		return err
	}
	defer list.release()
	last := ""
	for i := range list.number(arrayLength) {
		e, err := list.child(arrayElement, uintptr(i))
		if err != nil {
			return err
		}
		n, ok := describe(e)
		repeated := n.Role == "text" && n.Name == last // the label inside of a button
		if !ok || repeated || find != "" && !strings.Contains(strings.ToLower(n.Name+" "+n.Value), find) {
			e.release()
			continue
		}
		if v.Cut = len(d.elements) == maxElements; v.Cut {
			e.release()
			return nil
		}
		last = n.Name
		d.elements = append(d.elements, found{e, n})
		v.Elements = append(v.Elements, n)
	}
	return nil
}

func describe(e *unknown) (n Element, ok bool) {
	role := e.number(elementCachedRole)
	if n.Role, ok = roles[role]; !ok || e.number(elementCachedOffscreen) != 0 {
		return n, false
	}
	n.Name = short(e.text(elementCachedName), 300)
	readOnly := n.Role == "text" || n.Role == "part" || n.Role == "picture" || n.Role == "column"
	if readOnly && n.Name == "" {
		return n, false
	}
	if e.number(elementCachedPassword) != 0 {
		n.States = append(n.States, "password")
	} else if value, _, has := e.property(propValue); has {
		n.Value = short(value, 2000)
	} else if n.Role == "document" || n.Role == "field" {
		n.Value = short(content(e), 2000)
	}
	if e.number(elementCachedEnabled) == 0 {
		n.States = append(n.States, "disabled")
	}
	if e.number(elementCachedFocus) != 0 {
		n.States = append(n.States, "has the cursor")
	}
	if _, on, has := e.property(propToggle); has && on < 2 {
		n.States = append(n.States, []string{"off", "on"}[on])
	}
	if _, yes, has := e.property(propSelected); has && yes != 0 {
		n.States = append(n.States, "selected")
	}
	if _, state, has := e.property(propExpanded); has && state < 2 {
		n.States = append(n.States, []string{"closed", "open"}[state])
	}
	return n, true
}

// content is the text of an editor, which has no simple value.
func content(e *unknown) string {
	p, err := e.as(patternText)
	if err != nil {
		return ""
	}
	defer p.release()
	all, err := p.child(textDocument)
	if err != nil {
		return ""
	}
	defer all.release()
	return all.text(rangeText, 2001)
}

func short(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return s
}

// current checks that a view is still the last one.
func (d *desktop) current(view int64) error {
	switch {
	case d.window == nil || view != d.id:
		return tools.Failf(tools.KindConflict, "the screen was looked at again since. Look first, with screen_look")
	case !windows.IsWindow(d.window.handle) || owner(d.window.handle) != d.window.pid:
		return tools.Failf(tools.KindNotFound, "%s was closed", d.window)
	}
	return nil
}

func (d *desktop) Picture(ctx context.Context, view int64) ([]byte, error) {
	unlock, err := d.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err := d.current(view); err != nil {
		return nil, err
	}
	picture, err := photograph(d.window.handle, d.front())
	if err != nil {
		return nil, tools.Failf(tools.KindFailed, "the picture of %s failed: %v", d.window, err)
	}
	var b bytes.Buffer
	err = png.Encode(&b, picture)
	return b.Bytes(), err
}

// photograph draws a window into a picture, without what covers it. Some programs do not draw for that;
// theirs is copied from the screen when they are in front.
func photograph(h windows.HWND, front bool) (*image.RGBA, error) {
	r := rectangle(h)
	w, height := r.Dx(), r.Dy()
	if w <= 0 || height <= 0 || w > 20000 || height > 20000 {
		return nil, errors.New("it has no size")
	}
	screen, _, _ := user32.NewProc("GetDC").Call(0)
	defer user32.NewProc("ReleaseDC").Call(0, screen) //nolint:errcheck // nothing to do about it
	canvas, _, _ := gdi32.NewProc("CreateCompatibleDC").Call(screen)
	defer gdi32.NewProc("DeleteDC").Call(canvas) //nolint:errcheck // nothing to do about it
	paper, _, _ := gdi32.NewProc("CreateCompatibleBitmap").Call(screen, uintptr(w), uintptr(height))
	if paper == 0 {
		return nil, errors.New("there is no screen")
	}
	defer gdi32.NewProc("DeleteObject").Call(paper) //nolint:errcheck // nothing to do about it
	before, _, _ := gdi32.NewProc("SelectObject").Call(canvas, paper)
	const everything = 2 // also what the graphics card draws
	_, _, _ = user32.NewProc("PrintWindow").Call(uintptr(h), canvas, everything)
	_, _, _ = gdi32.NewProc("SelectObject").Call(canvas, before)
	out, err := develop(canvas, paper, w, height)
	if err != nil || !blank(out) {
		return out, err
	}
	if !front {
		return nil, errors.New("the program only shows itself in front. Bring it there with the action show")
	}
	_, _, _ = gdi32.NewProc("SelectObject").Call(canvas, paper)
	const copyPixels = 0xcc0020
	_, _, _ = gdi32.NewProc("BitBlt").Call(canvas, 0, 0, uintptr(w), uintptr(height), screen, uintptr(r.Min.X), uintptr(r.Min.Y), copyPixels)
	_, _, _ = gdi32.NewProc("SelectObject").Call(canvas, before)
	return develop(canvas, paper, w, height)
}

func blank(p *image.RGBA) bool {
	for i := 0; i < len(p.Pix); i += 4 {
		if p.Pix[i]|p.Pix[i+1]|p.Pix[i+2] != 0 {
			return false
		}
	}
	return true
}

// develop reads the pixels of a bitmap.
func develop(canvas, paper uintptr, w, height int) (*image.RGBA, error) {
	header := struct {
		size                uint32
		width, height       int32
		planes, bits        uint16
		compression, length uint32
		x, y                int32
		used, important     uint32
	}{size: 40, width: int32(w), height: -int32(height), planes: 1, bits: 32}
	out := image.NewRGBA(image.Rect(0, 0, w, height))
	lines, _, _ := gdi32.NewProc("GetDIBits").Call(canvas, paper, 0, uintptr(height), uintptr(unsafe.Pointer(&out.Pix[0])), uintptr(unsafe.Pointer(&header)), 0)
	if lines == 0 {
		return nil, errors.New("the system gave no picture")
	}
	for i := 0; i < len(out.Pix); i += 4 {
		out.Pix[i], out.Pix[i+2], out.Pix[i+3] = out.Pix[i+2], out.Pix[i], 0xff
	}
	return out, nil
}

func (d *desktop) Act(ctx context.Context, a Action) (Window, error) {
	unlock, err := d.lock(ctx)
	if err != nil {
		return Window{}, err
	}
	defer unlock()
	if a.Global {
		return Window{}, press(ctx, a.Keys, a.Times)
	}
	if err := d.current(a.View); err != nil {
		return Window{}, err
	}
	var e *found
	if a.Element > 0 {
		if a.Element > len(d.elements) {
			return Window{}, tools.Failf(tools.KindNotFound, "there is no element %d", a.Element)
		}
		e = &d.elements[a.Element-1]
		if err := e.usable(); err != nil {
			return Window{}, tools.Failf(tools.KindConflict, "%s: %v. Look again", e.Element, err)
		}
	}
	if err := d.do(ctx, a, e); err != nil {
		var known *tools.Failure
		if errors.As(err, &known) || ctx.Err() != nil {
			return Window{}, err
		}
		return Window{}, tools.Failf(tools.KindFailed, "%v", err)
	}
	sleep(ctx, 500*time.Millisecond) // for the program to react
	return inspect(windows.GetForegroundWindow()).Window, nil
}

// usable checks that an element is what the user approved, and can be used.
func (f *found) usable() error {
	var enabled int32
	if err := f.call(elementIsEnabled, uintptr(unsafe.Pointer(&enabled))); err != nil {
		return err
	}
	if enabled == 0 {
		return errors.New("it is disabled")
	}
	if now := short(f.text(elementName), 300); f.Role != "field" && f.Role != "document" && now != f.Name {
		return fmt.Errorf("it now says %q", now)
	}
	return nil
}

func (d *desktop) do(ctx context.Context, a Action, e *found) error {
	switch a.Kind {
	case "show":
		return d.raise(ctx)
	case "click":
		if e.press() {
			return nil
		}
		return d.mouse(ctx, e, 1, leftButton)
	case "double_click":
		return d.mouse(ctx, e, 2, leftButton)
	case "right_click":
		return d.mouse(ctx, e, 1, rightButton)
	case "scroll_up", "scroll_down":
		return d.mouse(ctx, e, a.Times, map[string]mouseMove{"scroll_up": wheelUp, "scroll_down": wheelDown}[a.Kind])
	}
	if err := d.raise(ctx); err != nil {
		return err
	}
	if e != nil {
		if err := d.focus(ctx, e); err != nil {
			return err
		}
	}
	if a.Kind == "press" {
		return d.keys(ctx, a.Keys, a.Times)
	}
	if a.Clear {
		if err := d.keys(ctx, []uint16{keyControl, 'A'}, 1); err != nil {
			return err
		}
		if a.Text == "" {
			return d.keys(ctx, []uint16{keyDelete}, 1)
		}
	}
	return d.write(ctx, a.Text)
}

// press uses an element the way a screen reader does, without the mouse. A button that opens a dialog
// may only answer when the dialog closes, so nobody waits for that.
func (f *found) press() bool {
	for _, p := range pressable {
		can, err := f.as(p)
		if err != nil {
			continue
		}
		answer := make(chan error, 1)
		go func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			defer can.release()
			const first = 3 // each of these patterns has its action there
			answer <- can.call(first)
		}()
		select {
		case err := <-answer:
			return err == nil
		case <-time.After(3 * time.Second):
			return true
		}
	}
	return false
}

func (d *desktop) front() bool { return owner(windows.GetForegroundWindow()) == d.window.pid }

// raise brings the window to the front.
func (d *desktop) raise(ctx context.Context) error {
	h := uintptr(d.window.handle)
	if iconic, _, _ := user32.NewProc("IsIconic").Call(h); iconic != 0 {
		const restore = 9
		_, _, _ = user32.NewProc("ShowWindow").Call(h, restore)
	}
	for range 20 {
		if d.front() {
			return nil
		}
		_ = send([]input{{kind: inputMouse}}) // Windows only lets who has just used the mouse do this
		_, _, _ = user32.NewProc("SetForegroundWindow").Call(h)
		sleep(ctx, 100*time.Millisecond)
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return tools.Failf(tools.KindFailed, "%s does not come to the front. The computer may be locked", d.window)
}

func (d *desktop) focus(ctx context.Context, e *found) error {
	_ = e.call(elementSetFocus)
	for range 5 {
		if e.number(elementHasFocus) != 0 {
			return nil
		}
		sleep(ctx, 100*time.Millisecond)
	}
	return d.mouse(ctx, e, 1, leftButton) // some only take the cursor from the mouse
}

// mouse uses the mouse on an element, or on the middle of the window.
func (d *desktop) mouse(ctx context.Context, e *found, times int, m mouseMove) error {
	if err := d.raise(ctx); err != nil {
		return err
	}
	r := rectangle(d.window.handle)
	at := [2]int32{int32((r.Min.X + r.Max.X) / 2), int32((r.Min.Y + r.Max.Y) / 2)}
	if e != nil {
		var b [4]int32
		var has int32
		if e.call(elementClickable, uintptr(unsafe.Pointer(&at)), uintptr(unsafe.Pointer(&has))) != nil || has == 0 {
			if err := e.call(elementRectangle, uintptr(unsafe.Pointer(&b))); err != nil {
				return err
			}
			if e.number(elementIsOffscreen) != 0 || b[0] == b[2] || b[1] == b[3] {
				return tools.Failf(tools.KindFailed, "%s is not visible. Scroll, and look again", e.Element)
			}
			at = [2]int32{(b[0] + b[2]) / 2, (b[1] + b[3]) / 2}
		}
	}
	under, _, _ := user32.NewProc("WindowFromPoint").Call(*(*uintptr)(unsafe.Pointer(&at)))
	if owner(windows.HWND(under)) != d.window.pid && !d.contains(windows.HWND(under)) {
		return tools.Failf(tools.KindConflict, "another window covers that place: %s", inspect(windows.HWND(under)))
	}
	if ok, _, err := user32.NewProc("SetCursorPos").Call(uintptr(at[0]), uintptr(at[1])); ok == 0 {
		return err
	}
	for range times {
		if err := send(m.inputs()); err != nil {
			return err
		}
		sleep(ctx, 30*time.Millisecond)
	}
	return nil
}

// contains reports whether a window is part of the one of the view, though of another process.
func (d *desktop) contains(h windows.HWND) bool {
	const root = 2
	top, _, _ := user32.NewProc("GetAncestor").Call(uintptr(h), root)
	return windows.HWND(top) == d.window.handle
}

// keys presses keys, only while the window is in front.
func (d *desktop) keys(ctx context.Context, keys []uint16, times int) error {
	if !d.front() {
		return errOther
	}
	return press(ctx, keys, times)
}

var errOther = tools.Failf(tools.KindConflict, "another window came to the front, so it stopped. Look again")

func (d *desktop) write(ctx context.Context, text string) error {
	units := utf16.Encode([]rune(strings.ReplaceAll(text, "\r\n", "\n")))
	for part := range slices.Chunk(units, 20) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !d.front() {
			return errOther
		}
		var all []input
		for _, u := range part {
			switch u {
			case '\n':
				all = append(all, key(keyEnter, false), key(keyEnter, true))
			case '\t':
				all = append(all, key(keyTab, false), key(keyTab, true))
			default:
				all = append(all, character(u, false), character(u, true))
			}
		}
		if err := send(all); err != nil {
			return err
		}
		sleep(ctx, 10*time.Millisecond)
	}
	return nil
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}

// input is what the mouse or the keyboard does. The fields of the mouse are the longer ones.
type input struct {
	kind uint32
	_    uint32
	data [32]byte
}

const inputMouse, inputKeyboard = 0, 1

func key(code uint16, up bool) input {
	const released, extended = 2, 1
	flags := uint32(0)
	if up {
		flags |= released
	}
	if code >= 0x21 && code <= 0x2e || code == keyWin || code >= 0xad && code <= 0xb3 { // the ones that are not on the number pad
		flags |= extended
	}
	return keyboard(code, 0, flags)
}

func character(unit uint16, up bool) input {
	const released, unicode = 2, 4
	if up {
		return keyboard(0, unit, unicode|released)
	}
	return keyboard(0, unit, unicode)
}

func keyboard(code, scan uint16, flags uint32) input {
	i := input{kind: inputKeyboard}
	*(*struct {
		code, scan uint16
		flags      uint32
	})(unsafe.Pointer(&i.data)) = struct {
		code, scan uint16
		flags      uint32
	}{code, scan, flags}
	return i
}

type mouseMove struct {
	flags uint32
	wheel int32
}

var leftButton, rightButton, wheelUp, wheelDown = mouseMove{flags: 0x2}, mouseMove{flags: 0x8}, mouseMove{0x800, 120}, mouseMove{0x800, -120}

func (m mouseMove) inputs() []input {
	event := func(flags uint32) input {
		i := input{kind: inputMouse}
		*(*struct {
			x, y, wheel int32
			flags       uint32
		})(unsafe.Pointer(&i.data)) = struct {
			x, y, wheel int32
			flags       uint32
		}{wheel: m.wheel, flags: flags}
		return i
	}
	if m.wheel != 0 {
		return []input{event(m.flags)}
	}
	return []input{event(m.flags), event(m.flags << 1)} // down and up
}

func press(ctx context.Context, keys []uint16, times int) error {
	var all []input
	for _, k := range keys {
		all = append(all, key(k, false))
	}
	for _, k := range slices.Backward(keys) {
		all = append(all, key(k, true))
	}
	for range times {
		if err := send(all); err != nil {
			return err
		}
		sleep(ctx, 30*time.Millisecond)
	}
	return ctx.Err()
}

func send(all []input) error {
	n, _, err := user32.NewProc("SendInput").Call(uintptr(len(all)), uintptr(unsafe.Pointer(&all[0])), unsafe.Sizeof(all[0]))
	if int(n) != len(all) {
		return fmt.Errorf("the system refused the input: %w", err)
	}
	return nil
}

// Open implements Desktop.
func (d *desktop) Open(ctx context.Context, name string) (string, error) {
	system := os.Getenv("SystemRoot")
	cmd := exec.CommandContext(ctx, filepath.Join(system, "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", //nolint:gosec // of the system
		"[Console]::OutputEncoding = [Text.Encoding]::UTF8; ConvertTo-Json -Compress @(Get-StartApps | Select-Object Name, AppID)")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.Output()
	var installed []struct{ Name, AppID string }
	if err == nil {
		err = json.Unmarshal(bytes.TrimPrefix(out, []byte("\xef\xbb\xbf")), &installed)
	}
	if err != nil {
		return "", tools.Failf(tools.KindUnavailable, "the installed programs could not be listed: %v", err)
	}
	names := make([]string, len(installed))
	for i, a := range installed {
		names[i] = a.Name
	}
	i, err := choose(names, name)
	if err != nil {
		return "", err
	}
	// explorer answers with an error code even when it works
	if err := exec.CommandContext(ctx, filepath.Join(system, "explorer.exe"), `shell:AppsFolder\`+installed[i].AppID).Run(); err != nil && !errors.As(err, new(*exec.ExitError)) { //nolint:gosec // an installed program, from the list of Windows
		return "", tools.Failf(tools.KindFailed, "%s did not start: %v", names[i], err)
	}
	return names[i], nil
}
