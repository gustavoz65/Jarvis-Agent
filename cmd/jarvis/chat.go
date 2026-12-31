package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/agent"
	"github.com/gustavoz65/jarvis-agent/internal/api"
	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/conversation"
	"github.com/gustavoz65/jarvis-agent/internal/llm"
	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools/media"
	httptransport "github.com/gustavoz65/jarvis-agent/internal/transport/http"
)

// remote talks to a running API.
type remote struct {
	base  string
	token string
	http  *http.Client
	facts [][2]string // about the agent, shown to the user
	log   *slog.Logger
	// trouble is what went wrong in the background since the last time, when the agent is in this process.
	trouble func() error
	close   func()
}

// connect uses the server that the settings name.
func connect(lookup func(string) (string, bool)) (*remote, error) {
	base, _ := lookup("JARVIS_URL")
	if base == "" {
		base = "http://localhost:8080"
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, errors.New("JARVIS_URL is not a URL")
	}
	token, _ := lookup("JARVIS_TOKEN")
	if token == "" {
		return nil, errors.New("set JARVIS_TOKEN with a token from `jarvis token issue`")
	}
	return &remote{base: strings.TrimRight(base, "/"), token: token, http: &http.Client{}, facts: [][2]string{{tr("server", "servidor"), u.Host}}, log: slog.New(slog.DiscardHandler), trouble: func() error { return nil }, close: func() {}}, nil
}

// reach finds the agent: a server when the settings name one, or else this process with the database
// of the settings.
func reach(ctx context.Context, env environment) (*remote, error) {
	switch {
	case !configured(env):
		return nil, errNotConfigured
	case env.has("JARVIS_URL", "JARVIS_TOKEN"):
		return connect(env.lookup)
	}
	return startLocal(ctx, env)
}

func configured(env environment) bool {
	return env.has("JARVIS_URL", "JARVIS_TOKEN", "DATABASE_URL", "DATABASE_URL_FILE")
}

var errNotConfigured = errors.New("this machine is not configured; run `jarvis setup`")

func (r *remote) send(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var in io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		in = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.base+path, in) //nolint:gosec // the server of the user, who also types the path
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := r.http.Do(req) //nolint:gosec // as above
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		var e struct{ Error struct{ Message string } }
		if json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&e) != nil || e.Error.Message == "" {
			return nil, fmt.Errorf("the API answered %s", resp.Status)
		}
		return nil, errors.New(e.Error.Message)
	}
	return resp, nil
}

func (r *remote) call(ctx context.Context, method, path string, body, out any) error {
	return r.callWithin(ctx, 30*time.Second, method, path, body, out)
}

func (r *remote) callWithin(ctx context.Context, limit time.Duration, method, path string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	resp, err := r.send(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// runEvent is the part of an event the terminal shows.
type runEvent struct {
	Text       string                 `json:"text"`
	Content    string                 `json:"content"`
	Call       string                 `json:"call_id"`
	Tool       string                 `json:"tool"`
	Arguments  arguments              `json:"arguments"`
	Status     conversation.RunStatus `json:"status"`
	StopReason string                 `json:"stop_reason"`
	Error      string                 `json:"error"`
	ErrorKind  string                 `json:"error_kind"`
	Result     string                 `json:"result"` // its beginning
	Lines      int                    `json:"lines"`  // of all of it
}

// arguments reads a call's arguments as text: tool_started sends them as a string, an approval as
// the object itself.
type arguments string

func (a *arguments) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*a = arguments(s)
		return nil
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, b); err != nil {
		return err
	}
	*a = arguments(compact.String())
	return nil
}

type startedTool struct {
	args string
	at   time.Time
}

// follower draws a stream. run and last let the caller reconnect where it stopped.
type follower struct {
	*screen
	say    func(message string)
	run    string
	last   string
	shown  string // of the current message, from its fragments
	state  runEvent
	answer *markdown
	calls  map[string]startedTool
	model  string      // that answers in the place of the main one
	used   int         // tools
	quiet  *time.Timer // runs while nothing comes from the model
}

// patience is how long the model may say nothing until the user is told.
const patience = 20 * time.Second

func (f *follower) read(body io.Reader) error {
	return httptransport.ReadEvents(body, func(e httptransport.Event) error {
		f.heard()
		if e.ID != "" {
			f.last = e.ID
		}
		// One event the terminal cannot read is no reason to drop the stream: the run goes on
		// on the server, and reconnecting would only meet the same event again.
		if d := (runEvent{}); json.Unmarshal(e.Data, &d) == nil {
			f.event(e.Type, d)
		}
		return nil
	})
}

func (f *follower) event(kind string, d runEvent) {
	switch kind {
	case agent.TextDelta:
		f.write(d.Text)
		f.shown += d.Text
	case agent.ReasoningDelta:
		f.think()
	case "message": // whole: fragments are missing after a reconnection, or when the run is in another process
		if rest, ok := strings.CutPrefix(d.Content, f.shown); ok && rest != "" {
			f.write(rest)
			f.shown = d.Content
		} else if !ok && strings.TrimSpace(d.Content) != strings.TrimSpace(f.shown) {
			f.endMessage()
			f.printf("%s\n", tr("[the whole answer]", "[a resposta inteira]"))
			f.write(d.Content)
			f.shown = d.Content
		}
		f.endMessage()
		if f.say != nil {
			f.say(d.Content)
		}
	case agent.ModelFallback:
		if d.Text != f.model { // it is told again for each step
			f.model = d.Text
			f.rest()
			f.printf("%s\n", muted.Render(fmt.Sprintf(tr("  The main model did not answer; now it is %s", "  O modelo principal não respondeu; agora é o %s"), printable(d.Text))))
			f.think()
		}
	case agent.StreamReset:
		if f.shown != "" {
			f.endMessage()
			f.printf("%s\n", tr("[answer restarted]", "[resposta reiniciada]"))
		}
	case "tool_started":
		f.calls[d.Call] = startedTool{string(d.Arguments), time.Now()}
		if !f.rich {
			f.printf("\n· %s\n", d.Tool)
		}
		if f.talk != nil {
			f.talk.locked(func() {
				f.talk.doing = append(f.talk.doing, doing{d.Call, toolName(d.Tool), argumentHint(string(d.Arguments)), time.Now()})
			})
		}
		f.busy(toolName(d.Tool))
	case "tool_finished":
		f.used++
		f.finished(d.Call)
		f.toolDone(d.Tool, f.calls[d.Call], d)
		f.think()
	case "run_status":
		if f.state = d; d.Status == conversation.RunRunning {
			f.think()
		}
	}
}

// finished takes a tool, or all of them, out of what is going on.
func (f *follower) finished(call string) {
	if f.talk != nil {
		f.talk.locked(func() {
			f.talk.doing = slices.DeleteFunc(f.talk.doing, func(d doing) bool { return call == "" || d.call == call })
		})
	}
}

func (f *follower) think() {
	if f.answer != nil {
		return
	}
	thinking := tr("Thinking", "Pensando")
	f.busy(thinking)
	f.heard()
	f.quiet = time.AfterFunc(patience, func() {
		f.swap(thinking, tr("The model has not answered yet", "O modelo ainda não respondeu"))
	})
}

func (f *follower) heard() {
	if f.quiet != nil {
		f.quiet.Stop()
	}
}

func (f *follower) write(text string) {
	f.rest()
	text = printable(text)
	if !f.rich {
		f.printf("%s", text)
		return
	}
	if f.answer == nil {
		f.printf("\n")
		f.answer = newMarkdown(f.width(), func(s string) { f.printf("%s", s) })
		f.answer.bullet = soft.Render("●") + " "
	}
	f.answer.add(text)
}

func (f *follower) endMessage() {
	if f.answer != nil {
		f.answer.end()
		f.answer = nil
	} else if f.shown != "" {
		f.printf("\n")
	}
	f.shown = ""
}

func chatCommands() [][2]string {
	return [][2]string{
		{tr("/new", "/novo"), tr("start another conversation", "começa outra conversa")},
		{tr("/profile", "/perfil"), tr("how it treats you, and your city", "como ele trata você, e a sua cidade")},
		{tr("/forget", "/esquecer"), tr("erase what it remembers and the earlier conversations", "apaga o que ele lembra e as conversas antigas")},
		{tr("/voice", "/voz"), tr("speak the answers aloud, or stop", "fala as respostas em voz alta, ou para de falar")},
		{tr("/listen", "/ouvir"), tr("speak through the microphone; Tab also does, and Esc closes it", "fala com ele pelo microfone; Tab também abre, e Esc fecha")},
		{tr("/full", "/acesso"), tr("full access: run actions without asking, except destructive ones; again turns it off", "acesso total: roda as ações sem perguntar, menos as destrutivas; de novo desliga")},
		{tr("/board", "/quadro"), tr("the work in progress and what waits for you; /board 3 opens a card", "o trabalho em andamento e o que espera você; /quadro 3 abre um cartão")},
		{tr("/tools", "/ferramentas"), tr("list what it can use", "lista o que ele pode usar")},
		{tr("/help", "/ajuda"), tr("show this", "mostra esta lista")},
		{tr("/quit", "/sair"), tr("leave; Ctrl-C twice also does", "sai; Ctrl-C duas vezes também")},
	}
}

// chat holds a conversation in the terminal.
func chat(ctx context.Context, env environment, args []string) error {
	f := newFlags(env, "chat")
	message := f.String("m", "", "send one message and leave")
	id := f.String("session", "", "continue an existing conversation")
	last := f.Bool("c", false, "continue the last conversation")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *message == "" {
		*message = strings.Join(f.Args(), " ")
	}
	c := &chatter{env: env, console: newConsole(env), session: *id}
	defer c.rest() // gives the cursor back, however this ends
	if !configured(env) && c.interactive() {
		if err := setup(ctx, env, nil); err != nil {
			return err
		}
	}
	if c.interactive() && c.rich {
		if err := c.converse(*message == ""); err != nil {
			return err
		}
		defer c.talk.close()
	}
	opened := c.open(*message == "")
	defer opened()
	env.waits = c.relabel
	r, err := reach(ctx, env)
	if err != nil {
		return err
	}
	defer r.close()
	c.api = r
	if stop, err := startDevices(ctx, env, r.base, r.log); err != nil {
		c.problem(fmt.Errorf(tr("the devices of this machine are off: %w", "os aparelhos desta máquina estão fora do ar: %w"), err))
	} else {
		defer stop()
	}
	if *last && c.session == "" {
		if err := c.resumeLast(ctx); err != nil {
			return err
		}
	}
	if on, _ := env.lookup(fullAccessSetting); on == "true" {
		c.fullAccess = true
	}
	if on, _ := env.lookup(speakSetting); on == "true" && c.rich {
		if c.voice, err = c.newVoice(); err != nil {
			c.problem(err)
		}
	}
	defer func() { c.voice.hush() }() // it may be turned on later
	if m, err := newMicrophone(env); c.talk != nil && err == nil && m != nil && media.FindMicrophone() == nil {
		c.talk.locked(func() { c.talk.hears = true })
	}
	if *message != "" {
		opened()
		return c.interruptible(ctx, func(ctx context.Context) error {
			err := c.turn(ctx, *message)
			stop := context.AfterFunc(ctx, c.voice.silence)
			defer stop()
			c.voice.finish()
			return errors.Join(err, c.voice.problem())
		})
	}
	hello, err := c.greeting(ctx)
	if err != nil {
		return err
	}
	opened()
	c.welcome(ctx, app.Version, hello)
	for {
		if err := c.voice.problem(); err != nil {
			c.problem(fmt.Errorf(tr("the voice stopped: %w", "a voz parou: %w"), err))
		}
		if err := c.api.trouble(); err != nil {
			c.problem(fmt.Errorf(tr("today's backup was not made; see `jarvis setup`: %w", "a cópia de segurança de hoje não foi feita; veja no `jarvis setup`: %w"), err))
		}
		line, err := c.listen(ctx)
		if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
			c.goodbye()
			return nil
		}
		switch {
		case err != nil:
			return err
		case line == "":
		case slices.Contains([]string{"/quit", "/exit", "/sair"}, line):
			c.goodbye()
			return nil
		case line == "/help" || line == "/ajuda":
			c.space()
			c.table(chatCommands())
		case slices.Contains([]string{"/new", "/novo", "/nova"}, line):
			c.session = ""
			c.showStatus(-c.tokens)
			c.printf("%s\n", tr("  This is a new conversation.", "  Esta é uma conversa nova."))
		default:
			run := func(ctx context.Context) error { return c.turn(ctx, line) }
			switch line {
			case "/profile", "/perfil":
				run = c.changeProfile
			case "/forget", "/esquecer":
				run = c.forget
			case "/voice", "/voz":
				run = c.toggleVoice
			case "/full", "/acesso":
				run = c.toggleFullAccess
			case listenWords[0], listenWords[1]:
				run = c.startListening
			}
			if words := strings.Fields(line); line == "/tools" || line == "/ferramentas" {
				run = c.listTools
			} else if words[0] == "/board" || words[0] == "/quadro" {
				run = func(ctx context.Context) error { return showBoard(ctx, c.api, c.screen, words[1:]) }
			}
			if err := c.interruptible(ctx, run); ctx.Err() != nil {
				return nil //nolint:nilerr // the program was asked to end
			} else if err != nil && !errors.Is(err, context.Canceled) {
				c.problem(err)
			}
		}
	}
}

// toggleVoice turns the spoken answers on or off, also for the next conversations.
func (c *chatter) toggleVoice(ctx context.Context) error {
	values := maps.Clone(c.env.settings.values)
	if c.voice != nil {
		c.voice.hush()
		c.voice = nil
		delete(values, speakSetting)
		c.printf("%s\n", tr("  The voice is off.", "  Voz desligada."))
	} else {
		voice, err := c.newVoice()
		if err != nil {
			return err
		}
		c.voice = voice
		values[speakSetting] = "true"
		if voice.kept {
			c.printf("%s\n", tr("  I will speak the answers. /voice turns it off, and /forget also erases the audio.", "  Vou falar as respostas. /voz desliga, e /esquecer apaga também os áudios."))
		} else {
			c.printf("%s\n", tr("  I will speak the answers. /voice turns it off; the audio is not stored.", "  Vou falar as respostas. /voz desliga; o áudio não fica salvo."))
		}
		c.voice.say(ctx, "", tr("Hello. I am Jarvis.", "Olá. Eu sou o Jarvis."))
	}
	c.showStatus(0)
	err := c.env.settings.locked // then the choice is only for this conversation
	if err == nil {
		_, err = c.env.settings.save(values)
	}
	if err == nil {
		c.env.settings.values = values
	}
	return err
}

// forget erases the past, after a confirmation.
func (c *chatter) forget(ctx context.Context) error {
	answer, err := c.confirm(ctx, tr("  Erase all memories and all conversations, this one too, also from the backups? There is no way back.", "  Apagar todas as memórias e todas as conversas, inclusive esta, até das cópias de segurança? Não tem volta."), tr("Yes, erase everything", "Sim, apagar tudo"))
	if err != nil || !isYes(answer) {
		return err
	}
	var f conversation.Forgotten
	if err := c.api.call(ctx, http.MethodPost, "/v1/forget", nil, &f); err != nil {
		return err
	}
	c.session = ""
	c.voice.hush() // what is being said would be stored
	if cfg, err := configWithoutDatabase(c.env); err != nil {
		return err
	} else if err := os.RemoveAll(said(cfg)); err != nil {
		return err
	}
	c.printf(tr("  Erased: %d memories and %d conversations.\n", "  Apagado: %d memórias e %d conversas.\n"), f.Memories, f.Conversations)
	if f.InBackups {
		c.printf("%s\n", warn.Render(tr("  A backup that still has them could not be erased. Its folder is in `jarvis setup`.", "  Não consegui apagar uma cópia de segurança que ainda tem tudo isso. A pasta dela está no `jarvis setup`.")))
	}
	if f.InProgress > 0 {
		c.printf(tr("  %d conversations stayed because work is in progress in them.\n", "  %d conversas ficaram, porque têm trabalho em andamento.\n"), f.InProgress)
	}
	return nil
}

type chatter struct {
	env     environment
	api     *remote
	session string
	voice   *aloud // nil while the answers are only written
	// fullAccess answers the approvals of what is not destructive; effects is each tool's, once needed.
	fullAccess bool
	effects    map[string]permissions.Effect
	settled    func() // moves the greeting out of the way
	tokens     int64  // of this conversation
	// listening says that the conversation goes by voice: the microphone opens after each answer.
	listening  bool
	microphone *microphone
	*console
}

// listen waits for a message of the user, and shows it as such.
func (c *chatter) listen(ctx context.Context) (text string, err error) {
	if c.talk == nil {
		err = c.interruptible(ctx, func(ctx context.Context) error { text, err = c.ask(ctx, c.prompt()); return err })
		return text, err
	}
	if text, err = c.heard(ctx); text == "" && err == nil {
		text, err = c.talk.next(ctx)
	}
	if err == nil {
		c.settled()
		c.talk.locked(func() { c.talk.example = "" })
		if !slices.Contains(listenWords, text) { // the screen shows it in another way
			c.talk.said(text)
		}
	}
	return text, err
}

// interruptible runs f with a context that Ctrl-C ends, so that it stops an answer and not the program.
func (c *chatter) interruptible(ctx context.Context, f func(context.Context) error) error {
	if c.talk != nil {
		return c.talk.during(ctx, f)
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	return f(ctx)
}

func (c *chatter) resumeLast(ctx context.Context) error {
	var found struct{ Data []conversation.Session }
	if err := c.api.call(ctx, http.MethodGet, "/v1/sessions?limit=50", nil, &found); err != nil {
		return err
	}
	for _, s := range found.Data {
		if s.Kind == conversation.Interactive {
			c.session = s.ID.String()
			if s.Title != "" {
				c.printf("%s\n", muted.Render(tr("Continuing: ", "Continuando: ")+printable(s.Title)))
			}
			return nil
		}
	}
	return errors.New("there is no conversation to continue")
}

func (c *chatter) listTools(ctx context.Context) error {
	var rows [][2]string
	var found struct {
		Data []struct{ ID, Description string }
	}
	if err := c.api.call(ctx, http.MethodGet, "/v1/tools", nil, &found); err != nil {
		return err
	}
	for _, t := range found.Data {
		rows = append(rows, [2]string{toolName(t.ID), toolAbout(t.ID, t.Description)})
	}
	c.space()
	c.table(rows)
	return nil
}

// turn sends a message and follows the run through approvals and reconnections.
func (c *chatter) turn(ctx context.Context, message string) error {
	if c.session == "" {
		var s conversation.Session
		if err := c.api.call(ctx, http.MethodPost, "/v1/sessions", map[string]string{}, &s); err != nil {
			return err
		}
		c.session = s.ID.String()
	}
	c.voice.hush() // who talks over it wants to be heard
	f := &follower{screen: c.screen, calls: map[string]startedTool{}, say: func(m string) { c.voice.say(ctx, message, m) }}
	defer f.rest()
	defer f.heard()
	started := time.Now()
	defer f.finished("")
	f.think()
	resp, err := c.api.send(ctx, http.MethodPost, "/v1/sessions/"+c.session+"/runs", map[string]any{"message": message, "stream": true})
	if err != nil {
		return err
	}
	f.run = resp.Header.Get(httptransport.RunHeader)
	defer func() {
		if ctx.Err() != nil && !f.state.Status.Final() {
			c.cancel(ctx, f)
		}
	}()
	for failures := 0; ; {
		err := f.read(resp.Body)
		_ = resp.Body.Close()
		f.rest()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if failures++; failures > 5 {
				return fmt.Errorf("the connection keeps dropping: %w", err)
			}
			time.Sleep(time.Second)
		}
		switch {
		case f.state.Status == conversation.RunWaitingApproval:
			f.finished("") // it starts again
			err := c.approve(ctx, f.run)
			if errors.Is(err, io.EOF) && c.interactive() { // Ctrl-C while answering
				c.cancel(ctx, f)
				return nil
			}
			if errors.Is(err, io.EOF) {
				return errors.New(tr("it waits for an answer from you; run it on a terminal", "ele espera uma resposta sua; rode em um terminal"))
			}
			if err != nil {
				return err
			}
			for id, call := range f.calls { // the wait for the user is not time of the tool
				call.at = time.Now()
				f.calls[id] = call
			}
			f.think()
		case f.state.Status.Final():
			f.endMessage()
			c.sum(ctx, f, time.Since(started))
			if f.state.Status == conversation.RunFailed {
				if kind, ok := strings.CutPrefix(f.state.StopReason, agent.StopProvider+":"); ok {
					return modelProblem(llm.ErrorKind(kind), f.state.Error)
				}
				return fmt.Errorf(tr("the run stopped: %s %s", "a execução parou: %s %s"), f.state.StopReason, f.state.Error)
			}
			return nil
		}
		// Queued again, paused and approved, or cut: go on from the last event.
		if resp, err = c.api.send(ctx, http.MethodPost, "/v1/runs/"+f.run+"/resume?after="+f.last, nil); err != nil {
			if resp, err = c.api.send(ctx, http.MethodGet, "/v1/runs/"+f.run+"/events?after="+f.last, nil); err != nil {
				return err
			}
		}
	}
}

// sum closes a turn with what it took.
func (c *chatter) sum(ctx context.Context, f *follower, took time.Duration) {
	if !c.rich {
		return
	}
	var run conversation.Run
	tokens, tools := "", ""
	if c.api.call(ctx, http.MethodGet, "/v1/runs/"+f.run, nil, &run) == nil {
		tokens = thousands(run.InputTokens+run.OutputTokens) + " tokens"
	}
	switch f.used {
	case 0:
	case 1:
		tools = tr("1 tool", "1 ferramenta")
	default:
		tools = fmt.Sprintf("%d %s", f.used, tr("tools", "ferramentas"))
	}
	c.footer(tenths(took), tools, tokens)
	c.showStatus(run.InputTokens + run.OutputTokens)
}

// cancel ends the run even when ctx is over.
func (c *chatter) cancel(ctx context.Context, f *follower) {
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := c.api.call(bg, http.MethodPost, "/v1/runs/"+f.run+"/cancel", nil, nil); err == nil {
		// The next message is refused while this run lasts.
		for run := (conversation.Run{}); c.api.call(bg, http.MethodGet, "/v1/runs/"+f.run, nil, &run) == nil && !run.Status.Final(); {
			time.Sleep(50 * time.Millisecond)
		}
		c.printf("\n%s\n", tr("[cancelled]", "[cancelado]"))
	}
}

// approve shows each pending action of the run with its exact arguments. Anything but yes denies.
func (c *chatter) approve(ctx context.Context, run string) error {
	var pending struct{ Data []api.PendingApproval }
	if err := c.api.call(ctx, http.MethodGet, "/v1/approvals?status=pending", nil, &pending); err != nil {
		return err
	}
	for _, a := range pending.Data {
		if a.RunID.String() != run {
			continue
		}
		if a.Kind == permissions.QuestionAsked {
			if err := c.answer(ctx, a.Approval); err != nil {
				return err
			}
			continue
		}
		if c.autoApproves(ctx, a) {
			c.printf("  %s %s\n", soft.Render("✓"), muted.Render(tr("approved by full access: ", "aprovado pelo acesso total: ")+printable(toolName(a.ToolID))))
			if err := c.api.call(ctx, http.MethodPost, "/v1/approvals/"+a.ID.String(), map[string]string{"decision": "approve"}, nil); err != nil {
				return err
			}
			continue
		}
		c.request(a.ToolID, a.Reason, a.Arguments)
		answer, err := c.allow(ctx, a.Rule != "", a.Reason)
		if err != nil {
			return err
		}
		decision := map[string]string{"decision": "deny"}
		switch no := []string{"", "n", "no", "nao", "não"}; {
		case isYes(answer):
			decision["decision"] = "approve"
		case a.Rule != "" && slices.Contains([]string{"always", "sempre"}, strings.ToLower(answer)):
			decision["decision"] = "approve"
			if err := c.api.call(ctx, http.MethodPut, rulePath(a.Rule), map[string]string{"verdict": string(permissions.Allow)}, nil); err != nil {
				c.printf("  %s\n", warn.Render(printable(err.Error()))) // the action itself is still approved
				break
			}
			c.printf("  %s\n", muted.Render(tr("From now on this one runs without asking. `jarvis rules` undoes it.", "De agora em diante, esta roda sem perguntar. `jarvis rules` desfaz.")))
		case slices.Contains(no, strings.ToLower(answer)):
		default:
			decision["note"] = answer
		}
		if err := c.api.call(ctx, http.MethodPost, "/v1/approvals/"+a.ID.String(), decision, nil); err != nil {
			return err
		}
		if c.talk != nil && decision["decision"] == "deny" {
			c.printf("  %s %s\n", failed.Render("✗"), muted.Render(strings.TrimSuffix(tr("not allowed: ", "não permitido: ")+printable(decision["note"]), ": ")))
		}
	}
	return nil
}

// allow asks whether an action may happen. It answers as the user would write: yes, always, nothing or why not.
func (c *chatter) allow(ctx context.Context, always bool, reason string) (string, error) {
	if c.talk == nil {
		choices := tr(" [y/N, or why not] ", " [s/N, ou diga por que não] ")
		if always {
			choices = tr(" [y/N/always, or why not] ", " [s/N/sempre, ou diga por que não] ")
		}
		return c.ask(ctx, "  "+c.reduce(warn.Render(tr("Allow?", "Permitir?")))+choices)
	}
	words := []string{"yes", "always", "no"}
	q := &question{options: []string{tr("Yes", "Sim"), tr("Yes, and do not ask again about this", "Sim, e não perguntar mais sobre isto"), tr("No", "Não")},
		hint: tr("or write what to do instead", "ou escreva o que fazer em vez disso")}
	if !always { // a rule for it would allow more than this
		words, q.options = slices.Delete(words, 1, 2), slices.Delete(q.options, 1, 2)
	}
	if reason != changesOnly && !always { // it says what to look at
		q.at = len(words) - 1
	}
	r := c.talk.put(ctx, q)
	if r.err != nil || len(r.picks) == 0 {
		return r.text, r.err
	}
	return words[r.picks[0]], nil
}

// confirm asks before something without a way back.
func (c *chatter) confirm(ctx context.Context, text, yes string) (string, error) {
	if c.talk == nil {
		return c.ask(ctx, text+tr(" [y/N] ", " [s/N] "))
	}
	c.printf("%s\n", warn.Render(text))
	r := c.talk.put(ctx, &question{options: []string{tr("No", "Não"), yes}})
	if r.err == nil && len(r.picks) == 1 && r.picks[0] == 1 {
		return "yes", nil
	}
	return r.text, r.err
}

// showStatus adds tokens to the count of the conversation, and shows it.
func (c *chatter) showStatus(tokens int64) {
	if c.talk != nil {
		text := c.status(tokens)
		c.talk.locked(func() { c.talk.status = text })
	}
}

// printable stops text from outside from controlling the terminal, for example to hide a command.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (r < 32 || r == 127 || (r >= 0x80 && r < 0xa0) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069)) {
			return '\uFFFD'
		}
		return r
	}, s)
}

// answer shows the questions of the agent and sends what the user says. An empty line skips one.
func (c *chatter) answer(ctx context.Context, a permissions.Approval) error {
	var asked struct{ Questions []permissions.Question }
	if err := json.Unmarshal(a.Arguments, &asked); err != nil {
		return err
	}
	answers := make([]permissions.Answer, len(asked.Questions))
	for i, q := range asked.Questions {
		c.heading(printable(q.Question))
		if c.talk != nil {
			r := c.talk.put(ctx, &question{options: q.Choices, multiple: q.Multiple, hint: tr("or your own words", "ou com suas palavras")})
			if r.err != nil {
				return r.err
			}
			answers[i] = permissions.Answer{Text: r.text}
			for _, n := range r.picks {
				answers[i].Choices = append(answers[i].Choices, q.Choices[n])
			}
			c.printf("  %s %s\n", accent.Render("❯"), printable(strings.Join(append(answers[i].Choices, answers[i].Text), ", ")))
			continue
		}
		c.options(q.Choices)
		prompt := tr("Answer: ", "Resposta: ")
		switch {
		case q.Multiple:
			prompt = tr("Numbers separated by commas, or your own words: ", "Números separados por vírgula, ou com suas palavras: ")
		case len(q.Choices) > 0:
			prompt = tr("Number, or your own words: ", "Número, ou com suas palavras: ")
		}
		line, err := c.ask(ctx, prompt)
		if err != nil {
			return err
		}
		answers[i] = pick(q, line)
	}
	return c.api.call(ctx, http.MethodPost, "/v1/approvals/"+a.ID.String(), map[string]any{"decision": "answer", "answers": answers}, nil)
}

// pick reads numbers as choices, and anything else as text.
func pick(q permissions.Question, line string) permissions.Answer {
	var picked []string
	for field := range strings.FieldsFuncSeq(line, func(r rune) bool { return r == ',' || r == ' ' }) {
		n, err := strconv.Atoi(field)
		if err != nil || n < 1 || n > len(q.Choices) || (len(picked) > 0 && !q.Multiple) {
			return permissions.Answer{Text: line}
		}
		if !slices.Contains(picked, q.Choices[n-1]) {
			picked = append(picked, q.Choices[n-1])
		}
	}
	return permissions.Answer{Choices: picked}
}

// modelProblem says what a failure of the model means and what helps. detail is what the service said.
func modelProblem(kind llm.ErrorKind, detail string) error {
	text := tr("The model failed.", "O modelo falhou.")
	switch kind {
	case llm.ErrTimeout:
		text = tr("The model did not answer. Its service is probably stuck or full; it is not your message. Try later, or choose another model with `jarvis setup`.",
			"O modelo não respondeu. O serviço dele deve estar travado ou cheio; não é a sua mensagem. Tente mais tarde ou escolha outro modelo no `jarvis setup`.")
	case llm.ErrOverloaded, llm.ErrServer:
		text = tr("The service of the model is full or broken now. Try later, or choose another model with `jarvis setup`.",
			"O serviço do modelo está cheio ou com defeito agora. Tente mais tarde ou escolha outro modelo no `jarvis setup`.")
	case llm.ErrRateLimit:
		text = tr("The service of the model refused: too many requests. Wait a little.", "O serviço do modelo recusou: pedidos demais. Espere um pouco.")
	case llm.ErrNetwork:
		text = tr("The service of the model could not be reached. Check the internet, and its address in `jarvis setup`.",
			"Não deu para chegar ao serviço do modelo. Veja a internet, e o endereço dele no `jarvis setup`.")
	case llm.ErrAuth:
		text = tr("The service refused the key, or it gives no access to this model. Change them with `jarvis setup`.",
			"O serviço não aceitou a chave, ou ela não dá acesso a este modelo. Troque no `jarvis setup`.")
	case llm.ErrContentPolicy:
		text = tr("The filter of the service refused what was asked.", "O filtro do serviço recusou o pedido.")
	case llm.ErrBilling:
		text = tr("There is no credit left at the service of the model.", "Acabou o crédito no serviço do modelo.")
	case llm.ErrModelNotFound:
		text = tr("The service does not have this model, or your account has no access to it. Choose another with `jarvis setup`.",
			"O serviço não tem este modelo, ou a sua conta não tem acesso a ele. Escolha outro no `jarvis setup`.")
	}
	return fmt.Errorf("%s (%s)", text, detail)
}
