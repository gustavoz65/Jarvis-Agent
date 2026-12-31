package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/gustavoz65/jarvis-agent/internal/tools"
	"github.com/gustavoz65/jarvis-agent/internal/weather"
)

// argumentHint is the argument that says most about a call, on one line.
func argumentHint(args string) string {
	var fields map[string]any
	if json.Unmarshal([]byte(args), &fields) != nil {
		return ""
	}
	for _, key := range []string{"command", "path", "url", "query", "pattern", "title", "name", "device", "tool", "place", "action", "id"} {
		if v, ok := fields[key].(string); ok && v != "" {
			return strings.Join(strings.Fields(printable(v)), " ")
		}
	}
	return ""
}

func tenths(d time.Duration) string {
	return strings.Replace(fmt.Sprintf("%.1f s", d.Seconds()), ".", tr(".", ","), 1)
}

// toolDone tells that a tool ended.
func (s *screen) toolDone(tool string, c startedTool, d runEvent) {
	if !s.rich {
		if d.ErrorKind != "" {
			s.printf("· %s: %s\n", tool, d.ErrorKind)
		}
		return
	}
	mark, tail := accent.Render("●"), ""
	if d.ErrorKind == tools.KindDenied && strings.Contains(d.Result, `"the user denied`) {
		return // the user knows
	}
	if d.ErrorKind != "" {
		mark = failed.Render("●")
	}
	if took := time.Since(c.at); !c.at.IsZero() && took >= 100*time.Millisecond {
		tail = muted.Render("  " + tenths(took))
	}
	head := mark + " " + lipgloss.NewStyle().Bold(true).Render(toolName(tool))
	if hint := argumentHint(c.args); hint != "" {
		if room := s.width() - lipgloss.Width(head) - lipgloss.Width(tail) - 2; room > 8 {
			head += "  " + ansi.Truncate(hint, room, "…")
		}
	}
	s.printf("\n%s%s\n", head, tail)
	lines := plan(c.args)
	if tool != "todo.update" || len(lines) == 0 {
		lines = outcome(tool, d)
	}
	for i, line := range lines {
		sign := "    "
		if i == 0 {
			sign = "  " + muted.Render("⎿") + " "
		}
		s.printf("%s%s\n", sign, ansi.Truncate(line, s.width()-4, "…"))
	}
}

// plan draws the steps of the plan of the agent.
func plan(args string) []string {
	var a struct {
		Items []struct{ Text, Status string }
	}
	if json.Unmarshal([]byte(args), &a) != nil {
		return nil
	}
	out := make([]string, len(a.Items))
	for i, item := range a.Items {
		text := strings.Join(strings.Fields(printable(item.Text)), " ")
		switch item.Status {
		case "completed":
			out[i] = accent.Render("☒") + " " + muted.Render(text)
		case "in_progress":
			out[i] = warn.Render("◐") + " " + lipgloss.NewStyle().Bold(true).Render(text)
		case "cancelled":
			out[i] = muted.Render("☒ " + text)
		default:
			out[i] = muted.Render("☐") + " " + text
		}
	}
	return out
}

// outcome sums up a result in a few lines. The event carries only its beginning.
func outcome(tool string, d runEvent) []string {
	text := strings.TrimSpace(printable(d.Result))
	if d.ErrorKind != "" {
		var e struct{ Error, Output string }
		if json.Unmarshal([]byte(d.Result), &e) == nil && e.Error != "" {
			text = strings.TrimSpace(printable(e.Error))
		}
		first, _, _ := strings.Cut(text, "\n")
		if first == "" {
			first = d.ErrorKind
		}
		return []string{failed.Render(first)}
	}
	counted := func(en, pt string) []string {
		return []string{muted.Render(fmt.Sprintf("%d %s", d.Lines, tr(en, pt)))}
	}
	switch tool {
	case "fs.read", "web.fetch", "skill.view", "browser.look", "browser.extract", "browser.navigate", "screen.look":
		if d.Lines > 1 {
			return counted("lines", "linhas")
		}
	case "terminal.run", "code.run":
		if status, rest, ok := strings.Cut(text, "\n"); strings.HasPrefix(status, "exit code: 0") {
			if text = strings.TrimSpace(rest); !ok || text == "" {
				return []string{muted.Render(tr("done, with no output", "feito, sem saída"))}
			}
			d.Lines--
		}
	}
	if tool == "weather.now" {
		if line := forecast(text); line != "" {
			return []string{muted.Render(line)}
		}
	}
	if strings.HasPrefix(text, "{") {
		return summary(text)
	}
	const most = 4
	lines := slices.DeleteFunc(strings.Split(text, "\n"), func(l string) bool { return strings.TrimSpace(l) == "" })
	hidden := d.Lines - most
	if len(lines) > most {
		lines = lines[:most]
	} else {
		hidden = 0
	}
	for i := range lines {
		lines[i] = muted.Render(strings.ReplaceAll(lines[i], "\t", "  "))
	}
	if hidden > 0 {
		lines = append(lines, muted.Render(fmt.Sprintf(tr("… %d more lines", "… mais %d linhas"), hidden)))
	}
	return lines
}

// forecast is the weather in a line, or nothing when the result came cut.
func forecast(text string) string {
	var r weather.Report
	if json.Unmarshal([]byte(text), &r) != nil || len(r.Days) == 0 {
		return ""
	}
	en, pt := weather.Sky(r.Now.Code)
	today := r.Days[0]
	return fmt.Sprintf(tr("%.0f °C, %s · today %.0f to %.0f °C, %.0f%% chance of rain", "%.0f °C, %s · hoje de %.0f a %.0f °C, %.0f%% de chance de chuva"),
		r.Now.Temperature, tr(en, pt), today.Min, today.Max, today.RainChance)
}

// fieldWords are the Portuguese words for the fields that results have.
var fieldWords = map[string]string{
	"answers": "respostas", "bytes": "bytes", "card": "cartão", "command": "comando", "connection": "conexão", "conversations": "conversas", "created_at": "criado em",
	"description": "descrição", "detail": "detalhe", "device": "aparelho", "devices": "aparelhos", "enabled": "ligado", "exit_code": "código de saída", "from": "de",
	"height": "altura", "items": "itens", "last_run_at": "última vez", "memories": "memórias", "name": "nome", "next_run_at": "próxima vez", "observed_state": "estado",
	"output": "saída", "path": "arquivo", "processes": "processos", "prompt": "pedido", "reports": "relatórios", "saved": "gravadas", "schedule": "quando",
	"started": "início", "status": "situação", "stopped": "fim", "timezone": "fuso", "title": "título", "tool": "ferramenta", "tools": "ferramentas",
	"version": "versão", "width": "largura",
}

func fieldName(name string) string { return tr(name, cmp.Or(fieldWords[name], name)) }

// summary tells the simple values of a JSON object, and how long its lists are.
func summary(text string) []string {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &fields) != nil {
		return nil // cut, so there is nothing safe to say
	}
	var parts []string
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		var list []json.RawMessage
		var value any
		switch {
		case json.Unmarshal(fields[k], &list) == nil && list != nil:
			parts = append(parts, fmt.Sprintf("%s: %d", fieldName(k), len(list)))
		case json.Unmarshal(fields[k], &value) == nil:
			switch v := value.(type) {
			case string, float64, bool:
				one := strings.Join(strings.Fields(fmt.Sprint(v)), " ")
				switch v {
				case true:
					one = tr("yes", "sim")
				case false:
					one = tr("no", "não")
				}
				if one != "" && k != "note" && k != "id" {
					parts = append(parts, fieldName(k)+": "+one)
				}
			}
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return []string{muted.Render(strings.Join(parts, " · "))}
}
