package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"github.com/gustavoz65/jarvis-agent/internal/skills"
)

// shelf shows the procedures the agent can follow, and lets the user read, change and approve them.
// New ones start in the conversation: the user says what they want, and the agent writes the text.
type shelf struct {
	*wizard
	api *remote
}

// book is a skill on the shelf. The user's own have a version; the others came with the program.
type book struct {
	skills.Summary
	own *skills.Version
}

func (b *book) draft() bool { return b.own != nil && b.own.Status == skills.Draft }

func skillCommand(ctx context.Context, env environment, args []string) error {
	editing := len(args) > 0 && (args[0] == "edit" || args[0] == "editar")
	if len(args) > 2 || (len(args) > 0 && !editing) {
		return errors.New(tr("\nskill                 list them, read one, approve what the agent wrote\nskill edit [NAME]     change one in your text editor\n\nTo create one, ask for it in the conversation.",
			"\nskill                  lista, lê, e aprova o que o agente escreveu\nskill editar [NOME]    muda uma no seu editor de texto\n\nPara criar uma, peça na conversa."))
	}
	r, err := reach(ctx, env)
	if err != nil {
		return err
	}
	defer r.close()
	s := &shelf{&wizard{env: env, console: newConsole(env)}, r}
	if len(args) == 2 {
		all, err := s.books(ctx)
		if err != nil {
			return err
		}
		// One in use comes before a proposal with its name.
		i := slices.IndexFunc(all, func(b *book) bool { return b.Name == args[1] && !b.draft() })
		if i < 0 {
			i = slices.IndexFunc(all, func(b *book) bool { return b.Name == args[1] })
		}
		if i < 0 {
			return fmt.Errorf(tr("there is no skill %q. `jarvis skill` lists them; to create one, ask for it in the conversation", "não há uma skill %q. `jarvis skill` lista todas; para criar uma, peça na conversa"), args[1])
		}
		return left(s.edit(ctx, all[i]))
	}
	return left(s.browse(ctx, editing))
}

// left forgives an input that ends where the user could leave.
func left(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func (s *shelf) browse(ctx context.Context, editing bool) error {
	for {
		all, err := s.books(ctx)
		if err != nil {
			return err
		}
		s.show(all)
		if f, ok := s.env.in.(*os.File); ok && !s.interactive() && term.IsTerminal(int(f.Fd())) {
			return nil // the list goes to another program, and nobody would see a question
		}
		question := tr("\nNumber to open, or Enter to leave:", "\nNúmero para abrir, ou Enter para sair:")
		if editing {
			question = tr("\nNumber to edit, or Enter to leave:", "\nNúmero para editar, ou Enter para sair:")
		}
		n, err := s.pick(ctx, question, len(all))
		if err != nil || n == 0 {
			return err
		}
		if editing {
			return s.edit(ctx, all[n-1])
		}
		if err := s.open(ctx, all[n-1]); err != nil {
			return err
		}
	}
}

// pick asks for a number up to limit. Enter is 0.
func (s *shelf) pick(ctx context.Context, question string, limit int) (int, error) {
	for {
		a, err := s.text(ctx, question, "")
		if err != nil || a == "" {
			return 0, err
		}
		if n, err := strconv.Atoi(strings.TrimSuffix(a, ".")); err == nil && n > 0 && n <= limit {
			return n, nil
		}
		s.say(tr("Answer with a number from 1 to %d, or only Enter.", "Responda com um número de 1 a %d, ou só Enter."), limit)
	}
}

// books lists the proposals first, then the user's own, then what came with the program.
func (s *shelf) books(ctx context.Context) ([]*book, error) {
	var versions struct{ Data []skills.Version }
	if err := s.api.call(ctx, http.MethodGet, "/v1/skills/versions", nil, &versions); err != nil {
		return nil, err
	}
	var available struct{ Data []skills.Summary }
	if err := s.api.call(ctx, http.MethodGet, "/v1/skills", nil, &available); err != nil {
		return nil, err
	}
	var out, own, bundled []*book
	inUse := map[string]*skills.Version{}
	for i := range versions.Data {
		switch v := &versions.Data[i]; v.Status {
		case skills.Draft:
			out = append(out, &book{skills.Summary{Name: v.Name, Description: v.Description, Origin: v.Origin}, v})
		case skills.Active:
			inUse[v.Name] = v
		}
	}
	for _, a := range available.Data {
		if v := inUse[a.Name]; v != nil {
			own = append(own, &book{a, v})
		} else {
			bundled = append(bundled, &book{a, nil})
		}
	}
	return slices.Concat(out, own, bundled), nil
}

func (s *shelf) show(all []*book) {
	widest, section := 0, ""
	for _, b := range all {
		widest = max(widest, lipgloss.Width(b.Name))
	}
	for i, b := range all {
		title := tr("They came with Jarvis", "Vieram com o Jarvis")
		if b.draft() {
			title = tr("Waiting for your review", "Esperando a sua revisão")
		} else if b.own != nil {
			title = tr("Yours", "Suas")
		}
		if title != section {
			section = title
			s.heading(title)
		}
		number, name := fmt.Sprintf("%4d. ", i+1), printable(b.Name)
		about := printable(b.Description)
		if b.draft() && slices.ContainsFunc(all, func(o *book) bool { return o.Name == b.Name && !o.draft() }) {
			about = tr("(in place of the one in use) ", "(no lugar da que está em uso) ") + about
		} else if b.Replaces {
			about = tr("(changed by you) ", "(mudada por você) ") + about
		}
		if room := s.size() - len(number) - widest - 3; s.rich && room > 10 {
			about = ansi.Truncate(about, room, "…")
		}
		s.say("%s%s%s  %s", muted.Render(number), name, strings.Repeat(" ", widest-lipgloss.Width(name)), muted.Render(about))
	}
	s.say("\n%s", muted.Render(tr("To create one, ask in the conversation: \"create a skill for…\"", "Para criar uma, peça na conversa: \"cria uma skill para…\"")))
}

// content gets the text of a skill.
func (s *shelf) content(ctx context.Context, b *book) (string, error) {
	if b.own != nil {
		err := s.api.call(ctx, http.MethodGet, versionPath(b.own), nil, b.own)
		return b.own.Content, err
	}
	var d skills.Document
	err := s.api.call(ctx, http.MethodGet, "/v1/skills/text?name="+url.QueryEscape(b.Name), nil, &d)
	return d.Content, err
}

func versionPath(v *skills.Version) string {
	return fmt.Sprintf("/v1/skills/%s/versions/%d", v.SkillID, v.Number)
}

func (s *shelf) open(ctx context.Context, b *book) error {
	content, err := s.content(ctx, b) // nobody agrees with a text without seeing it
	if err != nil {
		return err
	}
	s.heading(printable(b.Name))
	s.say("%s", printable(b.Description))
	if b.draft() && b.own.Reason != "" {
		s.say(muted.Render(tr("Why it proposes this: %s", "Por que ele propõe isto: %s")), printable(b.own.Reason))
	}
	s.say("")
	if s.rich {
		m := newMarkdown(s.width(), func(text string) { s.printf("%s", text) })
		m.add(reflow(printable(content)))
		m.end()
	} else {
		s.say("%s", printable(content))
	}
	s.say("")
	type step struct {
		label string
		do    func(context.Context, *book) error
	}
	edit := step{tr("Edit", "Editar"), s.edit}
	var steps []step
	switch {
	case b.draft():
		steps = []step{{tr("Let it use this", "Deixar ele usar"), s.approve}, edit, {tr("Refuse", "Recusar"), s.refuse}}
	case b.Replaces:
		steps = []step{edit, {tr("Go back to the one that came with Jarvis", "Voltar para a que veio com o Jarvis"), s.retire}}
	case b.own != nil:
		steps = []step{edit, {tr("Stop using it", "Parar de usar"), s.retire}}
	default:
		steps = []step{edit}
	}
	labels := make([]string, len(steps))
	for i := range steps {
		labels[i] = steps[i].label
	}
	s.options(labels)
	n, err := s.pick(ctx, tr("Number, or Enter to go back:", "Número, ou Enter para voltar:"), len(steps))
	if err != nil || n == 0 {
		return err
	}
	return steps[n-1].do(ctx, b)
}

func (s *shelf) decide(ctx context.Context, b *book, decision string) error {
	return s.api.call(ctx, http.MethodPost, versionPath(b.own), map[string]string{"decision": decision}, nil)
}

func (s *shelf) approve(ctx context.Context, b *book) error {
	if err := s.decide(ctx, b, "approve"); err != nil {
		return err
	}
	s.fromNow()
	return nil
}

func (s *shelf) refuse(ctx context.Context, b *book) error { return s.decide(ctx, b, "reject") }

func (s *shelf) retire(ctx context.Context, b *book) error {
	if err := s.api.call(ctx, http.MethodDelete, "/v1/skills/"+b.own.SkillID.String(), nil, nil); err != nil {
		return err
	}
	s.fromNow()
	return nil
}

func (s *shelf) fromNow() {
	s.say("%s", tr("Done. It counts from the next conversation on.", "Pronto. Vale a partir da próxima conversa."))
}

// edit opens the text in the editor of the user and stores what comes back as their version. Of what
// came with the program this makes a copy, which an update does not touch.
func (s *shelf) edit(ctx context.Context, b *book) error {
	content, err := s.content(ctx, b)
	if err != nil {
		return err
	}
	before, err := skills.Format(b.Description, content)
	if err != nil {
		return err
	}
	program, err := editor(s.env)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "jarvis-")
	if err != nil {
		return err
	}
	file := filepath.Join(dir, b.Name+".md")
	if err := os.WriteFile(file, before, 0o600); err != nil {
		return err
	}
	s.say(tr("It opens in %s. The line description says when to use the skill: it is all Jarvis sees before opening it. Save and close to store.",
		"Vai abrir em %s. A linha description diz quando usar a skill: é só ela que o Jarvis vê antes de abrir. Salve e feche para guardar."), program[0])
	for {
		after, err := s.edited(ctx, program, file, before)
		if err != nil {
			return s.keep(file, err)
		}
		if after == nil {
			_ = os.RemoveAll(dir)
			s.say("%s", tr("It stays as it was.", "Ficou como estava."))
			return nil
		}
		if err = s.store(ctx, b, after); err == nil {
			_ = os.RemoveAll(dir)
			s.fromNow()
			return nil
		}
		s.failed(err)
		again, err := s.yes(ctx, tr("Open it again?", "Abrir de novo?"), true)
		if err != nil || !again {
			return s.keep(file, err)
		}
		before = nil // what was refused may be sent again
	}
}

// keep tells where the text is when it was not stored.
func (s *shelf) keep(file string, err error) error {
	s.say(tr("It was not stored. Your text is in %s", "Não foi guardada. O seu texto está em %s"), file)
	return err
}

// edited runs the editor and returns the new text, or nil when nothing changed. Some editors return
// at once and stay open, so the user may still say when they are done.
func (s *shelf) edited(ctx context.Context, program []string, file string, before []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, program[0], append(program[1:], file)...) //nolint:gosec // the editor the user chose
	if s.interactive() {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = s.tty, s.env.out, s.env.err
	}
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s: %w", program[0], err)
	}
	after, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(after, before) {
		return after, err
	}
	saved, err := s.yes(ctx, tr("Nothing changed. If the editor is still open, save there and answer y. Did you change it?", "Nada mudou. Se o editor ainda está aberto, salve nele e responda s. Você mudou?"), false)
	if err != nil && !errors.Is(err, io.EOF) || !saved {
		return nil, left(err)
	}
	if after, err = os.ReadFile(file); err != nil || bytes.Equal(after, before) {
		return nil, err
	}
	return after, nil
}

func (s *shelf) store(ctx context.Context, b *book, text []byte) error {
	description, content, err := skills.Parse(text)
	if err != nil {
		return fmt.Errorf(tr("the top must stay as it was, with the description between two lines of ---: %w", "o começo precisa ficar como estava, com a description entre duas linhas de ---: %w"), err)
	}
	if err := s.api.call(ctx, http.MethodPost, "/v1/skills", map[string]string{"name": b.Name, "description": description, "content": content}, nil); err != nil {
		return err
	}
	if b.draft() {
		return s.refuse(ctx, b) // the user's text took the place of the proposal
	}
	return nil
}

// editor finds the program to edit text with.
func editor(env environment) ([]string, error) {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		if v := env.value(name); v != "" {
			if _, err := exec.LookPath(v); err == nil { // a path may have spaces
				return []string{v}, nil
			}
			return strings.Fields(v), nil
		}
	}
	if runtime.GOOS == "windows" {
		return []string{"notepad"}, nil
	}
	for _, name := range []string{"nano", "vim", "vi"} {
		if _, err := exec.LookPath(name); err == nil {
			return []string{name}, nil
		}
	}
	return nil, errors.New(tr("no text editor was found; say which one in the variable EDITOR", "nenhum editor de texto foi encontrado; diga qual na variável EDITOR"))
}
