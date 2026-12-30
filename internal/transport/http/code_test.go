package http_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gustavoz65/jarvis-agent/internal/api"
	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/testllm"
)

func TestScriptsFollowTheSameRules(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("bwrap"); err != nil && os.Getenv("CI") == "" {
		t.Skip("needs bubblewrap")
	}
	dir := t.TempDir()
	for name, text := range map[string]string{"sales.csv": "10\n32\n", ".env": "TOKEN=abc"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const script = `
import jarvis
print("total", sum(map(int, jarvis.fs_read(path="sales.csv", raw=True).split())))
for name, args in {"fs_read": {"path": ".env"}, "fs_write": {"path": "out.txt", "content": "42"}, "code_run": {"code": "1"}, "nothing": {}, "fs_list": {"wrong": 1}}.items():
    try:
        getattr(jarvis, name)(**args); print("did", name)
    except jarvis.ToolError as e:
        print("refused", name, "-", str(e)[:60])
`
	a, base, _ := withModel(t, map[string]string{"JARVIS_WORKSPACE": dir, "JARVIS_CODE_SANDBOX": "bwrap"}, func(r testllm.Request) testllm.Reply {
		if last := r.Last(); last.Role == "tool" {
			return testllm.Say("%s", last.Content)
		}
		return testllm.Use("code_run", map[string]any{"code": script, "allow_changes": strings.Contains(r.Last().Content, "change")})
	})
	c, u := login(t, a, base, "Ana")
	if err := a.Store.SetUserPermissions(t.Context(), u.ID, append(permissions.Defaults(), permissions.CodeRun)); err != nil {
		t.Fatal(err)
	}
	send := func(message string) string {
		return text(c.stream("POST", "/v1/sessions/"+c.session().ID.String()+"/runs", map[string]any{"message": message, "stream": true}, nil))
	}
	out := send("look")
	if !strings.Contains(out, "total 42") || strings.Contains(out, "did ") || strings.Count(out, "refused") != 5 || strings.Contains(out, "TOKEN") || !strings.Contains(out, "refused fs_write - not allowed: it needs the approval") {
		t.Errorf("reading script:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "out.txt")); err == nil {
		t.Error("the script wrote without approval")
	}
	var nested int
	if err := a.Store.Pool().QueryRow(t.Context(), `SELECT count(*) FROM tool_executions WHERE tool_call_id LIKE '%::%'`).Scan(&nested); err != nil || nested < 3 {
		t.Errorf("%d calls of the script were recorded (%v)", nested, err)
	}

	out = send("change")
	if strings.Contains(out, "total") {
		t.Errorf("the script ran before the approval: %s", out)
	}
	var waiting struct{ Data []api.PendingApproval }
	c.do("GET", "/v1/approvals?status=pending", nil, 200, &waiting)
	if len(waiting.Data) != 1 || waiting.Data[0].ToolID != "code.run" || !waiting.Data[0].Destroys { // nobody can tell what a script does
		t.Fatalf("approvals %+v", waiting.Data)
	}
	work(t, a)
	c.do("POST", "/v1/approvals/"+waiting.Data[0].ID.String(), map[string]any{"decision": "approve"}, 200, nil)
	until(t, "the approved script", func() bool { b, _ := os.ReadFile(filepath.Join(dir, "out.txt")); return string(b) == "42" })
}
