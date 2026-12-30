// Package browser drives a headless Chromium for pages that need scripts.
//
// Every conversation gets its own browser context, so cookies are never shared, and the page can only
// reach public addresses. A page is an untrusted program: it may lie about what it shows, so clicks
// and typing need approval, which names the element as the agent saw it.
package browser

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
	"github.com/gustavoz65/jarvis-agent/internal/vault"
)

// Logins is the vault. A nil one leaves out the tool that uses it.
type Logins interface {
	List(ctx context.Context, user uuid.UUID) ([]vault.Login, error)
	Open(ctx context.Context, user uuid.UUID, name string) (vault.Login, vault.Secret, error)
}

// Browser owns one Chromium process, started when it is first needed and stopped when idle.
type Browser struct {
	path   string
	dial   Dial
	log    *slog.Logger
	logins Logins

	Eyes Eyes // set before Tools; nil leaves out browser.look

	mu    sync.Mutex
	proc  *process
	tabs  map[uuid.UUID]*tab // by session
	ended bool
}

type process struct {
	ctx   context.Context //nolint:containedctx // chromedp keeps its state in the context
	stop  context.CancelFunc
	proxy *proxy
}

type tab struct {
	ctx  context.Context //nolint:containedctx // as above
	stop context.CancelFunc
	idle *time.Timer

	mu     sync.Mutex // one action at a time
	view   view       // what the agent last saw
	hidden []string   // passwords typed here, which no result may show

	talk      sync.Mutex // guards the rest
	alerts    []string   // what the page said without waiting for an answer
	asked     *question
	questions int
	interrupt context.CancelFunc // of the action in course
}

// question is a dialog of the page that waits for an answer. Until it comes, the page is stopped.
type question struct {
	id, kind, message string
}

func (q *question) Error() string {
	return fmt.Sprintf("the page waits for an answer to the dialog %s (%s): %q; use browser_dialog", q.id, q.kind, q.message)
}

const (
	maxTabs     = 8
	idleTime    = 10 * time.Minute
	loadTime    = 30 * time.Second
	settleTime  = 10 * time.Second
	settleStep  = 300 * time.Millisecond
	actionTime  = 15 * time.Second
	maxText     = 30_000
	maxElements = 200
)

// New prepares a browser. path is the Chromium executable; empty looks for an installed one.
func New(path string, dial Dial, logins Logins, log *slog.Logger) *Browser {
	return &Browser{path: path, dial: dial, logins: logins, log: log, tabs: map[uuid.UUID]*tab{}}
}

// Check starts Chromium, which tells whether it is installed and works. The end of ctx stops it.
func (b *Browser) Check(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.start(ctx)
}

// Close stops Chromium.
func (b *Browser) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ended = true
	b.stop()
}

// stop requires the lock.
func (b *Browser) stop() {
	for id, t := range b.tabs {
		t.idle.Stop()
		t.stop()
		delete(b.tabs, id)
	}
	if b.proc != nil {
		b.proc.stop()
		b.proc.proxy.close()
		b.proc = nil
	}
}

// start requires the lock. Chromium runs until stop, or until the end of ctx.
func (b *Browser) start(ctx context.Context) error {
	if b.proc != nil && b.proc.ctx.Err() == nil {
		return nil
	}
	b.stop() // a crashed process leaves dead tabs
	p, err := newProxy(b.dial, b.log)
	if err != nil {
		return err
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ProxyServer("http://"+p.addr),
		chromedp.Flag("proxy-bypass-list", "<-loopback>"), // even localhost goes through the filter
		chromedp.Flag("force-webrtc-ip-handling-policy", "disable_non_proxied_udp"),
		chromedp.Flag("disable-quic", true),
		chromedp.WindowSize(1280, 900),
		// The environment of this process holds API keys; a page must not get near them.
		chromedp.NoInheritEnv,
	)
	for _, name := range []string{"HOME", "PATH", "TMPDIR", "SYSTEMROOT", "TEMP", "LOCALAPPDATA", "USERPROFILE"} {
		if v, ok := os.LookupEnv(name); ok {
			opts = append(opts, chromedp.Env(name+"="+v))
		}
	}
	if b.path != "" {
		opts = append(opts, chromedp.ExecPath(b.path))
	}
	if os.Geteuid() == 0 { // chromedp turns the sandbox off, since Chromium refuses to start otherwise
		b.log.Warn("Chromium runs without its sandbox because this process is root; run it as another user")
	}
	alloc, stopAlloc := chromedp.NewExecAllocator(ctx, opts...)
	ctx, stopBrowser := chromedp.NewContext(alloc, chromedp.WithErrorf(func(f string, a ...any) { b.log.Debug("chromium", "msg", fmt.Sprintf(f, a...)) }))
	stop := func() { stopBrowser(); stopAlloc() }
	if err := chromedp.Do(ctx); err != nil {
		stop()
		p.close()
		return fmt.Errorf("Chromium did not start: %w", err) //nolint:staticcheck // a proper name
	}
	b.proc = &process{ctx, stop, p}
	return nil
}

var errNoPage = apperr.Conflictf("no page is open in this conversation; open one with browser_navigate")

// tab returns the tab of a session, locked, unless its page waits for an answer. The caller unlocks it.
func (b *Browser) tab(session uuid.UUID, create bool) (*tab, error) {
	t, err := b.any(session, create)
	if err != nil {
		return nil, err
	}
	if q := t.question(); q != nil {
		t.mu.Unlock()
		return nil, tools.Failf(tools.KindConflict, "%v", q)
	}
	return t, nil
}

func (b *Browser) any(session uuid.UUID, create bool) (*tab, error) {
	b.mu.Lock()
	t := b.tabs[session]
	if t != nil && t.ctx.Err() != nil {
		b.drop(session, t)
		t = nil
	}
	if t == nil && create {
		var err error
		if t, err = b.open(session); err != nil {
			b.mu.Unlock()
			return nil, err
		}
	}
	b.mu.Unlock()
	if t == nil {
		return nil, errNoPage
	}
	t.mu.Lock()
	t.idle.Reset(idleTime)
	return t, nil
}

// open requires the lock.
func (b *Browser) open(session uuid.UUID) (*tab, error) {
	if b.ended {
		return nil, apperr.Unavailablef("the browser is closed")
	}
	if len(b.tabs) >= maxTabs {
		return nil, apperr.Unavailablef("%d conversations are already using the browser", len(b.tabs))
	}
	if err := b.start(context.Background()); err != nil {
		return nil, apperr.Unavailablef("%v", err)
	}
	ctx, stop := chromedp.NewContext(b.proc.ctx, chromedp.WithNewBrowserContext())
	t := &tab{ctx: ctx, stop: stop}
	err := chromedp.Listen(ctx, t.onEvent)
	if err == nil {
		_, err = chromedp.CallBrowser(ctx, cdpbrowser.SetDownloadBehavior, cdpbrowser.SetDownloadBehaviorParams{
			Behavior: cdpbrowser.SetDownloadBehaviorBehaviorDeny, BrowserContextID: chromedp.FromContext(ctx).BrowserContextID})
	}
	if err != nil {
		stop()
		return nil, apperr.Unavailablef("the browser did not open a page: %v", err)
	}
	t.idle = time.AfterFunc(idleTime, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.drop(session, t)
		if len(b.tabs) == 0 {
			b.stop()
		}
	})
	b.tabs[session] = t
	return t, nil
}

// drop requires the lock.
func (b *Browser) drop(session uuid.UUID, t *tab) {
	if b.tabs[session] == t {
		t.idle.Stop()
		t.stop()
		delete(b.tabs, session)
	}
}

// onEvent closes the dialogs that ask nothing, and hands the others to the agent. A dialog stops the
// page, so the action in course would wait for it forever.
func (t *tab) onEvent(ev any) {
	d, ok := ev.(*page.EventJavascriptDialogOpening)
	if !ok {
		return
	}
	t.talk.Lock()
	defer t.talk.Unlock()
	if d.Type == page.DialogTypeConfirm || d.Type == page.DialogTypePrompt {
		t.questions++
		t.asked = &question{fmt.Sprintf("d%d", t.questions), string(d.Type), clip(d.Message, 500)}
		if t.interrupt != nil {
			t.interrupt()
		}
		return
	}
	if d.Type == page.DialogTypeAlert {
		t.alerts = append(t.alerts, clip(d.Message, 300))
	}
	go func() {
		_, _ = chromedp.Call(t.ctx, page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: true})
	}()
}

func (t *tab) question() *question {
	t.talk.Lock()
	defer t.talk.Unlock()
	return t.asked
}

// run executes an action until it ends, ctx ends, the limit passes or the page asks something, which
// is returned as a *question. The tab survives in every case.
func run[T any](ctx context.Context, t *tab, limit time.Duration, action chromedp.Action[T]) (T, error) {
	inner, cancel := context.WithTimeout(t.ctx, limit)
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	t.talk.Lock()
	t.interrupt = cancel
	q := t.asked
	t.talk.Unlock()
	if q != nil {
		var none T
		return none, q
	}
	out, err := chromedp.Run(inner, action)
	if q := t.question(); q != nil {
		return out, q
	}
	if ctx.Err() != nil {
		// What was loading would otherwise collide with the next navigation.
		end, done := context.WithTimeout(t.ctx, 2*time.Second)
		defer done()
		_ = chromedp.Do(end, chromedp.Stop())
		return out, context.Cause(ctx)
	}
	return out, err
}

// view is a page as the agent sees it.
type view struct {
	URL      string    `json:"url"`
	Title    string    `json:"title"`
	Text     string    `json:"text"`
	Cut      bool      `json:"cut"`
	Elements []element `json:"elements"`
	More     int       `json:"more"`
}

type element struct {
	Ref   string `json:"ref"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Value string `json:"value"`
}

//go:embed snapshot.js
var snapshotJS string

func (t *tab) look(ctx context.Context) error {
	v, err := run(ctx, t, actionTime, chromedp.Evaluate[view](fmt.Sprintf("(%s)(%d, %d)", snapshotJS, maxText, maxElements)))
	if err == nil {
		t.view = v
	}
	return err
}

func (t *tab) find(ref string) (element, bool) {
	for _, e := range t.view.Elements {
		if e.Ref == ref {
			return e, true
		}
	}
	return element{}, false
}

func (t *tab) render() string {
	v := t.view
	var b strings.Builder
	fmt.Fprintf(&b, "URL: %s\nTitle: %s\n", v.URL, v.Title)
	b.WriteString(t.said())
	b.WriteString("\n" + v.Text + "\n")
	if v.Cut {
		b.WriteString("[text cut; browser_extract with a selector reads a part of the page]\n")
	}
	if len(v.Elements) > 0 {
		b.WriteString("\nElements:\n")
	}
	for _, e := range v.Elements {
		fmt.Fprintf(&b, "[%s] %s %q", e.Ref, e.Kind, e.Label)
		if e.Value != "" {
			fmt.Fprintf(&b, " = %q", e.Value)
		}
		b.WriteByte('\n')
	}
	if v.More > 0 {
		fmt.Fprintf(&b, "[%d more elements]\n", v.More)
	}
	return b.String()
}

// said returns the alerts since the last time.
func (t *tab) said() string {
	t.talk.Lock()
	defer t.talk.Unlock()
	var b strings.Builder
	for _, a := range t.alerts {
		fmt.Fprintf(&b, "Alert of the page: %s\n", a)
	}
	t.alerts = nil
	return b.String()
}

// settle waits for what an action may have started: a navigation or a change of the page. A page that
// never finishes loading is read as it is.
func (t *tab) settle(ctx context.Context) error {
	for deadline := time.Now().Add(settleTime); time.Now().Before(deadline); {
		if _, err := run(ctx, t, actionTime, chromedp.Sleep(settleStep)); err != nil {
			return err
		}
		done, err := run(ctx, t, actionTime, chromedp.Evaluate[bool](`document.readyState === "complete"`))
		if err == nil && done {
			return nil
		}
		if q := t.question(); q != nil {
			return q
		} // any other error means that the old page is gone and the new one is not there yet
	}
	return context.Cause(ctx)
}

func (t *tab) navigate(ctx context.Context, url string) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	_, err := run(ctx, t, loadTime, chromedp.Navigate(url))
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		err = nil // slow pages are read as they are
	}
	if err != nil {
		return err
	}
	return t.look(ctx)
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
