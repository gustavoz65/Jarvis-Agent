package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// toolNames say what a tool does to who is watching. The others appear with their ID.
var toolNames = map[string][2]string{
	"agent.delegate": {"Delegate", "Delegar"}, "browser.click": {"Click", "Clicar"}, "browser.extract": {"Read the page", "Ler a página"},
	"browser.login": {"Sign in", "Entrar com login"}, "browser.look": {"Look at the page", "Olhar a página"}, "browser.navigate": {"Open a page", "Abrir página"},
	"browser.script": {"Script on the page", "Script na página"}, "browser.type": {"Type", "Digitar"}, "code.run": {"Run code", "Rodar código"},
	"connection.call": {"Use a service", "Usar serviço"}, "connection.tools": {"Look at the services", "Ver serviços"}, "device.list": {"Look at the devices", "Ver aparelhos"},
	"fs.list": {"List files", "Listar arquivos"}, "fs.patch": {"Change a file", "Alterar arquivo"}, "fs.read": {"Read a file", "Ler arquivo"},
	"fs.search": {"Search the files", "Procurar nos arquivos"}, "fs.write": {"Write a file", "Escrever arquivo"}, "image.generate": {"Create an image", "Criar imagem"},
	"memory.manage": {"Update the memory", "Atualizar memória"}, "memory.search": {"Remember", "Lembrar"}, "process.manage": {"Processes", "Processos"},
	"schedule.manage": {"Schedule", "Agendar"}, "screen.act": {"Use the screen", "Usar a tela"}, "screen.look": {"Look at the screen", "Olhar a tela"},
	"screen.open": {"Open a program", "Abrir programa"}, "session.search": {"Search the conversations", "Procurar nas conversas"},
	"skill.list": {"Look at the skills", "Ver skills"}, "skill.propose": {"Propose a skill", "Propor skill"}, "skill.view": {"Open a skill", "Abrir skill"},
	"speech.synthesize": {"Record speech", "Gravar fala"}, "terminal.run": {"Terminal", "Terminal"}, "todo.update": {"Plan", "Plano"}, "user.ask": {"Question", "Pergunta"},
	"vision.analyze": {"Look at an image", "Ver imagem"}, "weather.now": {"Weather", "Clima"}, "web.fetch": {"Read a page", "Ler página"}, "web.search": {"Search the web", "Buscar na web"},
}

// toolName reads both the ID of a tool and the name the model calls it by, with an underscore.
func toolName(tool string) string {
	id := tool
	if _, ok := toolNames[id]; !ok {
		id = strings.Replace(tool, "_", ".", 1)
	}
	if n, ok := toolNames[id]; ok {
		return tr(n[0], n[1])
	}
	if action, ok := strings.CutPrefix(id, "device."); ok {
		if a, ok := map[string]string{"turn_on": "Ligar", "turn_off": "Desligar", "shutdown": "Desligar o computador", "restart": "Reiniciar", "query": "Consultar aparelho"}[action]; ok {
			return tr(strings.ToUpper(action[:1])+strings.ReplaceAll(action[1:], "_", " "), a)
		}
	}
	return printable(tool)
}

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
			parts = append(parts, fmt.Sprintf("%s: %d", k, len(list)))
		case json.Unmarshal(fields[k], &value) == nil:
			switch v := value.(type) {
			case string, float64, bool:
				if one := strings.Join(strings.Fields(fmt.Sprint(v)), " "); one != "" && k != "note" {
					parts = append(parts, k+": "+one)
				}
			}
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return []string{muted.Render(strings.Join(parts, " · "))}
}
