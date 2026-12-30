package http_test

import (
	"strings"
	"testing"

	"github.com/gustavoz65/jarvis-agent/internal/api"
	"github.com/gustavoz65/jarvis-agent/internal/testllm"
)

func TestWhatIsSaidOfAnAnswer(t *testing.T) {
	t.Parallel()
	fail := false
	a, base, _ := withModel(t, map[string]string{"JARVIS_LLM_MAX_ATTEMPTS": "1"}, func(r testllm.Request) testllm.Reply {
		if fail {
			return testllm.Reply{Fail: true}
		}
		if len(r.Messages) != 2 || !strings.Contains(r.Last().Content, "<question>\nhow much?\n</question>") || !strings.Contains(r.Last().Content, "[...]") || len(r.Last().Content) > 17_000 {
			t.Errorf("it was asked %.300q", r.Last().Content)
		}
		return testllm.Say(" It costs 30. ")
	})
	c, _ := login(t, a, base, "Ana")
	var out api.Spoken
	ask := map[string]string{"question": "how much?", "answer": strings.Repeat("a long answer ", 5_000)}
	if c.do("POST", "/v1/spoken", ask, 200, &out); out.Text != "It costs 30." {
		t.Errorf("%q", out.Text)
	}
	c.do("POST", "/v1/spoken", map[string]string{"answer": " "}, 400, nil)
	fail = true
	c.do("POST", "/v1/spoken", ask, 503, nil)
}
