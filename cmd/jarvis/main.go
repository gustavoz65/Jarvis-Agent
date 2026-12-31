// Command jarvis talks to the agent and administers it. Alone it opens the conversation; words that are
// not a command are a message.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/gustavoz65/jarvis-agent/internal/app"
)

type command struct {
	usage string
	help  string
	run   func(ctx context.Context, env environment, args []string) error
}

// environment is what commands use to reach the outside, so tests can replace it.
type environment struct {
	in       io.Reader
	out, err io.Writer
	lookup   func(string) (string, bool)
	settings *settings
	waits    func(what string) // tells the user what takes long; nil when nobody looks
}

// has tells whether any of the settings has a value.
func (e environment) has(names ...string) bool {
	return slices.ContainsFunc(names, func(name string) bool { return e.value(name) != "" })
}

func (e environment) value(name string) string { v, _ := e.lookup(name); return v }

func commands() map[string]command {
	return map[string]command{
		"chat":         {"[-c] [-m MESSAGE] [-session ID]", "talk to the agent; -c continues the last conversation", chat},
		"board":        {"[CARD [ACTION TEXT]]", "show the board, a card, or act on one", interruptible(boardCommand)},
		"device":       {"[add | remove NAME]", "the computers and devices the agent controls", interruptible(deviceCommand)},
		"connection":   {"[add | refresh NAME | remove NAME]", "services the agent uses through MCP, such as Home Assistant", interruptible(connectionCommand)},
		"skill":        {"[edit [NAME]]", "the procedures the agent follows; read, change and approve them", interruptible(skillCommand)},
		"rules":        {"[remove RULE]", "what runs without asking, or never runs, because you said so", interruptible(rulesCommand)},
		"vault":        {"[add | remove NAME]", "the logins the agent may use without seeing the password", interruptible(vaultCommand)},
		"setup":        {"[PART]", "show what works and change it, or change one part, as in jarvis setup voice", setup},
		"serve":        {"[-addr HOST:PORT]", "run the API and the background work here, until stopped", interruptible(serve)},
		"update":       {"", "install the newest version over this one", interruptible(update)},
		"uninstall":    {"", "remove the command, and its data if you want", interruptible(uninstall)},
		"version":      {"", "show the version", version},
		"migrate":      {"", "apply pending database migrations", interruptible(migrate)},
		"user create":  {"-name NAME [-permissions a,b]", "create a user", interruptible(userCreate)},
		"user list":    {"", "list users", interruptible(userList)},
		"user permit":  {"-user ID -permissions a,b", "replace the tool permissions of a user", interruptible(userPermit)},
		"token issue":  {"-user ID [-name N] [-scopes a,b] [-ttl 720h]", "issue an API token (shown once)", interruptible(tokenIssue)},
		"gateway add":  {"-user ID -name NAME", "register a device gateway and print its token (shown once)", interruptible(gatewayAdd)},
		"token revoke": {"-id ID", "revoke an API token", interruptible(tokenRevoke)},
	}
}

// interruptible ends a command at the first Ctrl-C. The conversation gives it another meaning.
func interruptible(run func(context.Context, environment, []string) error) func(context.Context, environment, []string) error {
	return func(ctx context.Context, env environment, args []string) error {
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
		return run(ctx, env, args)
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	stored, err := loadSettings(os.LookupEnv)
	if err == nil {
		portuguese = speaksPortuguese(stored.lookup)
		if first := append(os.Args, "")[1]; stored.locked != nil && !slices.Contains([]string{"setup", "update", "uninstall", "help", "version"}, first) {
			err = stored.locked
		}
	}
	if err == nil {
		err = dispatch(ctx, environment{in: os.Stdin, out: os.Stdout, err: os.Stderr, lookup: stored.lookup, settings: stored}, os.Args[1:])
	}
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "jarvis:", err)
		stop()
		os.Exit(1) //nolint:gocritic // stop was called
	}
}

func dispatch(ctx context.Context, env environment, args []string) error {
	all := commands()
	if len(args) > 0 && args[0] == "skills" && (len(args) == 1 || args[1] == "edit" || args[1] == "editar") {
		args = append([]string{"skill"}, args[1:]...)
	}
	for words := min(2, len(args)); words > 0; words-- {
		if c, ok := all[strings.Join(args[:words], " ")]; ok {
			return c.run(ctx, env, args[words:])
		}
	}
	switch {
	case len(args) == 0:
		return chat(ctx, env, nil)
	case slices.Contains([]string{"help", "-h", "-help", "--help"}, args[0]):
		usage(env.err, all)
		return nil
	case strings.HasPrefix(args[0], "-"):
		return chat(ctx, env, args)
	}
	for name := range all { // half of a command is a mistake, not a message
		if strings.HasPrefix(name, args[0]+" ") {
			usage(env.err, all)
			return fmt.Errorf("unknown command %q", strings.Join(args, " "))
		}
	}
	return chat(ctx, env, []string{"-m", strings.Join(args, " ")})
}

func usage(out io.Writer, all map[string]command) {
	names := make([]string, 0, len(all))
	for n := range all {
		names = append(names, n)
	}
	slices.Sort(names)
	fmt.Fprintln(out, "usage: jarvis                 open the conversation\n       jarvis WORDS...        send one message\n       jarvis <command> [flags]")
	for _, n := range names {
		fmt.Fprintf(out, "  %-60s %s\n", strings.TrimSpace(n+" "+all[n].usage), all[n].help)
	}
}

func version(_ context.Context, env environment, _ []string) error {
	fmt.Fprintln(env.out, app.Version)
	return nil
}

func newFlags(env environment, name string) *flag.FlagSet {
	f := flag.NewFlagSet("jarvis "+name, flag.ContinueOnError)
	f.SetOutput(env.err)
	return f
}
