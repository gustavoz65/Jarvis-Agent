package main

import (
	"regexp"
	"strings"
	"unicode"
)

// tex turns the LaTeX of a formula into text a terminal shows: \frac{\partial f}{\partial x} becomes
// ∂f/∂x, x^2 becomes x². What it does not know loses only its backslash.
func tex(src string) string {
	p := &texParser{s: []rune(src)}
	lines := strings.Split(p.expr(0), "\n")
	out := lines[:0]
	for _, l := range lines {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// continued matches a line that goes on with the formula before it: = …, ≈ …, \leq …
var continued = regexp.MustCompile(`^\s*(=|<|>|≈|≤|≥|\\(approx|leq|le|geq|ge|neq|ne|equiv|sim|to|Rightarrow|implies|iff)\b)`)

// texLines is tex for a formula of its own lines. A line that goes on with a relation, as in a chain of
// equalities, stays a line; anything else joins the line before it, as LaTeX joins them.
func texLines(src string) string {
	var chunks []string
	var cur strings.Builder
	for _, line := range strings.Split(src, "\n") {
		open := strings.Count(cur.String(), "{") - strings.Count(cur.String(), "}")
		if cur.Len() > 0 && open == 0 && continued.MatchString(line) {
			chunks = append(chunks, cur.String())
			cur.Reset()
		}
		cur.WriteString(line + " ")
	}
	chunks = append(chunks, cur.String())
	out := chunks[:0]
	for _, c := range chunks {
		if c = tex(c); c != "" {
			out = append(out, c)
		}
	}
	return strings.Join(out, "\n")
}

type texParser struct {
	s      []rune
	i      int
	op     bool // the last thing written is an operator such as lim or ∑, whose limits are not a subscript
	spaced bool // the last thing written was a fraction or limits, which a letter after keeps apart
}

var texSymbols = map[string]string{
	"alpha": "α", "beta": "β", "gamma": "γ", "delta": "δ", "epsilon": "ε", "varepsilon": "ε", "zeta": "ζ",
	"eta": "η", "theta": "θ", "vartheta": "ϑ", "iota": "ι", "kappa": "κ", "lambda": "λ", "mu": "μ", "nu": "ν",
	"xi": "ξ", "pi": "π", "rho": "ρ", "sigma": "σ", "tau": "τ", "upsilon": "υ", "phi": "φ", "varphi": "φ",
	"chi": "χ", "psi": "ψ", "omega": "ω", "Gamma": "Γ", "Delta": "Δ", "Theta": "Θ", "Lambda": "Λ", "Xi": "Ξ",
	"Pi": "Π", "Sigma": "Σ", "Phi": "Φ", "Psi": "Ψ", "Omega": "Ω",
	"partial": "∂", "nabla": "∇", "infty": "∞", "hbar": "ℏ", "ell": "ℓ", "emptyset": "∅", "varnothing": "∅",
	"to": "→", "rightarrow": "→", "longrightarrow": "→", "Rightarrow": "⇒", "implies": "⇒", "leftarrow": "←",
	"Leftarrow": "⇐", "leftrightarrow": "↔", "Leftrightarrow": "⇔", "iff": "⇔", "mapsto": "↦",
	"cdot": "·", "times": "×", "div": "÷", "pm": "±", "mp": "∓", "ast": "∗", "star": "⋆", "circ": "∘",
	"leq": "≤", "le": "≤", "geq": "≥", "ge": "≥", "neq": "≠", "ne": "≠", "approx": "≈", "equiv": "≡",
	"sim": "∼", "simeq": "≃", "cong": "≅", "propto": "∝", "ll": "≪", "gg": "≫",
	"int": "∫", "iint": "∬", "iiint": "∭", "oint": "∮", "sum": "∑", "prod": "∏",
	"in": "∈", "notin": "∉", "ni": "∋", "subset": "⊂", "subseteq": "⊆", "supset": "⊃", "supseteq": "⊇",
	"cup": "∪", "cap": "∩", "setminus": "∖", "forall": "∀", "exists": "∃", "neg": "¬", "land": "∧",
	"wedge": "∧", "lor": "∨", "vee": "∨", "perp": "⊥", "parallel": "∥", "angle": "∠", "degree": "°",
	"ldots": "…", "dots": "…", "cdots": "⋯", "vdots": "⋮", "ddots": "⋱",
	"langle": "⟨", "rangle": "⟩", "lfloor": "⌊", "rfloor": "⌋", "lceil": "⌈", "rceil": "⌉",
	"lbrace": "{", "rbrace": "}", "vert": "|", "mid": "|", "Vert": "‖", "prime": "′",
	"quad": "  ", "qquad": "    ", "space": " ", "displaystyle": "", "textstyle": "", "limits": "", "nolimits": "",
}

// Operators whose limits the formula writes below them; a subscript there is a range, not an index.
var texOperators = map[string]string{"lim": "lim", "sum": "∑", "prod": "∏", "int": "∫", "oint": "∮", "max": "max",
	"min": "min", "sup": "sup", "inf": "inf", "liminf": "lim inf", "limsup": "lim sup", "argmax": "argmax", "argmin": "argmin"}

var texWords = map[string]bool{"sin": true, "cos": true, "tan": true, "cot": true, "sec": true, "csc": true,
	"arcsin": true, "arccos": true, "arctan": true, "sinh": true, "cosh": true, "tanh": true, "log": true,
	"ln": true, "exp": true, "det": true, "dim": true, "ker": true, "deg": true, "gcd": true, "Pr": true}

var texSets = map[rune]string{'R': "ℝ", 'N': "ℕ", 'Z': "ℤ", 'Q': "ℚ", 'C': "ℂ", 'P': "ℙ", 'H': "ℍ"}

var texAccents = map[string]rune{"vec": '\u20d7', "hat": '\u0302', "widehat": '\u0302', "bar": '\u0304',
	"overline": '\u0305', "dot": '\u0307', "ddot": '\u0308', "tilde": '\u0303', "widetilde": '\u0303'}

const (
	superFrom = "0123456789+-=()niabcdefghjklmoprstuvwxyzT'"
	superTo   = "⁰¹²³⁴⁵⁶⁷⁸⁹⁺⁻⁼⁽⁾ⁿⁱᵃᵇᶜᵈᵉᶠᵍʰʲᵏˡᵐᵒᵖʳˢᵗᵘᵛʷˣʸᶻᵀ′"
	subFrom   = "0123456789+-=()aehijklmnoprstuvx"
	subTo     = "₀₁₂₃₄₅₆₇₈₉₊₋₌₍₎ₐₑₕᵢⱼₖₗₘₙₒₚᵣₛₜᵤᵥₓ"
)

// script writes s raised or lowered when every rune has such a form, and reports whether it could.
func script(s, from, to string) (string, bool) {
	to2 := []rune(to) // from is ASCII, so its byte offsets are rune offsets
	var b strings.Builder
	for _, r := range strings.ReplaceAll(s, " ", "") {
		if r == '−' {
			r = '-'
		}
		i := strings.IndexRune(from, r)
		if i < 0 {
			return "", false
		}
		b.WriteRune(to2[i])
	}
	return b.String(), b.Len() > 0
}

// simple says whether a part of a fraction reads without parentheses.
func simple(s string) bool {
	return !strings.ContainsAny(strings.TrimSpace(s), " +-−=,/·×±")
}

func wrap(s string) string {
	if s = strings.TrimSpace(s); simple(s) {
		return s
	}
	return "(" + s + ")"
}

// Relations get a space on each side; so do binary operators between two operands.
var (
	texRelations = map[string]bool{"=": true, "≠": true, "≤": true, "≥": true, "≈": true, "≡": true, "∼": true,
		"≃": true, "≅": true, "∝": true, "→": true, "⇒": true, "⇐": true, "↔": true, "⇔": true, "↦": true,
		"<": true, ">": true, "∈": true, "∉": true, "⊂": true, "⊆": true, "⊃": true, "⊇": true}
	texBinary = map[string]bool{"+": true, "−": true, "±": true, "∓": true, "·": true, "×": true, "÷": true}
)

// operand says whether s ends with something an operator can act on.
func operand(s string) bool {
	s = strings.TrimRight(s, " ")
	if s == "" {
		return false
	}
	r := []rune(s)[len([]rune(s))-1]
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Mn, r) || strings.ContainsRune(")]}|′'!⁾₎∞", r) ||
		strings.ContainsRune(superTo+subTo, r)
}

// emit writes a piece of the formula, spacing it as LaTeX would.
func (p *texParser) emit(b *strings.Builder, piece string, frac bool) {
	switch {
	case piece == "":
		return
	case texRelations[piece]:
		piece = " " + piece + " "
	case piece == ",":
		piece = ", "
	case texBinary[piece] && operand(b.String()):
		piece = " " + piece + " "
	case frac && operand(b.String()):
		piece = " " + piece // m dv/dt, not mdv/dt
	case p.spaced && unicode.IsLetter([]rune(piece)[0]):
		piece = " " + piece // after a fraction or an operator's limits
	}
	b.WriteString(piece)
	p.spaced = frac
}

// expr reads until stop, which it consumes, or to the end. Spaces of the source mean nothing in a
// formula, as in LaTeX.
func (p *texParser) expr(stop rune) string {
	var b strings.Builder
	for p.i < len(p.s) {
		r := p.s[p.i]
		if r == stop {
			p.i++
			break
		}
		p.i++
		op := false
		switch {
		case unicode.IsSpace(r):
			continue
		case r == '{':
			p.emit(&b, p.expr('}'), false)
		case r == '\\':
			text, isOp := p.command()
			p.emit(&b, text, strings.Contains(text, "/") && !isOp)
			op = isOp
		case r == '^' || r == '_':
			wasOp := p.op
			arg := strings.TrimSpace(p.arg())
			from, to, mark := superFrom, superTo, "^"
			if r == '_' {
				from, to, mark = subFrom, subTo, "_"
			}
			switch s, ok := script(arg, from, to); {
			case ok:
				b.WriteString(s)
			case wasOp:
				b.WriteString("(" + arg + ")")
			case len([]rune(arg)) > 1:
				b.WriteString(mark + "(" + arg + ")")
			default:
				b.WriteString(mark + arg)
			}
			op = wasOp
			p.spaced = wasOp
		case r == '&':
		case r == '~':
			b.WriteByte(' ')
		case r == '-':
			p.emit(&b, "−", false)
		default:
			p.emit(&b, string(r), false)
		}
		p.op = op
	}
	return b.String()
}

// arg reads one argument: a group, a command or a rune.
func (p *texParser) arg() string {
	for p.i < len(p.s) && unicode.IsSpace(p.s[p.i]) {
		p.i++
	}
	if p.i >= len(p.s) {
		return ""
	}
	r := p.s[p.i]
	p.i++
	switch r {
	case '{':
		return p.expr('}')
	case '\\':
		text, _ := p.command()
		return text
	}
	return string(r)
}

func (p *texParser) name() string {
	start := p.i
	for p.i < len(p.s) && unicode.IsLetter(p.s[p.i]) {
		p.i++
	}
	return string(p.s[start:p.i])
}

// command reads what follows a backslash, and reports whether it is an operator with limits.
func (p *texParser) command() (string, bool) {
	if p.i >= len(p.s) {
		return "", false
	}
	if r := p.s[p.i]; !unicode.IsLetter(r) {
		p.i++
		switch r {
		case '\\':
			return "\n", false
		case ',', ';', ':', '>', ' ':
			return " ", false
		case '!':
			return "", false
		}
		return string(r), false // \{ \} \% \$ \& \_ \#
	}
	name := p.name()
	switch {
	case name == "frac" || name == "dfrac" || name == "tfrac":
		num, den := p.arg(), p.arg()
		return wrap(num) + "/" + wrap(den), false
	case name == "sqrt":
		index := ""
		if p.i < len(p.s) && p.s[p.i] == '[' {
			p.i++
			index = p.expr(']')
		}
		root := "√"
		if s, ok := script(index, superFrom, superTo); ok {
			root = s + "√"
		}
		return root + wrap(p.arg()), false
	case name == "mathbb":
		arg := p.arg()
		if rs := []rune(arg); len(rs) == 1 && texSets[rs[0]] != "" {
			return texSets[rs[0]], false
		}
		return arg, false
	case texAccents[name] != 0:
		arg := strings.TrimSpace(p.arg())
		if len([]rune(arg)) == 1 {
			return arg + string(texAccents[name]), false
		}
		return arg, false
	case name == "begin" || name == "end":
		p.arg()
		return "\n", false
	case name == "left" || name == "right" || strings.HasPrefix(name, "big") || strings.HasPrefix(name, "Big"):
		if p.i < len(p.s) && p.s[p.i] == '.' {
			p.i++
		}
		return "", false
	case texOperators[name] != "":
		return texOperators[name], true
	case texWords[name]:
		return name, false
	}
	if s, ok := texSymbols[name]; ok {
		return s, false
	}
	switch name {
	case "text", "mathrm", "textrm", "mathit", "mathbf", "textbf", "mathsf", "mathcal", "operatorname",
		"mbox", "boldsymbol", "emph", "textit":
		return p.arg(), false
	}
	return name, false
}

// display and inline find the formulas of a text, for what is not drawn as it arrives.
var (
	displayFormula = regexp.MustCompile(`(?s)\$\$(.+?)\$\$|\\\[(.+?)\\\]`)
	inlineFormula  = regexp.MustCompile(`\$([^$\s][^$\n]*?[^$\s\\]|[^$\s\d])\$(?:[^\d]|$)|\\\((.+?)\\\)`)
)

// untex replaces the formulas of a whole text with what tex makes of them.
func untex(s string) string {
	pick := func(re *regexp.Regexp, m string) string {
		g := re.FindStringSubmatch(m)
		inner, tail := g[1], ""
		if inner == "" {
			inner = g[2]
		} else if re == inlineFormula {
			tail = m[len("$"+inner+"$"):]
		}
		if re == displayFormula {
			return texLines(inner)
		}
		return tex(inner) + tail
	}
	s = displayFormula.ReplaceAllStringFunc(s, func(m string) string { return pick(displayFormula, m) })
	return inlineFormula.ReplaceAllStringFunc(s, func(m string) string { return pick(inlineFormula, m) })
}
