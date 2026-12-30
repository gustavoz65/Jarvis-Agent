package main

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
)

func TestMarkdown(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ in, want string }{
		"plain":        {"Hello there", "  Hello there\n"},
		"wrap":         {"one two three four five six seven", "  one two three four\n  five six seven\n"},
		"bold":         {"a **b c** d", "  a b c d\n"},
		"italic":       {"an *odd* one", "  an odd one\n"},
		"product":      {"2 * 3 * 4", "  2 * 3 * 4\n"},
		"code":         {"run `a*b_c` now", "  run a*b_c now\n"},
		"snake":        {"user_name and __init__", "  user_name and\n  __init__\n"},
		"heading":      {"## Title\ntext", "  Title\n  text\n"},
		"not heading":  {"#tag", "  #tag\n"},
		"list":         {"- one two three four five\n- b", "  • one two three\n    four five\n  • b\n"},
		"nested":       {"- a\n  - b", "  • a\n    • b\n"},
		"numbers":      {"1. a\n10. b\n2026 was", "  1. a\n  10. b\n  2026 was\n"},
		"bold list":    {"**Note** x", "  Note x\n"},
		"fence":        {"a\n```go\nif x {\n\n  y\n}\n```\nb", "  a\n  │ if x {\n  │ \n  │   y\n  │ }\n  b\n"},
		"table":        {"| a very long header | b |\n", "  | a very long header | b |\n"},
		"empty lines":  {"a\n\nb", "  a\n\n  b\n"},
		"long word":    {"see https://example.com/a/very/long/path", "  see\n  https://example.com/a/very/long/path\n"},
		"formula":      {"a $\\frac{\\partial f}{\\partial x}$ b", "  a ∂f/∂x b\n"},
		"formula line": {"x:\n$$\nV = I \\cdot R\n$$\ny", "  x:\n      V = I · R\n  y\n"},
		"two lines":    {"$$g = \\lim_{h\\to0} A \\\\ = B$$", "      g = lim(h → 0) A\n      = B\n"},
		"price":        {"R$ 90 e $5 ou $", "  R$ 90 e $5 ou $\n"},
		"not closed":   {"custa $abc", "  custa $abc\n"},
		"cut by line":  {"$a\nb", "  $a\n  b\n"},
		"in code":      {"`$x$`", "  $x$\n"},
		"lines kept":   {"$$\ng = \\frac{a}{b}\n= c\n$$", "      g = a/b\n      = c\n"},
		"brace open":   {"$$\\frac{a}\n{b}$$", "      a/b\n"},
	} {
		for _, step := range []int{1, 3, 1000} { // however the answer is cut
			var got strings.Builder
			m := newMarkdown(20, func(s string) { got.WriteString(s) })
			for rest := c.in; rest != ""; {
				n := min(step, len(rest))
				m.add(rest[:n])
				rest = rest[n:]
			}
			m.end()
			if g := ansi.Strip(got.String()); g != c.want {
				t.Errorf("%s in steps of %d:\n%q, want\n%q", name, step, g, c.want)
			}
		}
	}
}

func TestReflowJoinsOnlyParagraphs(t *testing.T) {
	t.Parallel()
	in := "# Title\none\ntwo\n\n- item\n  goes on\n- other\n\n`cmd`\nexplained\n\n```sh\na\nb\n```\nafter\nthe code\n| a | b |\n| - | - |\n1. first\n   more\n2. second\n"
	want := "# Title\none two\n\n- item goes on\n- other\n\n`cmd` explained\n\n```sh\na\nb\n```\nafter the code\n| a | b |\n| - | - |\n1. first more\n2. second\n"
	if got := reflow(in); got != want {
		t.Errorf("got\n%q, want\n%q", got, want)
	}
}

func TestDescribeShowsEveryArgument(t *testing.T) {
	t.Parallel()
	got := ansi.Strip(strings.Join(describe([]byte(`{"path":"a.txt","content":"x\ny\u001b[2J","n":[1,2],"empty":""}`)), "\n"))
	if want := "path: a.txt\ncontent:\nx\ny\uFFFD[2J\nn: [1,2]\nempty: "; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestPick(t *testing.T) {
	t.Parallel()
	one := permissionsQuestion(false)
	many := permissionsQuestion(true)
	for _, c := range []struct {
		many bool
		in   string
		want string
	}{{false, "2", "b|"}, {true, "1, 3 1", "a,c|"}, {false, "1 2", "|1 2"}, {false, "9", "|9"}, {true, "the red one", "|the red one"}, {false, "", "|"}} {
		q := one
		if c.many {
			q = many
		}
		if a := pick(q, c.in); strings.Join(a.Choices, ",")+"|"+a.Text != c.want {
			t.Errorf("%q: %+v", c.in, a)
		}
	}
}

func permissionsQuestion(multiple bool) permissions.Question {
	return permissions.Question{Question: "Which?", Choices: []string{"a", "b", "c"}, Multiple: multiple}
}
