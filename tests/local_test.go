package tests

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/gustavoz65/jarvis-agent/internal/backup"
	"github.com/gustavoz65/jarvis-agent/internal/testdb"
	"github.com/gustavoz65/jarvis-agent/internal/testllm"
)

// skills reads, approves, changes and leaves procedures, with an editor that is this test.
func (s *system) skills() {
	s.t.Helper()
	editor, err := os.Executable()
	if err != nil {
		s.t.Fatal(err)
	}
	before := s.env
	defer func() { s.env = before }()
	edit := func(old, replacement, stdin string, args ...string) string {
		s.env = append(slices.Clone(before), "EDITOR="+editor, "JARVIS_TEST_EDIT="+old+"=>"+replacement, "TMPDIR="+s.t.TempDir())
		return s.cli(stdin, args...)
	}
	list := s.cli("teach yourself\n/quit\n") + s.cli("", "skill")
	if !strings.Contains(list, "Waiting for your review\n   1. water-plants") || !strings.Contains(list, "They came with Jarvis") || strings.Contains(list, "Yours") {
		s.t.Errorf("a proposed skill: %s", list)
	}
	for _, name := range []string{"github", "pesquisa-com-fontes", "rotinas-da-casa", "revisao-da-semana"} {
		if !strings.Contains(list, ". "+name+" ") {
			s.t.Errorf("%s did not come with the program", name)
		}
	}
	if out := s.cli("9999\n1\n\n\n", "skill"); !strings.Contains(out, "Only in the morning.") || !strings.Contains(out, "it repeats") || strings.Count(out, "Waiting for your review") != 2 {
		s.t.Errorf("a skill that was read and not approved: %s", out)
	}
	if out := edit("morning", "evening", "1\n2\n\n", "skill"); !strings.Contains(out, "It counts from the next conversation on") || strings.Count(out, "Waiting for your review") != 1 || !strings.Contains(out, "Yours\n   1. water-plants") {
		s.t.Errorf("a proposal changed by the user: %s", out)
	}
	if out := s.cli("1\n\n\n", "skill"); !strings.Contains(out, "Only in the evening.") {
		s.t.Errorf("the changed text: %s", out)
	}
	if out := edit("not there", "", "", "skill", "edit", "water-plants"); !strings.Contains(out, "It stays as it was") {
		s.t.Errorf("nothing changed: %s", out)
	}
	if out := edit("description: How to water", "description:", "n\n", "skill", "editar", "water-plants"); !strings.Contains(out, "That did not work") || !strings.Contains(out, "Your text is in") {
		s.t.Errorf("a text without a description: %s", out)
	}
	s.cli("teach yourself\n/quit\n")
	if out := s.cli("1\n1\n1\n2\n\n", "skill"); strings.Count(out, "It counts from the next conversation on") != 2 || strings.Count(out, "(in place of the one in use)") != 1 || strings.Count(out, ". water-plants  ") != 3 {
		s.t.Errorf("a new version, approved, and then not used any more: %s", out)
	}
	if out := edit("# GitHub", "# My GitHub", "", "skills", "edit", "github") + s.cli("1\n2\n\n", "skill"); !strings.Contains(out, "(changed by you)") || !strings.Contains(out, "# My GitHub") || strings.Count(out, "(changed by you)") != 1 {
		s.t.Errorf("a skill of the program, changed and then back: %s", out)
	}
	if _, errOut, err := s.try("", "skill", "edit", "nothing"); err == nil || !strings.Contains(errOut, "there is no skill") {
		s.t.Errorf("a skill that does not exist: %v %s", err, errOut)
	}
	if _, errOut, err := s.try("", "skill", "new"); err == nil || !strings.Contains(errOut, "ask for it in the conversation") {
		s.t.Errorf("a command that does not exist: %v %s", err, errOut)
	}
}

// portuguese reads the tools and an approval in the language of the user. What a tool says of itself is
// written for the model, in English, so none of it may be left.
func (s *system) portuguese() {
	s.t.Helper()
	before := s.env
	defer func() { s.env = before }()
	list := func(language string) (names, abouts []string) {
		s.env = append(slices.Clone(before), "JARVIS_LANG="+language)
		for line := range strings.Lines(s.cli("/tools\n/quit\n")) {
			if name, about, ok := strings.Cut(strings.TrimSpace(line), "  "); ok {
				names, abouts = append(names, name), append(abouts, strings.TrimSpace(about))
			}
		}
		return names, abouts
	}
	_, english := list("en")
	names, abouts := list("pt")
	if len(names) < 30 || len(names) != len(english) || !slices.Contains(names, "Escrever arquivo") || !slices.Contains(names, "Criar cartão") {
		s.t.Errorf("tools in Portuguese: %q", names)
	}
	for i, about := range abouts {
		if strings.Contains(names[i], ".") || slices.Contains(english, about) {
			s.t.Errorf("a tool that is not in Portuguese: %s, %s. Its words belong in cmd/jarvis/wording.go", names[i], about)
		}
	}
	if out := s.cli("write a note\nn\n/quit\n"); !strings.Contains(out, "quer rodar (esta ação muda alguma coisa)") {
		s.t.Errorf("an approval in Portuguese: %s", out)
	}
}

// backups copies everything to a file, brings it back over other data and to an empty database, and forgets.
func (s *system) backups(dir, database string) {
	s.t.Helper()
	files := func() []string {
		found, err := filepath.Glob(filepath.Join(dir, "*"))
		if err != nil {
			s.t.Fatal(err)
		}
		return found
	}
	s.cli("", "remember", "the", "blue", "door")
	if out := s.cli("1\n", "setup", "backup"); !strings.Contains(out, "Copied: "+dir) || strings.Contains(out, "Stored in") {
		s.t.Errorf("a copy: %s", out)
	}
	s.cli("", "something", "later")
	if out := s.cli("2\n1\ny\n", "setup", "backup"); !strings.Contains(out, "What is in the copy takes their place") || strings.Count(out, "Copied: ") != 1 || !strings.Contains(out, "Back: 0 memories and ") {
		s.t.Errorf("bringing it back: %s", out)
	}
	if out := s.cli("", "-c", "and now?"); !strings.Contains(out, "Continuing: remember the blue door") {
		s.t.Errorf("after bringing it back: %s", out)
	}
	if out := strings.Join(strings.Fields(s.cli("\n", "setup")), " "); !strings.Contains(out, "✓ Backup every day · last one ") {
		s.t.Errorf("the panel: %s", out)
	}

	broken := filepath.Join(s.t.TempDir(), "broken.gz")
	raw, err := os.ReadFile(files()[0])
	if err != nil {
		s.t.Fatal(err)
	}
	write(s.t, broken, string(raw[:len(raw)/2]), 0o600)
	other := strconv.Itoa(len(files()) + 1)
	if out, errOut, err := s.try("2\n"+other+"\n\""+broken+"\"\ny\n", "setup", "backup"); err == nil || !strings.Contains(errOut, "Nothing was changed") {
		s.t.Errorf("a damaged file: %v %s %s", err, out, errOut)
	}
	if out := s.cli("", "-c", "still there?"); !strings.Contains(out, "Continuing: remember the blue door") {
		s.t.Errorf("after a damaged file: %s", out)
	}

	// The database was lost: a new one gets the last copy, and its user.
	if out := s.cli("1\n", "setup", "backup") + s.cli("2\n"+testdb.Empty(s.t)+"\n\n", "setup", "database"); !strings.Contains(out, "This database is empty, and there is a backup of ") || !strings.Contains(out, "You are Ana") {
		s.t.Errorf("a new database: %s", out)
	}
	if out := s.cli("", "-c", "and here?"); !strings.Contains(out, "Continuing: remember the blue door") {
		s.t.Errorf("in the new database: %s", out)
	}
	if out := s.cli("2\n"+database+"\n", "setup", "database"); strings.Contains(out, "is empty") {
		s.t.Errorf("back to the first database: %s", out)
	}

	// On a server the settings come from the environment, and there is no file to store any.
	before := s.env
	s.env = append(slices.Clone(before), "DATABASE_URL="+database, "JARVIS_CONFIG="+filepath.Join(s.t.TempDir(), "none", "config.env"), "JARVIS_BACKUP_DIR="+s.t.TempDir())
	if out := s.cli("1\n", "setup", "backup"); !strings.Contains(out, "Copied: ") || strings.Contains(out, "Stored in") || strings.Contains(out, "another folder") {
		s.t.Errorf("a copy on a server: %s", out)
	}
	s.env = before

	if out := s.cli("/forget\ny\n/quit\n"); strings.Contains(out, "could not be erased") || !strings.Contains(out, "Erased: ") {
		s.t.Errorf("forgetting: %s", out)
	}
	left := files()
	if len(left) != 1 {
		s.t.Fatalf("copies after forgetting: %q", left)
	}
	if err := backup.Read(left[0], func(r io.Reader) error {
		text, err := io.ReadAll(r)
		if strings.Contains(string(text), "blue door") || !strings.Contains(string(text), "Dr. Ana") {
			s.t.Errorf("the copy after forgetting: %s", text)
		}
		return err
	}); err != nil {
		s.t.Error(err)
	}
}

// TestOneMachine installs and uses Jarvis with nothing but the command, as a person does.
func TestOneMachine(t *testing.T) {
	m := testllm.New(t, func(r testllm.Request) testllm.Reply {
		if last := r.Last(); last.Role == "tool" {
			return testllm.Say("Saved: %s", last.Content)
		} else if strings.Contains(last.Content, "note") {
			return testllm.Use("fs_write", map[string]any{"path": "note.txt", "content": "hi"})
		} else if strings.Contains(last.Content, "command") {
			return testllm.Use("terminal_run", map[string]any{"command": "echo made by a shell | tee made.txt"})
		} else if strings.Contains(last.Content, "lamp") {
			return testllm.Use("device_turn_on", map[string]any{"device": "lamp"})
		} else if strings.Contains(last.Content, "teach") {
			return testllm.Use("skill_propose", map[string]any{"name": "water-plants", "description": "How to water", "content": "# Water\n\nOnly in the morning.", "reason": "it repeats"})
		} else if strings.Contains(last.Content, "gate") {
			return testllm.Use("connection_call", map[string]any{"connection": "house", "tool": "open_gate"})
		} else if strings.Contains(last.Content, "what are you for") {
			return testllm.Say("%s", r.Messages[0].Content)
		} else if strings.Contains(last.Content, "weather") {
			return testllm.Use("weather_now", map[string]any{})
		} else if last.Content == "good morning" {
			return testllm.Say("It is %s for %s", r.Last().Now, r.System()[strings.Index(r.System(), "Preference called"):])
		}
		return testllm.Say("heard %d words", len(strings.Fields(r.Last().Content)))
	})
	sky := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/search" {
			_, _ = io.WriteString(w, `{"results":[{"name":"Cuiabá","latitude":-15.6,"longitude":-56.1,"country_code":"BR","timezone":"America/Cuiaba","country":"Brasil","admin1":"Mato Grosso"}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"current":{"time":"2026-12-29T22:30","temperature_2m":27,"weather_code":0},
			"daily":{"time":["2026-12-29"],"weather_code":[51],"temperature_2m_max":[35.2],"temperature_2m_min":[24],"precipitation_probability_max":[27]}}`)
	}))
	defer sky.Close()
	home := t.TempDir()
	config, workspace := filepath.Join(home, "settings", "config.env"), filepath.Join(home, "files")
	s := &system{t: t, env: []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "LOCALAPPDATA=" + home, "SystemRoot=" + os.Getenv("SystemRoot"),
		"JARVIS_CONFIG=" + config, "JARVIS_KEYCHAIN=off", "JARVIS_LANG=en", "JARVIS_WEATHER_URL=" + sky.URL}}
	answers := []string{"1", testdb.Empty(t), "3", m.URL, "test-key", "some-model", "y", "spare-model", workspace, "y", "n", "4", "n", "n", "Ana", "Dr. Ana", "cuiaba", ""}
	if exec.Command("docker", "info").Run() == nil || exec.Command("bwrap", "--version").Run() == nil {
		answers = slices.Insert(answers, 11, "n") // scripts, only offered where they can be isolated
	}
	if runtime.GOOS == "windows" {
		answers = slices.Insert(answers, len(answers)-5, "n") // the screen
	}

	if _, errOut, err := s.try("", "hello"); err == nil || !strings.Contains(errOut, "jarvis setup") {
		t.Fatalf("without configuration: %v %s", err, errOut)
	}
	if out, errOut, err := s.try("1\nnot a database\n", "setup"); err == nil || !strings.Contains(out, "did not work") || !strings.Contains(errOut, "nothing was stored") {
		t.Errorf("abandoned setup: %v %s %s", err, out, errOut)
	}
	if _, err := os.Stat(config); err == nil {
		t.Error("an abandoned setup stored something")
	}
	out := s.cli(strings.Join(answers, "\n"), "setup")
	if !strings.Contains(out, "The model answered") || strings.Contains(out, "test-key") {
		t.Fatalf("setup: %s", out)
	}
	if info, err := os.Stat(config); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != fs.FileMode(0o600) {
		t.Errorf("settings: %v %v", info, err)
	}

	if !strings.Contains(out, "Cuiabá, Mato Grosso, Brasil. In Cuiabá it is 27 °C, clear sky.") {
		t.Errorf("the city: %s", out)
	}

	// With something stored, the setup shows what works, and changes one part alone.
	stored, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if out := strings.Join(strings.Fields(s.cli("\n", "setup")), " "); strings.Count(out, "✓") != 8 || !strings.Contains(out, "✓ Reserve model another service · spare-model") || !strings.Contains(out, "✓ Model another service · some-model") || !strings.Contains(out, "✓ You Ana · Dr. Ana · Cuiabá") || !strings.Contains(out, "– Voice off") {
		t.Errorf("what is configured: %s", out)
	}
	alter := func(change string) {
		t.Helper()
		db, err := pgx.Connect(t.Context(), answers[1])
		if err == nil {
			_, err = db.Exec(t.Context(), "UPDATE schema_migrations SET checksum = "+change+" WHERE name = '0001_identity.sql'")
			_ = db.Close(t.Context())
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	alter("reverse(checksum)")
	if out := strings.Join(strings.Fields(s.cli("\n", "setup")), " "); !strings.Contains(out, "✗ Database") || !strings.Contains(out, "this version of Jarvis cannot use it") {
		t.Errorf("a database it cannot use: %s", out)
	}
	alter("reverse(checksum)")
	if out := s.cli("2\n\n\n\n\n\n\n", "setup"); !strings.Contains(out, "[some-model]") || !strings.Contains(out, "The model answered") || strings.Contains(out, "PostgreSQL") {
		t.Errorf("only the model: %s", out)
	}
	if out := s.cli("y\n", "setup", "browser"); !strings.Contains(out, "Stored in") || strings.Contains(out, "✓") {
		t.Errorf("only the browser: %s", out)
	}
	if out := s.cli("", "user", "list"); !strings.Contains(out, "browser:use") {
		t.Errorf("the user may not use what the setup turned on: %s", out)
	}
	s.cli("n\n", "setup", "browser")
	if now, err := os.ReadFile(config); err != nil || !bytes.Equal(now, stored) {
		t.Errorf("after changing one part and changing it back: %v\n%s\n%s", err, stored, now)
	}

	if out := s.cli("", "what", "time", "is", "it"); out != "heard 4 words\n" {
		t.Errorf("words as a message: %q", out)
	}
	if out := s.cli("", "-c", "and now?"); !strings.Contains(out, "Continuing: what time is it") || !strings.Contains(out, "heard 2 words") {
		t.Errorf("continued: %q", out)
	}
	if out := s.cli("/tools\nwrite a note\ny\n/quit\n"); !strings.Contains(out, "some-model") || !strings.Contains(out, "fs.write") || !strings.Contains(out, "Saved") {
		t.Errorf("conversation: %s", out)
	}
	s.portuguese()
	if b, _ := os.ReadFile(filepath.Join(workspace, "note.txt")); string(b) != "hi" {
		t.Errorf("note: %q", b)
	}
	if out := s.cli("run a command\ny\n/quit\n"); !strings.Contains(out, "exit code: 0") {
		t.Errorf("command: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(workspace, "made.txt")); string(b) != "made by a shell\n" {
		t.Errorf("the command wrote %q", b)
	}
	if out := s.cli("", "good morning"); !strings.Contains(out, "(-04:00) for Preference called: Dr. Ana\n") || !strings.Contains(out, "Preference time_zone: America/Cuiaba") {
		t.Errorf("a greeting: %s", out)
	}
	if out := s.cli("", "how is the weather"); !strings.Contains(out, `"place":"Cuiabá, Mato Grosso, Brasil"`) || !strings.Contains(out, `"sky":"clear sky"`) {
		t.Errorf("the weather of the user: %s", out)
	}
	if err := os.Remove(filepath.Join(workspace, "note.txt")); err != nil {
		t.Error(err)
	}
	screen := s.terminal(step{"Cuiabá", "write a note\r"}, step{"1. Yes", "\x1b[B\x1b[A\r"}, step{"Saved", "/he"}, step{"/help", "\r"}, step{"/forget", "\x03"}, step{"again", "\x03"})
	if b, _ := os.ReadFile(filepath.Join(workspace, "note.txt")); string(b) != "hi" || !strings.Contains(screen, "In Cuiabá it is 27 °C") || !strings.Contains(screen, "jarvis -c") {
		t.Errorf("the conversation in a terminal wrote %q:\n%s", b, screen)
	}
	if out := s.cli("", "board", "add", "water", "the", "plants") + s.cli("", "board") + s.cli("", "board", "1", "comment", "the", "red", "ones") + s.cli("", "board", "1"); !strings.Contains(out, "Card 1 is on the board") ||
		!strings.Contains(out, "  1  water the plants") || !strings.Contains(out, "user: the red ones") {
		t.Errorf("board: %s", out)
	}
	if out := s.cli("/board 1 archive\n/board\n/quit\n"); !strings.Contains(out, "The board is empty") {
		t.Errorf("board in the conversation: %s", out)
	}
	if out := s.cli("", "what are you for"); !strings.Contains(out, "jarvis device add") || !strings.Contains(out, "using a real browser") || strings.Contains(out, "running commands,") {
		t.Errorf("the agent does not know what it can do: %s", out)
	}
	s.backups(filepath.Join(filepath.Dir(config), "backups"), answers[1])
	if out := s.cli("/forget\nn\n/forget\ny\n/quit\n") + s.cli("/forget\ny\n/quit\n"); strings.Count(out, "Erased: ") != 2 || !strings.Contains(out, "Erased: 0 memories and 0 conversations.") {
		t.Errorf("forgetting: %s", out)
	}
	var lit atomic.Bool
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			lit.Store(true)
		}
		_, _ = fmt.Fprintf(w, `{"state":%q}`, map[bool]string{true: "on", false: "off"}[lit.Load()])
	}))
	defer relay.Close()
	if out := s.cli("3\nlamp\n"+relay.URL+"\n", "device", "add"); !strings.Contains(out, "Open a new conversation") {
		t.Errorf("adding a device: %s", out)
	}
	if out := s.cli("turn on the lamp\ny\n/quit\n") + s.cli("", "device"); !lit.Load() || !strings.Contains(out, "device.turn_on") || !strings.Contains(out, "lamp  see if it is on, turn on, turn off") {
		t.Errorf("the lamp is on: %v\n%s", lit.Load(), out)
	}
	if out := s.cli("turn on the lamp\nalways\nthe lamp again\n/quit\n") + s.cli("", "rules") + s.cli("", "rules", "remove", "device.turn_on:lamp") + s.cli("", "rules"); strings.Count(out, "Allow?") != 1 ||
		!strings.Contains(out, "device.turn_on:lamp  Turn on · runs without asking") || !strings.Contains(out, "No rule.") {
		t.Errorf("allowed from now on: %s", out)
	}
	if out := s.cli("", "what are you for"); !strings.Contains(out, `"lamp": switch`) {
		t.Errorf("the agent does not know the lamp: %s", out)
	}
	s.cli("", "device", "remove", "lamp")
	s.skills()
	house := mcp.NewServer(&mcp.Implementation{Name: "house", Version: "1"}, nil)
	mcp.AddTool(house, &mcp.Tool{Name: "open_gate", Description: "Open the gate."}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "the gate is open"}}}, nil, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return house }, nil)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer the-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer service.Close()
	if out := s.cli(service.URL+"\n2\nthe-token\nMy House\nhouse\ny\n", "connection", "add") + s.cli("", "connection"); !strings.Contains(out, "house is connected, with 1 tools") || !strings.Contains(out, "open_gate  asks first") ||
		!strings.Contains(out, "house  "+service.URL) || strings.Contains(out, "the-token") {
		t.Errorf("connecting a service: %s", out)
	}
	if out := s.cli("open the gate\nalways\nthe gate again\n/quit\n") + s.cli("", "rules"); strings.Count(out, "Allow?") != 1 || strings.Count(out, "the gate is open") != 2 || !strings.Contains(out, "connection.call:house/open_gate") {
		t.Errorf("using a service: %s", out)
	}
	if out := s.cli("", "connection", "refresh", "house") + s.cli("", "connection", "remove", "house") + s.cli("", "connection"); !strings.Contains(out, "No service is connected") {
		t.Errorf("a removed service: %s", out)
	}
	// This machine was configured before there was a vault, so the key is made now.
	before, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	key := regexp.MustCompile("(?m)^JARVIS_VAULT_KEY=.*\n").Find(before)
	if len(key) < 50 {
		t.Error("the setup made no key for the vault")
	}
	if err := os.WriteFile(config, bytes.Replace(before, key, nil, 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := s.cli("shop.test/login\nana\nthe-pass word\n\n\n", "vault", "add") + s.cli("", "vault"); !strings.Contains(out, "Saved shop.test/login, for https://shop.test") || !strings.Contains(out, "https://shop.test  ana") || strings.Contains(out, "the-pass") {
		t.Errorf("vault: %s", out)
	}
	if out := s.cli("", "vault", "remove", "shop.test/login") + s.cli("", "vault"); !strings.Contains(out, "No login is saved") {
		t.Errorf("a removed login: %s", out)
	}
	if _, errOut, err := s.try("", "user", "lst"); err == nil || !strings.Contains(errOut, "unknown command") {
		t.Errorf("mistyped command: %v %s", err, errOut)
	}

	program := filepath.Join(home, "bin", map[bool]string{true: "jarvis.exe", false: "jarvis"}[runtime.GOOS == "windows"])
	installed, err := os.ReadFile(filepath.Join(bin, filepath.Base(program)))
	if err != nil {
		t.Fatal(err)
	}
	remove := func(answers string) (string, error) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(program), 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, program, string(installed), 0o700)
		cmd := exec.CommandContext(t.Context(), program, "uninstall")
		cmd.Env, cmd.Stdin = append(s.env, "TEMP="+home, "TMP="+home), strings.NewReader(answers)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := remove("2\nno\n"); err == nil || !strings.Contains(out, "nothing was removed") || !strings.Contains(out, "Your files in "+workspace+" stay") {
		t.Errorf("a removal without the word: %v %s", err, out)
	}
	if _, err := os.Stat(program); err != nil {
		t.Errorf("removed without the word: %v", err)
	}
	if out, err := remove("1\n"); err != nil || !strings.Contains(out, "Removed ") || !strings.Contains(out, filepath.Base(program)) {
		t.Errorf("removing the program: %v %s", err, out)
	}
	if _, err := os.Stat(config); err != nil {
		t.Errorf("the settings went with the program: %v", err)
	}
	if out, err := remove("2\nerase\n"); err != nil || !strings.Contains(out, "stay in the database at") {
		t.Errorf("removing everything: %v %s", err, out)
	}
	var moved []string
	for range 300 { // Windows deletes a program after its end
		if moved, _ = filepath.Glob(filepath.Join(home, "jarvis-removed-*")); len(moved) == 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if _, err := os.Stat(program); !os.IsNotExist(err) || len(moved) > 0 {
		t.Errorf("the program stayed: %v %q", err, moved)
		for _, file := range moved { // why
			t.Log(os.Remove(file))
		}
		running, _ := exec.CommandContext(t.Context(), "powershell", "-NoProfile", "-Command", "Get-CimInstance Win32_Process | Select-Object CreationDate, ProcessId, ParentProcessId, CommandLine | Format-List").Output()
		t.Logf("%s", running)
	}
	var left []string
	_ = filepath.WalkDir(home, func(path string, d fs.DirEntry, _ error) error {
		if !d.IsDir() && !strings.HasPrefix(path, workspace) && !strings.Contains(path, "PowerShell") { // which keeps a cache of its own
			left = append(left, path)
		}
		return nil
	})
	if len(left) > 0 {
		t.Errorf("files that stayed: %q", left)
	}
}
