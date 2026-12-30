package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// console reads what the user types. On a terminal it edits the line and remembers the previous ones;
// otherwise it reads lines, so that input can be piped.
type console struct {
	*screen
	tty   *os.File
	edit  *term.Terminal
	lines chan line
	in    io.Reader
}

type line struct {
	text string
	err  error
}

func newConsole(env environment) *console {
	c := &console{screen: newScreen(env.out), in: env.in}
	f, ok := env.in.(*os.File)
	o, okOut := env.out.(*os.File)
	if ok && okOut && term.IsTerminal(int(f.Fd())) && term.IsTerminal(int(o.Fd())) {
		c.tty = f
		c.edit = term.NewTerminal(struct {
			io.Reader
			io.Writer
		}{f, o}, "")
		c.edit.AutoCompleteCallback = complete
	}
	return c
}

func (c *console) interactive() bool { return c.tty != nil }

// ask reads an answer. It returns io.EOF when the user leaves.
func (c *console) ask(ctx context.Context, prompt string) (string, error) {
	if c.talk != nil {
		c.printf("%s\n", strings.TrimRight(prompt, " "))
		r := c.talk.put(ctx, &question{})
		if r.text != "" {
			c.printf("  %s %s\n", accent.Render("❯"), printable(r.text))
		}
		return r.text, r.err
	}
	if !c.interactive() {
		c.printf("%s", prompt)
		return c.next(ctx)
	}
	// Only the last line of the prompt belongs to the editor.
	if i := strings.LastIndexByte(prompt, '\n'); i >= 0 {
		c.printf("%s", prompt[:i+1])
		prompt = prompt[i+1:]
	}
	return c.raw(ctx, func() (string, error) {
		_ = c.edit.SetSize(c.size(), 24) // of the output: on Windows the input has no size
		c.edit.SetPrompt(prompt)
		c.edit.SetBracketedPasteMode(true)
		defer c.edit.SetBracketedPasteMode(false)
		var pasted []string
		for {
			text, err := c.edit.ReadLine()
			if errors.Is(err, term.ErrPasteIndicator) { // several lines pasted at once are one message
				pasted = append(pasted, text)
				continue
			}
			return strings.TrimSpace(strings.Join(append(pasted, text), "\n")), err
		}
	})
}

// complete finishes a command of the conversation when Tab is pressed.
func complete(text string, pos int, key rune) (string, int, bool) {
	if key != '\t' || !strings.HasPrefix(text, "/") || pos != len(text) {
		return "", 0, false
	}
	for _, c := range chatCommands() {
		if strings.HasPrefix(c[0], text) {
			return c[0], len(c[0]), true
		}
	}
	return "", 0, false
}

// secret reads an answer without showing it.
func (c *console) secret(ctx context.Context, prompt string) (string, error) {
	if !c.interactive() {
		return c.ask(ctx, prompt)
	}
	return c.raw(ctx, func() (string, error) {
		text, err := c.edit.ReadPassword(prompt)
		return strings.TrimSpace(text), err
	})
}

// raw runs read with the terminal in raw mode, and always restores it.
func (c *console) raw(ctx context.Context, read func() (string, error)) (string, error) {
	old, err := term.MakeRaw(int(c.tty.Fd()))
	if err != nil {
		return "", err
	}
	defer func() { _ = term.Restore(int(c.tty.Fd()), old) }()
	got := make(chan line, 1)
	go func() {
		text, err := read()
		got <- line{text, err}
	}()
	select {
	case <-ctx.Done(): // the program is ending, and the reader with it
		return "", ctx.Err()
	case l := <-got:
		return l.text, l.err
	}
}

// next returns the next line of a pipe. One reader serves every call, so none is lost when a call is
// interrupted.
func (c *console) next(ctx context.Context) (string, error) {
	if c.lines == nil {
		c.lines = make(chan line)
		go func() {
			defer close(c.lines)
			for r := bufio.NewReader(c.in); ; {
				text, err := r.ReadString('\n')
				if text != "" {
					c.lines <- line{text: strings.TrimSpace(text)}
				}
				if err != nil {
					return
				}
			}
		}()
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case l, ok := <-c.lines:
		if !ok {
			return "", io.EOF
		}
		return l.text, nil
	}
}
