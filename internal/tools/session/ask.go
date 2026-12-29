package session

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// Ask puts questions to the user. The run pauses until they are answered, as it does for an approval,
// so the answer may come hours later and reach another process.
type Ask struct{}

// AsksUser marks the tool as a question; see tools.Questioner.
func (Ask) AsksUser() {}

// Available implements tools.Availability: without a person there is nobody to ask.
func (Ask) Available(_ context.Context, p permissions.Principal) bool { return p.Attended }

// Definition implements tools.Tool.
func (Ask) Definition() tools.Definition {
	return tools.Definition{ID: "user.ask", Effect: permissions.Internal, Location: tools.Local, Idempotent: true,
		Description: "Ask the user one or more questions and wait for the answers. Send independent questions in one call. With choices the user picks one, or several when multiple is true, and may always write something else; put your recommendation first. Without choices the answer is free text. Decide small things yourself. Never ask for passwords or keys, and never use it to confirm an action: actions that need approval ask on their own.",
		Parameters: `{"type":"object","additionalProperties":false,"required":["questions"],"properties":{"questions":{"type":"array","minItems":1,"maxItems":5,"items":{
			"type":"object","additionalProperties":false,"required":["question"],"properties":{
			"question":{"type":"string","minLength":1,"maxLength":1000,"description":"Do not list the choices here"},
			"choices":{"type":"array","minItems":2,"maxItems":6,"uniqueItems":true,"items":{"type":"string","minLength":1,"maxLength":200}},
			"multiple":{"type":"boolean"}}}}}}`}
}

// Execute implements tools.Tool. It only runs once the answers are there.
func (Ask) Execute(_ context.Context, c tools.Call) (tools.Result, error) {
	var asked struct{ Questions []permissions.Question }
	if err := c.Bind(&asked); err != nil {
		return tools.Result{}, err
	}
	var answers []permissions.Answer
	if err := json.Unmarshal(c.Answer, &answers); err != nil || len(answers) != len(asked.Questions) {
		return tools.Result{}, fmt.Errorf("the stored answers do not fit the questions: %w", err)
	}
	type reply struct {
		Question string `json:"question"`
		permissions.Answer
		Skipped bool `json:"skipped,omitempty"`
	}
	out := make([]reply, len(answers))
	for i, a := range answers {
		out[i] = reply{asked.Questions[i].Question, a, len(a.Choices) == 0 && a.Text == ""}
	}
	return tools.JSON(map[string]any{"answers": out}), nil
}
