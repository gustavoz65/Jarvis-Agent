package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/gustavoz65/jarvis-agent/internal/board"
)

// columnName translates a column of the board.
func columnName(s board.Status) string {
	switch s {
	case board.Triage:
		return tr("To decide", "Para decidir")
	case board.Todo:
		return tr("Waiting for other cards", "Esperando outros cartões")
	case board.Scheduled:
		return tr("Scheduled", "Agendados")
	case board.Ready:
		return tr("Ready to start", "Prontos para começar")
	case board.Running:
		return tr("In progress", "Em andamento")
	case board.Blocked:
		return tr("Blocked, waiting for you", "Travados, esperando você")
	case board.Review:
		return tr("In review", "Em revisão")
	case board.Done:
		return tr("Done", "Feitos")
	}
	return string(s)
}

// cardVerbs are the actions of a person on a card, by the word typed.
var cardVerbs = map[string]board.Verb{
	"done": board.Complete, "ok": board.Complete, "feito": board.Complete,
	"redo": board.RequestChanges, "refazer": board.RequestChanges,
	"go": board.Reopen, "continuar": board.Reopen,
	"stop": board.Hold, "parar": board.Hold,
	"archive": board.Archive, "arquivar": board.Archive,
}

func boardHelp() string {
	return tr("board                     the cards\nboard 3                   one card\nboard 3 comment TEXT      leave a note\nboard 3 done [TEXT]       it is done, or approved\nboard 3 redo TEXT         the review found a problem\nboard 3 go [TEXT]         unblock it, or do it again\nboard 3 stop|archive      take it from the agent, or put it away\nboard add TITLE           a new card for the agent",
		"board                     os cartões\nboard 3                   um cartão\nboard 3 comentar TEXTO    deixa um recado\nboard 3 feito [TEXTO]     está feito, ou aprovado\nboard 3 refazer TEXTO     a revisão achou um problema\nboard 3 continuar [TEXTO] destrava, ou faz de novo\nboard 3 parar|arquivar    tira do agente, ou guarda\nboard novo TÍTULO         um cartão novo para o agente")
}

func boardCommand(ctx context.Context, env environment, args []string) error {
	f := newFlags(env, "board")
	if err := f.Parse(args); err != nil {
		return err
	}
	r, err := reach(ctx, env)
	if err != nil {
		return err
	}
	defer r.close()
	return showBoard(ctx, r, newScreen(env.out), f.Args())
}

func showBoard(ctx context.Context, r *remote, s *screen, args []string) error {
	if len(args) == 0 {
		return listBoard(ctx, r, s)
	}
	if text := strings.Join(args[1:], " "); (args[0] == "add" || args[0] == "novo") && text != "" {
		var c board.Card
		if err := r.call(ctx, http.MethodPost, "/v1/cards", map[string]string{"title": text}, &c); err != nil {
			return err
		}
		s.printf(tr("  Card %d is on the board.\n", "  O cartão %d está no quadro.\n"), c.Number)
		return nil
	}
	var number int
	if _, err := fmt.Sscanf(args[0], "%d", &number); err != nil {
		return errors.New("\n" + boardHelp())
	}
	path := fmt.Sprintf("/v1/cards/%d", number)
	if len(args) == 1 {
		return showCard(ctx, r, s, path)
	}
	text := strings.Join(args[2:], " ")
	if args[1] == "comment" || args[1] == "comentar" {
		return r.call(ctx, http.MethodPost, path+"/comments", map[string]string{"text": text}, nil)
	}
	verb, ok := cardVerbs[args[1]]
	if !ok {
		return errors.New("\n" + boardHelp())
	}
	var c board.Card
	if err := r.call(ctx, http.MethodPost, path, map[string]any{"action": verb, "text": text}, &c); err != nil {
		return err
	}
	s.printf(tr("  Card %d: %s.\n", "  Cartão %d: %s.\n"), c.Number, strings.ToLower(columnName(c.Status)))
	return nil
}

func listBoard(ctx context.Context, r *remote, s *screen) error {
	var found struct{ Data []board.Card }
	if err := r.call(ctx, http.MethodGet, "/v1/cards", nil, &found); err != nil {
		return err
	}
	if len(found.Data) == 0 {
		s.printf("%s\n", tr("  The board is empty. Ask for something to be done in the background, or use board add.", "  O quadro está vazio. Peça algo para ser feito em segundo plano, ou use board novo."))
		return nil
	}
	for _, status := range board.Statuses() {
		cards := slices.DeleteFunc(slices.Clone(found.Data), func(c board.Card) bool { return c.Status != status })
		if len(cards) == 0 {
			continue
		}
		hidden := 0
		if status == board.Done && len(cards) > 10 {
			hidden, cards = len(cards)-10, cards[:10]
		}
		s.heading(columnName(status))
		rows := make([][2]string, len(cards))
		for i, c := range cards {
			text := printable(c.Title)
			if c.Assignee == board.User {
				text += tr(" (yours)", " (seu)")
			}
			if c.Reason != "" {
				text += ": " + printable(c.Reason)
			}
			rows[i] = [2]string{fmt.Sprint(c.Number), strings.ReplaceAll(text, "\n", " ")}
		}
		s.table(rows)
		if hidden > 0 {
			s.printf(tr("  and %d more\n", "  e mais %d\n"), hidden)
		}
	}
	return nil
}

func showCard(ctx context.Context, r *remote, s *screen, path string) error {
	var d board.Details
	if err := r.call(ctx, http.MethodGet, path, nil, &d); err != nil {
		return err
	}
	s.heading(fmt.Sprintf("%d. %s", d.Number, printable(d.Title)))
	s.printf("  %s\n", columnName(d.Status))
	part := func(title, text string) {
		if text = strings.TrimSpace(printable(text)); text != "" {
			s.printf("\n  %s\n  %s\n", soft.Render(title), strings.ReplaceAll(ansi.Wrap(text, s.width()-2, ""), "\n", "\n  "))
		}
	}
	names := func(cards []board.Card) string {
		var b strings.Builder
		for _, c := range cards {
			fmt.Fprintf(&b, "%d. %s (%s)\n", c.Number, c.Title, strings.ToLower(columnName(c.Status)))
		}
		return b.String()
	}
	part(tr("What to do", "O que fazer"), d.Body)
	part(tr("Why it stopped", "Por que parou"), d.Reason)
	part(tr("Summary", "Resumo"), d.Summary)
	part(tr("Waits for", "Espera por"), names(d.Parents))
	part(tr("Unlocks", "Libera"), names(d.Children))
	var comments, files strings.Builder
	for _, e := range d.Comments {
		fmt.Fprintf(&comments, "%s, %s: %s\n", e.At.Local().Format("02/01 15:04"), e.Actor, e.Text)
	}
	for _, f := range d.Files {
		fmt.Fprintf(&files, "%s (%d bytes)\n", f.Name, f.Size)
	}
	part(tr("Comments", "Comentários"), comments.String())
	part(tr("Files", "Arquivos"), files.String())
	return nil
}
