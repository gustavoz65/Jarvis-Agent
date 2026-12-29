package http_test

import (
	"strings"
	"testing"

	"github.com/gustavoz65/jarvis-agent/internal/conversation"
	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/testllm"
)

func TestQuestionsPauseTheRun(t *testing.T) {
	t.Parallel()
	questions := map[string]any{"questions": []any{
		map[string]any{"question": "Which day?", "choices": []string{"Monday", "Friday"}},
		map[string]any{"question": "Who comes?", "choices": []string{"Bia", "Caio", "Davi"}, "multiple": true},
		map[string]any{"question": "Anything else?"}}}
	a, base, _ := withModel(t, nil, func(r testllm.Request) testllm.Reply {
		if last := r.Last(); last.Role == "tool" {
			return testllm.Say("got %s", last.Content)
		}
		return testllm.Use("user_ask", questions)
	})
	work(t, a)
	c, _ := login(t, a, base, "Ana")
	c.do("PUT", "/v1/tools/user.ask/policy", map[string]any{"verdict": "allow"}, 200, nil) // a rule cannot answer
	ask := func() permissions.Approval {
		t.Helper()
		s := c.session()
		if got := status(c.stream("POST", "/v1/sessions/"+s.ID.String()+"/runs", map[string]any{"message": "plan it", "stream": true}, nil)); got != "run_status:waiting_approval" {
			t.Fatalf("run ended with %s", got)
		}
		var pending struct{ Data []permissions.Approval }
		c.do("GET", "/v1/approvals?status=pending", nil, 200, &pending)
		if len(pending.Data) != 1 || pending.Data[0].Kind != permissions.QuestionAsked {
			t.Fatalf("pending %+v", pending.Data)
		}
		return pending.Data[0]
	}
	q := ask()
	path := "/v1/approvals/" + q.ID.String()
	answer := func(list ...permissions.Answer) map[string]any {
		return map[string]any{"decision": "answer", "answers": list}
	}
	friday, two, skip := permissions.Answer{Choices: []string{"Friday"}}, permissions.Answer{Choices: []string{"Bia", "Davi"}}, permissions.Answer{}
	for name, bad := range map[string]map[string]any{
		"approve is not an answer": {"decision": "approve"},
		"too few":                  answer(friday),
		"unknown choice":           answer(permissions.Answer{Choices: []string{"Sunday"}}, two, skip),
		"two for a single choice":  answer(permissions.Answer{Choices: []string{"Monday", "Friday"}}, two, skip),
	} {
		t.Log(name)
		c.do("POST", path, bad, 400, nil)
	}
	other, _ := login(t, a, base, "Eve")
	other.do("POST", path, answer(friday, two, skip), 404, nil)
	c.do("POST", path, answer(friday, two, skip), 200, nil)
	c.do("POST", path, answer(friday, two, skip), 409, nil)
	read := func(q permissions.Approval) string {
		t.Helper()
		c.wait(q.RunID, conversation.RunSucceeded)
		var calls struct{ Data []struct{ Result string } }
		c.do("GET", "/v1/runs/"+q.RunID.String()+"/calls", nil, 200, &calls)
		return calls.Data[0].Result
	}
	got := read(q)
	if !strings.Contains(got, `"question":"Which day?","choices":["Friday"]`) || !strings.Contains(got, `["Bia","Davi"]`) || !strings.Contains(got, `"skipped":true`) {
		t.Errorf("the model read: %s", got)
	}
	q = ask()
	c.do("POST", "/v1/approvals/"+q.ID.String(), map[string]any{"decision": "deny"}, 200, nil)
	if got := read(q); !strings.Contains(got, "chose not to answer") {
		t.Errorf("declined: %s", got)
	}
}
