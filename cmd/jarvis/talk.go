package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"github.com/gustavoz65/jarvis-agent/internal/tui"
)

// talk is the terminal during a conversation. What was said goes up, and the box where the user types
// stays at the bottom, also while the agent works. The screen shares its lock.
type talk struct {
	*screen
	live    *tui.Live
	restore func()
	done    chan struct{}
	sent    chan struct{} // something in queue, or left

	edit     tui.Editor
	boxed    bool   // there is a box; without one, only questions are answered
	example  string // shown in the empty box
	queue    []string
	left     bool
	leaving  time.Time // the first Ctrl-C, which asks for another
	stop     func()    // ends what is running; nil when nothing is
	picked   int       // in the menu of commands
	unfolded bool      // the menu was not closed with Esc
	question *question
	doing    []doing
	splash   func(width, height int) []string // the greeting, until it moves to the history
	status   string

	hears    bool          // Tab opens the microphone
	spoken   bool          // by voice now: what is typed interrupts
	enough   chan struct{} // while the microphone is open; Enter closes it
	finished bool          // it did
}

// doing is a tool that is running.
type doing struct {
	call, title, hint string
	since             time.Time
}

// question is something the box asks instead of taking a message.
type question struct {
	options  []string
	multiple bool
	hint     string // of the line where other words fit
	at       int
	chosen   []int
	edit     tui.Editor
	since    time.Time
	answer   chan reply // of one
}

// reply is what the user answered: some of the options, or words.
type reply struct {
	picks []int
	text  string
	err   error
}

// settle is how long a question ignores Enter: who was typing did not read it yet.
const settle = 500 * time.Millisecond

// converse takes the terminal over until close. boxed is false to say one thing and leave.
func (c *console) converse(boxed bool) error {
	old, err := term.MakeRaw(int(c.tty.Fd()))
	if err != nil {
		return err
	}
	t := &talk{screen: c.screen, boxed: boxed, unfolded: true, done: make(chan struct{}), sent: make(chan struct{}, 1),
		restore: func() { _ = term.Restore(int(c.tty.Fd()), old) }}
	t.live = &tui.Live{Out: c.out, Size: c.measure, Under: t.under}
	c.mu.Lock()
	c.talk = t
	_, _ = io.WriteString(c.out, ansi.SetModeBracketedPaste)
	t.live.Draw()
	c.mu.Unlock()
	go t.listen(c.tty)
	return nil
}

// close gives the terminal back.
func (t *talk) close() {
	t.rest()
	t.mu.Lock()
	defer t.mu.Unlock()
	close(t.done)
	t.live.Close()
	_, _ = io.WriteString(t.out, ansi.ResetModeBracketedPaste)
	t.talk = nil
	t.restore()
}

func (t *talk) listen(tty *os.File) {
	raw := make(chan []byte)
	go func() {
		defer close(raw)
		for {
			b := make([]byte, 4096)
			n, err := tty.Read(b)
			if n > 0 {
				select {
				case raw <- b[:n]:
				case <-t.done:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	var d tui.Decoder
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		var alone <-chan time.Time
		if d.Pending() {
			alone = time.After(50 * time.Millisecond)
		}
		select {
		case b, ok := <-raw:
			if !ok {
				t.locked(t.leave)
				return
			}
			t.press(d.Feed(b))
		case <-alone:
			t.press(d.Flush())
		case <-tick.C: // Windows does not tell that the window changed
			t.locked(func() {
				if t.live.Resized() {
					t.live.Draw()
				}
			})
		case <-t.done:
			return
		}
	}
}

func (t *talk) locked(f func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	select {
	case <-t.done:
	default:
		f()
	}
}

func (t *talk) press(keys []tui.Key) {
	t.locked(func() {
		for _, k := range keys {
			t.key(k)
		}
		t.live.Draw()
	})
}

func (t *talk) key(k tui.Key) {
	if k.Name == tui.Redraw {
		t.live.Clear()
		return
	}
	if t.question != nil {
		if k.Name == tui.Interrupt && t.stop != nil {
			t.stop()
			return
		}
		t.question.key(k)
		return
	}
	again := time.Since(t.leaving) < 2*time.Second
	t.leaving = time.Time{}
	menu := t.menu()
	switch {
	case k.Name == tui.Interrupt && t.stop != nil, k.Name == tui.Escape && t.stop != nil && len(menu) == 0:
		t.stop()
	case k.Name == tui.Interrupt && t.edit.Text() != "":
		t.edit.Set("")
	case k.Name == tui.Interrupt && again, k.Name == tui.Leave && t.edit.Text() == "":
		t.leave()
	case k.Name == tui.Interrupt:
		t.leaving = time.Now()
	case !t.boxed:
	case k.Name == tui.Escape:
		t.unfolded = false
	case k.Name == tui.Up && len(menu) > 0:
		t.picked = (t.picked + len(menu) - 1) % len(menu)
	case k.Name == tui.Down && len(menu) > 0:
		t.picked = (t.picked + 1) % len(menu)
	case k.Name == tui.Tab && len(menu) > 0:
		t.edit.Set(menu[t.picked][0])
	case k.Name == tui.Tab && t.edit.Text() == "":
		if word := tr(listenWords[0], listenWords[1]); t.hears && !t.spoken && !slices.Contains(t.queue, word) {
			t.queue = append(t.queue, word)
			t.signal()
		}
	case k.Name == tui.Enter && t.edit.Text() == "" && t.enough != nil:
		if !t.finished {
			close(t.enough)
			t.finished = true
		}
	case k.Name == tui.Up && len(t.queue) > 0 && t.edit.Text() == "": // what was not sent yet can still change
		last := len(t.queue) - 1
		t.edit.Set(t.queue[last])
		t.queue = t.queue[:last]
	case k.Name == tui.Enter && strings.HasSuffix(t.edit.Text(), `\`):
		t.edit.Press(tui.Key{Name: tui.Backspace})
		t.edit.Press(tui.Key{Name: tui.NewLine})
	case k.Name == tui.Enter:
		if len(menu) > 0 {
			t.edit.Set(menu[t.picked][0])
		}
		if text := t.edit.Take(); text != "" {
			t.queue = append(t.queue, text)
			t.signal()
		}
	default:
		if t.edit.Press(k) {
			t.picked, t.unfolded = 0, true
		}
		if t.spoken && t.edit.Text() != "" {
			t.stop()
		}
	}
}

func (t *talk) leave() {
	t.left = true
	if t.stop != nil {
		t.stop()
	}
	if t.question != nil {
		t.question.answer <- reply{err: io.EOF}
		t.question = nil
	}
	t.signal()
}

func (t *talk) signal() {
	select {
	case t.sent <- struct{}{}:
	default:
	}
}

// next waits for what the user sends, and returns io.EOF when the user leaves.
func (t *talk) next(ctx context.Context) (string, error) {
	for {
		var text string
		var left bool
		t.locked(func() {
			if left = t.left; !left && len(t.queue) > 0 {
				text, t.queue = t.queue[0], t.queue[1:]
			}
		})
		switch {
		case left:
			return "", io.EOF
		case text != "":
			return text, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-t.sent:
		}
	}
}

// during runs f with a context that Esc and Ctrl-C end.
func (t *talk) during(ctx context.Context, f func(context.Context) error) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	t.locked(func() { t.stop = stop })
	defer t.locked(func() {
		t.stop = nil
		t.live.Draw()
	})
	return f(ctx)
}

// byVoice is during, for a part of the conversation that also ends when the user starts to type. enough is
// closed by Enter, if there is one.
func (t *talk) byVoice(ctx context.Context, enough chan struct{}, f func(context.Context) error) error {
	return t.during(ctx, func(ctx context.Context) error {
		t.locked(func() { t.spoken, t.enough, t.finished = true, enough, false })
		defer t.locked(func() { t.spoken, t.enough = false, nil })
		return f(ctx)
	})
}

// wanted tells whether the user went to the keyboard: something is typed, was sent, or it is time to leave.
func (t *talk) wanted() (yes bool) {
	t.locked(func() { yes = t.left || len(t.queue) > 0 || t.edit.Text() != "" })
	return yes
}

// put asks something in the place of the box.
func (t *talk) put(ctx context.Context, q *question) reply {
	q.since, q.answer = time.Now(), make(chan reply, 1)
	t.locked(func() {
		t.question = q
		t.live.Draw()
	})
	defer t.locked(func() {
		t.question = nil
		t.live.Draw()
	})
	select {
	case <-ctx.Done():
		return reply{err: ctx.Err()}
	case r := <-q.answer:
		return r
	}
}

func (q *question) key(k tui.Key) {
	send := func(r reply) {
		select {
		case q.answer <- r:
		default: // answered already
		}
	}
	empty := q.edit.Text() == ""
	switch {
	case k.Name == tui.Interrupt:
		send(reply{err: io.EOF})
	case k.Name == tui.Escape:
		send(reply{})
	case k.Name == tui.Up && len(q.options) > 0:
		q.at = (q.at + len(q.options) - 1) % len(q.options)
	case k.Name == tui.Down && len(q.options) > 0, k.Name == tui.Tab && len(q.options) > 0:
		q.at = (q.at + 1) % len(q.options)
	case k.Text == " " && k.Name == "" && empty && q.multiple:
		if i := slices.Index(q.chosen, q.at); i >= 0 {
			q.chosen = slices.Delete(q.chosen, i, i+1)
		} else {
			q.chosen = append(q.chosen, q.at)
			slices.Sort(q.chosen)
		}
	case k.Name == tui.Enter && len(q.options) > 0 && time.Since(q.since) < settle:
	case k.Name == tui.Enter && !empty:
		send(reply{text: q.edit.Take()})
	case k.Name == tui.Enter && len(q.chosen) > 0:
		send(reply{picks: q.chosen})
	case k.Name == tui.Enter && len(q.options) > 0:
		send(reply{picks: []int{q.at}})
	case k.Name == tui.Enter:
		send(reply{})
	default:
		q.edit.Press(k)
	}
}

// menu is the list of commands while one is being typed.
func (t *talk) menu() [][2]string {
	text := t.edit.Text()
	if !t.boxed || !t.unfolded || !strings.HasPrefix(text, "/") || strings.ContainsAny(text, " \n") {
		return nil
	}
	found := slices.DeleteFunc(chatCommands(), func(c [2]string) bool { return !strings.HasPrefix(c[0], text) })
	t.picked = min(t.picked, max(0, len(found)-1))
	return found
}

var (
	block  = lipgloss.NewStyle().Background(lipgloss.Color("#3B442A")).Foreground(lipgloss.Color("#F2F5E8"))
	cursor = lipgloss.NewStyle().Reverse(true)
	dim    = lipgloss.NewStyle().Foreground(mossDark)
)

// said shows a message of the user, unlike anything the agent writes.
func (t *talk) said(text string) {
	room := t.size() - 1
	var b strings.Builder
	for i, line := range strings.Split(ansi.Wrap(printable(text), room-4, ""), "\n") {
		sign := "   "
		if i == 0 {
			sign = " ❯ "
		}
		line = strings.ReplaceAll(line, "\t", "    ")
		b.WriteString(block.Render(sign+line+strings.Repeat(" ", max(0, room-3-ansi.StringWidth(line)))) + "\n")
	}
	t.printf("\n%s", b.String())
}

// under draws what stays below the text.
func (t *talk) under(width, height int) []string {
	room := width - 1
	var out []string
	if t.splash != nil {
		out = t.splash(room, height)
	}
	spin := accent.Render(frames[t.frame%len(frames)])
	seconds := func(since time.Time) string { return fmt.Sprintf("%ds", int(time.Since(since).Seconds())) }
	switch {
	case t.question != nil, t.splash != nil:
	case len(t.doing) > 0:
		out = append(out, "")
		for _, d := range t.doing {
			line := spin + " " + soft.Render(d.title)
			if d.hint != "" {
				line += "  " + ansi.Truncate(d.hint, max(8, room-ansi.StringWidth(line)-8), "…")
			}
			out = append(out, line+muted.Render("  "+seconds(d.since)))
		}
	case t.label != "" && t.enough != nil:
		out = append(out, "", spin+" "+soft.Render(t.label)+muted.Render("  "+seconds(t.since)+tr(" · Enter sends · esc closes", " · Enter envia · esc fecha")))
	case t.label != "":
		out = append(out, "", spin+" "+soft.Render(t.label+"…")+muted.Render("  "+seconds(t.since)+tr(" · esc interrupts", " · esc interrompe")))
	}
	for _, text := range t.queue {
		first, rest, _ := strings.Cut(text, "\n")
		if rest != "" {
			first += " …"
		}
		out = append(out, muted.Render("  ❯ "+first))
	}
	rule := dim.Render(strings.Repeat("─", room))
	switch {
	case t.question != nil:
		out = append(append(append(out, "", rule), t.question.view(room, height)...), rule, "  "+t.question.keys())
	case t.boxed:
		out = append(out, "", rule)
		for i, line := range t.edit.View(room-3, max(1, min(12, height/3)), func(s string) string { return cursor.Render(s) }) {
			sign := "  "
			if i == 0 {
				sign = accent.Render("❯") + " "
			}
			if t.edit.Text() == "" && t.example != "" {
				line += muted.Render(ansi.Truncate(t.example, room-4, "…"))
			}
			out = append(out, sign+line)
		}
		out = append(append(out, rule), t.below(room)...)
	}
	for i := range out {
		out[i] = ansi.Truncate(out[i], room, "…")
	}
	return out
}

// below is the menu of commands, or else what the keys do and what is going on.
func (t *talk) below(room int) []string {
	if menu := t.menu(); len(menu) > 0 {
		out := make([]string, len(menu))
		for i, c := range menu {
			name, about := soft.Render(fmt.Sprintf("  %-13s", c[0])), muted.Render(c[1])
			if i == t.picked {
				name, about = accent.Render(fmt.Sprintf("❯ %-13s", c[0])), c[1]
			}
			out[i] = name + about
		}
		return out
	}
	keys := tr("/ commands · ↑ earlier messages", "/ comandos · ↑ mensagens anteriores")
	if t.hears {
		keys = tr("/ commands · tab speaks · ↑ earlier messages", "/ comandos · tab fala · ↑ mensagens anteriores")
	}
	switch {
	case time.Since(t.leaving) < 2*time.Second:
		keys = tr("Ctrl-C again to leave", "Ctrl-C de novo para sair")
	case len(t.queue) > 0:
		keys = tr("goes when the answer ends · ↑ changes it", "vai quando a resposta terminar · ↑ muda")
	case t.spoken:
		keys = tr("speak, or type", "pode falar, ou digitar")
	case t.stop != nil:
		keys = tr("esc interrupts · Enter leaves the next message waiting", "esc interrompe · Enter deixa a próxima mensagem na fila")
	case strings.Contains(t.edit.Text(), "\n") || ansi.StringWidth(t.edit.Text()) > room/2:
		keys = tr("Enter sends · \\ and Enter breaks the line", "Enter envia · \\ e Enter quebra a linha")
	}
	gap := room - 4 - ansi.StringWidth(keys) - ansi.StringWidth(t.status)
	if gap < 2 {
		return []string{"  " + muted.Render(keys)}
	}
	return []string{"  " + muted.Render(keys) + strings.Repeat(" ", gap) + muted.Render(t.status)}
}

func (q *question) view(room, height int) []string {
	var out []string
	typed := q.edit.Text() != ""
	for i, o := range q.options {
		sign, text := "  ", fmt.Sprintf("%d. %s", i+1, printable(o))
		if q.multiple {
			mark := "☐ "
			if slices.Contains(q.chosen, i) {
				mark = "☒ "
			}
			text = mark + text
		}
		if i == q.at && !typed {
			sign, text = accent.Render("❯")+" ", accent.Render(text)
		}
		for j, line := range strings.Split(ansi.Wrap(text, room-6, ""), "\n") {
			if j > 0 {
				sign, line = "  ", "   "+line
			}
			out = append(out, sign+line)
		}
	}
	for i, line := range q.edit.View(room-3, max(1, height/4), func(s string) string {
		if typed || len(q.options) == 0 {
			return cursor.Render(s)
		}
		return s
	}) {
		sign := "  "
		if i == 0 && (typed || len(q.options) == 0) {
			sign = accent.Render("❯") + " "
		}
		if !typed {
			line += muted.Render(q.hint)
			if len(q.options) > 0 {
				line = strings.TrimPrefix(line, " ")
			}
		}
		out = append(out, sign+line)
	}
	return out
}

func (q *question) keys() string {
	switch {
	case q.multiple:
		return muted.Render(tr("↑↓ and space choose · Enter confirms · esc skips", "↑↓ e espaço escolhem · Enter confirma · esc pula"))
	case len(q.options) > 0:
		return muted.Render(tr("↑↓ choose · Enter confirms · esc cancels", "↑↓ escolhem · Enter confirma · esc cancela"))
	}
	return muted.Render(tr("Enter confirms · esc cancels", "Enter confirma · esc cancela"))
}
