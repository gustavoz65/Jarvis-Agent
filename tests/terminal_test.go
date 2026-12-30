package tests

import (
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/xpty"
)

// step is something that must appear on the terminal, and what the user types then.
type step struct{ see, keys string }

// terminal runs the command in a real terminal, on Windows its console. Words that are apart may come with
// movements of the cursor between them, so a step names only one word.
func (s *system) terminal(steps ...step) string {
	s.t.Helper()
	pty, err := xpty.NewPty(100, 40)
	if err != nil {
		s.t.Fatal(err)
	}
	var out logs
	cmd := exec.Command(filepath.Join(bin, "jarvis"))
	cmd.Env = append([]string{"TERM=xterm-256color", "COLORTERM=truecolor"}, s.env...)
	if err := pty.Start(cmd); err != nil {
		s.t.Fatal(err)
	}
	read := make(chan struct{})
	go func() {
		defer close(read)
		b := make([]byte, 4096)
		for {
			n, err := pty.Read(b)
			_, _ = out.Write(b[:n])
			if err != nil {
				return
			}
		}
	}()
	ended := make(chan error, 1)
	go func() { ended <- xpty.WaitProcess(s.t.Context(), cmd) }()
	defer func() {
		_ = cmd.Process.Kill()
		_ = pty.Close()
		<-read
	}()
	mark := 0
	for _, st := range steps {
		until(s.t, "the terminal shows "+st.see+" in "+strings.ToValidUTF8(out.String()[mark:], "?"), func() bool { return strings.Contains(ansi.Strip(out.String()[mark:]), st.see) })
		mark = len(out.String())
		time.Sleep(600 * time.Millisecond) // a question does not take an Enter before one could read it
		if _, err := pty.Write([]byte(st.keys)); err != nil {
			s.t.Fatal(err)
		}
	}
	select {
	case err := <-ended:
		if err != nil {
			s.t.Errorf("jarvis in a terminal: %v", err)
		}
	case <-time.After(15 * time.Second):
		s.t.Errorf("jarvis did not leave:\n%s", out.String())
	}
	return ansi.Strip(out.String())
}
