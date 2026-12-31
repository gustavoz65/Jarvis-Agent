package main

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/gustavoz65/jarvis-agent/internal/identity"
	"github.com/gustavoz65/jarvis-agent/internal/scheduler"
	"github.com/gustavoz65/jarvis-agent/internal/skills"
	"github.com/gustavoz65/jarvis-agent/internal/tui"
	"github.com/gustavoz65/jarvis-agent/internal/weather"
)

var logo = []string{
	`     ██╗ █████╗ ██████╗ ██╗   ██╗██╗███████╗`,
	`     ██║██╔══██╗██╔══██╗██║   ██║██║██╔════╝`,
	`     ██║███████║██████╔╝██║   ██║██║███████╗`,
	`██   ██║██╔══██║██╔══██╗╚██╗ ██╔╝██║╚════██║`,
	`╚█████╔╝██║  ██║██║  ██║ ╚████╔╝ ██║███████║`,
	` ╚════╝ ╚═╝  ╚═╝╚═╝  ╚═╝  ╚═══╝  ╚═╝╚══════╝`,
}

const logoWidth = 45

// orbTones go from the light in the middle to the edge.
var orbTones = lipgloss.Blend1D(8, lipgloss.Color("#CBD99C"), mossLight, moss, mossDark)

func orbFits(width, height int) bool { return width >= tui.OrbWidth+38 && height >= 24 }

// banner has the orb on the left, and on the right the name over some lines. Without room for the orb,
// only the text is left. turns is how much the orb turned.
func banner(turns float64, width, height int, text func(room int) []string) []string {
	if !orbFits(width, height) {
		return append([]string{"", "  " + accent.Render("J A R V I S"), ""}, indent(text(width-2), "  ")...)
	}
	const gap = 4
	room := width - tui.OrbWidth - gap - 3
	right := []string{accent.Render("J A R V I S")}
	if room >= logoWidth {
		right = nil
		for i, tone := range lipgloss.Blend1D(len(logo), mossLight, moss, mossDark) {
			right = append(right, lipgloss.NewStyle().Foreground(tone).Render(logo[i]))
		}
	}
	right = append(append(right, ""), text(min(room, 90))...)
	left := tui.Orb(turns, orbTones)
	out := []string{""}
	for i := range max(len(left), len(right)) {
		line := strings.Repeat(" ", 2+tui.OrbWidth+gap)
		if i < len(left) {
			line = "  " + left[i] + strings.Repeat(" ", tui.OrbWidth-ansi.StringWidth(left[i])+gap)
		}
		if i < len(right) {
			line += right[i]
		}
		out = append(out, line)
	}
	return out
}

func indent(lines []string, by string) []string {
	for i := range lines {
		lines[i] = by + lines[i]
	}
	return lines
}

// turnsEach is how far the orb goes in a frame.
const turnsEach = 0.015

// orbTurns is how long it goes on in the greeting: a terminal that was left open should not work for nothing.
const orbTurns = time.Minute

// open shows the orb while the agent starts. What it returns ends that.
func (c *chatter) open(whole bool) func() {
	if c.talk == nil {
		return func() {}
	}
	if whole {
		c.talk.locked(func() {
			c.talk.splash = func(width, height int) []string {
				return banner(float64(c.frame)*turnsEach, width, height, func(int) []string {
					return []string{muted.Render(strings.ToLower(c.label[:1]) + c.label[1:] + "…")}
				})
			}
		})
	}
	c.busy(tr("Waking up", "Acordando"))
	return sync.OnceFunc(func() {
		c.talk.locked(func() { c.talk.splash = nil })
		c.rest()
	})
}

// hello is what the conversation opens with.
type hello struct {
	name, called string
	at           string // the city
	facts        [][2]string
	today        []string
	tools        int
	drafts       int // skills that wait for the user
}

// greeting asks the agent who the user is and what waits for them.
func (c *chatter) greeting(ctx context.Context) (hello, error) {
	var me identity.User
	if err := c.api.call(ctx, http.MethodGet, "/v1/me", nil, &me); err != nil {
		return hello{}, err
	}
	var tools struct{ Data []struct{} }
	if err := c.api.call(ctx, http.MethodGet, "/v1/tools", nil, &tools); err != nil {
		return hello{}, err
	}
	h := hello{name: me.Name, called: me.Preferences[identity.Called], at: me.Preferences[identity.Place], facts: c.api.facts, tools: len(tools.Data)}
	if h.called == "" {
		h.called = tr("sir", "senhor")
	}
	if !c.rich {
		return h, nil
	}
	// The conversation opens without what follows, when it cannot be known.
	var plans struct{ Data []scheduler.Schedule }
	if c.api.call(ctx, http.MethodGet, "/v1/schedules", nil, &plans) == nil {
		slices.SortFunc(plans.Data, func(a, b scheduler.Schedule) int { return when(a).Compare(when(b)) })
		for _, p := range plans.Data {
			if at := when(p).Local(); p.Enabled && at.YearDay() == time.Now().YearDay() && at.Year() == time.Now().Year() {
				h.today = append(h.today, at.Format("15:04 ")+printable(p.Name))
			}
		}
	}
	var drafts struct{ Data []skills.Version }
	if c.api.call(ctx, http.MethodGet, "/v1/skills/versions?status=draft", nil, &drafts) == nil {
		h.drafts = len(drafts.Data)
	}
	return h, nil
}

func when(s scheduler.Schedule) time.Time {
	if s.NextRunAt == nil {
		return time.Time{}
	}
	return *s.NextRunAt
}

// welcome greets the user, who can already type. The orb turns until the first message, for a while. The
// weather may still be on its way: it joins the greeting when it comes.
func (c *chatter) welcome(ctx context.Context, version string, h hello) {
	if c.talk == nil {
		c.printf("Jarvis %s\n", version)
		for _, f := range append(append([][2]string{{tr("you", "você"), h.name}}, h.facts...), [2]string{tr("tools", "ferramentas"), fmt.Sprintf("%d · /tools", h.tools)}) {
			c.printf("  %s: %s\n", f[0], printable(f[1]))
		}
		return
	}
	line, question := hail(time.Now(), printable(h.called), rand.IntN(100)) //nolint:gosec // only varies the words
	air, known := "", h.at != ""
	text := func(room int) []string {
		out := []string{lipgloss.NewStyle().Foreground(mossLight).Bold(true).Render(line)}
		switch {
		case air != "":
			out = append(out, strings.Split(ansi.Wrap(air, room, ""), "\n")...)
		case known:
			out = append(out, muted.Render(tr("looking at the sky…", "olhando o céu…")))
		}
		out = append(out, question, "")
		return append(out, factLines(h, version, room)...)
	}
	draw := func(width, height int) []string {
		return append(banner(float64(c.frame)*turnsEach, width, height, text), "")
	}
	t := c.talk
	// settled moves the greeting to the history of the terminal, once.
	settled := sync.OnceFunc(func() {
		t.locked(func() {
			known = false
			width, height := c.measure()
			lines := draw(width-1, height)
			t.splash = nil
			t.live.Print(strings.Join(lines[:len(lines)-1], "\n") + "\n")
		})
	})
	c.settled = settled
	t.locked(func() {
		t.splash = draw
		t.example = example()
		t.status = c.status(0)
		t.live.Draw()
	})
	go func() {
		tick := time.NewTicker(frameEach)
		defer tick.Stop()
		for end := time.Now().Add(orbTurns); ; {
			select {
			case <-t.done:
				return
			case <-tick.C:
			}
			var over bool
			t.locked(func() {
				width, height := c.measure()
				over = t.splash == nil || !known && (time.Now().After(end) || !orbFits(width-1, height) || t.live.Cut())
				if !over {
					c.frame++
					t.live.Draw()
				}
			})
			if over {
				settled()
				return
			}
		}
	}()
	if h.at == "" {
		c.voice.say(ctx, "", line+" "+question)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var r weather.Report
		found := ""
		if c.api.call(ctx, http.MethodGet, "/v1/weather", nil, &r) == nil {
			found = sky(r)
		}
		t.locked(func() {
			if air, known = found, false; t.example != "" { // else somebody wrote already, and wants an answer
				c.voice.say(ctx, "", strings.Join([]string{line, found, question}, " "))
			}
		})
	}()
}

// factLines aligns what the user should know, under the greeting.
func factLines(h hello, version string, room int) []string {
	rows := slices.Clone(h.facts)
	if len(h.today) > 0 {
		rows = append(rows, [2]string{tr("today", "hoje"), strings.Join(h.today[:min(3, len(h.today))], " · ")})
	}
	if h.drafts > 0 {
		rows = append(rows, [2]string{"skills", fmt.Sprintf(tr("%d wait for your review · jarvis skill", "%d para você revisar · jarvis skill"), h.drafts)})
	}
	if h.at == "" {
		rows = append(rows, [2]string{tr("weather", "clima"), tr("/profile tells me your city", "/perfil me diz a sua cidade")})
	}
	rows = append(rows, [2]string{tr("version", "versão"), version})
	widest := 0
	for _, r := range rows {
		widest = max(widest, ansi.StringWidth(r[0]))
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = ansi.Truncate(muted.Render(r[0]+strings.Repeat(" ", widest-ansi.StringWidth(r[0])+2))+printable(r[1]), room, "…")
	}
	return out
}

// hail says hello by the clock. seed varies the words.
func hail(now time.Time, called string, seed int) (hello, question string) {
	one := func(all ...string) string { return all[seed%len(all)] }
	address := ""
	if called != "" {
		address = ", " + called
	}
	hour, day := now.Hour(), now.Weekday()
	switch {
	case hour < 5:
		early := "Olá, madrugador."
		if called == "senhora" {
			early = "Olá, madrugadora."
		}
		hello = one(tr("Up late%s?", "Madrugando%s?"), tr("Hello, night owl.", early), tr("Still up%s?", "Ainda de pé%s?"), tr("Hello%s. The house sleeps; I do not.", "Olá%s. A casa dorme; eu, não."))
		question = one(tr("What are we working on?", "No que vamos trabalhar?"), tr("How can I help at this hour?", "Em que posso ajudar a esta hora?"))
	case hour < 12:
		hello = tr("Good morning%s.", "Bom dia%s.")
		question = one(tr("What are the plans for today?", "Quais são os planos para hoje?"), tr("Where do we start?", "Por onde começamos?"), tr("What do we have today?", "O que temos para hoje?"))
		if day == time.Monday {
			question = tr("A new week. Where do we start?", "Semana nova. Por onde começamos?")
		}
	case hour < 18:
		hello = tr("Good afternoon%s.", "Boa tarde%s.")
		question = one(tr("How can I help?", "Como posso ajudar?"), tr("What is left to solve today?", "O que falta resolver hoje?"), tr("At your service.", "Às ordens."))
	default:
		hello = tr("Good evening%s.", "Boa noite%s.")
		question = one(tr("What do we do now?", "O que fazemos agora?"), tr("Anything else before the day ends?", "Algo mais antes de encerrar o dia?"), tr("How was the day?", "Como foi o dia?"))
		if day == time.Friday {
			question = tr("It is Friday. Anything else before you rest?", "É sexta-feira. Algo mais antes do descanso?")
		}
	}
	switch now.Format("01-02") {
	case "12-25":
		hello = tr("Merry Christmas%s.", "Feliz Natal%s.")
	case "01-01":
		hello = tr("Happy new year%s.", "Feliz ano novo%s.")
	}
	return strings.Replace(hello, "%s", address, 1), question
}

// sky tells the weather as one would say it.
func sky(r weather.Report) string {
	name, _, _ := strings.Cut(r.Place, ",")
	en, pt := weather.Sky(r.Now.Code)
	out := fmt.Sprintf(tr("In %s it is %.0f °C, %s.", "Em %s faz %.0f °C, %s."), printable(name), r.Now.Temperature, tr(en, pt))
	if len(r.Days) == 0 {
		return out
	}
	today := r.Days[0]
	if today.RainChance >= 60 {
		return out + fmt.Sprintf(tr(" The chance of rain today is %.0f%%.", " A chance de chuva hoje é de %.0f%%."), today.RainChance)
	}
	if math.Round(today.Max) > math.Round(r.Now.Temperature) && r.Now.Daylight {
		return out + fmt.Sprintf(tr(" Today it gets to %.0f °C.", " Hoje chega a %.0f °C."), today.Max)
	}
	return out
}

func example() string {
	all := []string{
		tr("Ask: what can you do?", "Pergunte: o que você sabe fazer?"),
		tr("Try: every day at 8, tell me the weather and what I have to do", "Experimente: todo dia às 8h, me conte o clima e o que tenho para fazer"),
		tr("Try: will it rain tomorrow?", "Experimente: vai chover amanhã?"),
		tr("Try: remember that my meeting is on Thursday at 10", "Experimente: lembra que minha reunião é quinta às 10h"),
	}
	return all[rand.IntN(len(all))] //nolint:gosec // only varies the words
}

// status is what the corner of the screen shows.
func (c *chatter) status(tokens int64) string {
	c.tokens += tokens
	var parts []string
	if c.voice != nil {
		parts = append(parts, tr("voice on", "voz ligada"))
	}
	if c.listening {
		parts = append(parts, tr("microphone on", "microfone ligado"))
	}
	if c.fullAccess {
		parts = append(parts, tr("full access", "acesso total"))
	}
	if c.tokens > 0 {
		parts = append(parts, thousands(c.tokens)+" tokens")
	}
	for _, f := range c.api.facts {
		if f[0] == tr("model", "modelo") || f[0] == tr("server", "servidor") {
			parts = append(parts, printable(f[1]))
		}
	}
	return strings.Join(parts, " · ")
}

// thousands shortens a count of tokens.
func thousands(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 1_000_000:
		return strings.Replace(fmt.Sprintf(tr("%.1fk", "%.1f mil"), float64(n)/1000), ".", tr(".", ","), 1)
	}
	return strings.Replace(fmt.Sprintf(tr("%.1fM", "%.1f mi"), float64(n)/1e6), ".", tr(".", ","), 1)
}

func (c *chatter) goodbye() {
	if c.talk == nil {
		c.printf("\n")
		return
	}
	c.settled()
	if c.session != "" {
		c.printf("\n%s\n", muted.Render(tr("  See you later. `jarvis -c` goes on from here.", "  Até logo. `jarvis -c` continua daqui.")))
		return
	}
	c.printf("\n%s\n", muted.Render(tr("  See you later.", "  Até logo.")))
}

// start shows the name of Jarvis, for the commands that are not a conversation.
func (s *screen) start(version string) {
	if !s.rich {
		s.printf("Jarvis %s\n", version)
		return
	}
	width, height := s.measure()
	for _, line := range banner(0, width-1, height, func(int) []string { return []string{muted.Render(tr("version ", "versão ") + version)} }) {
		s.printf("%s\n", line)
	}
	s.printf("\n")
}
