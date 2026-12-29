package permissions

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
)

// Kind says what a pending approval waits for.
type Kind string

// Kinds.
const (
	Action        Kind = "action"   // a yes or a no to one exact call
	QuestionAsked Kind = "question" // answers to what the agent asked
)

// Question is asked by the agent. Without choices the answer is free text.
type Question struct {
	Question string   `json:"question"`
	Choices  []string `json:"choices,omitempty"`
	Multiple bool     `json:"multiple,omitempty"`
}

// Answer answers one question, in the order they were asked. An empty one skips it.
type Answer struct {
	Choices []string `json:"choices,omitempty"`
	Text    string   `json:"text,omitempty"`
}

// CheckAnswers verifies that answers fit the questions in the arguments of the call.
func CheckAnswers(arguments json.RawMessage, answers []Answer) error {
	var asked struct{ Questions []Question }
	if err := json.Unmarshal(arguments, &asked); err != nil {
		return err
	}
	if len(answers) != len(asked.Questions) {
		return apperr.Invalidf("%d answers for %d questions", len(answers), len(asked.Questions))
	}
	for i, a := range answers {
		q := asked.Questions[i]
		if len(a.Choices) > 1 && !q.Multiple {
			return apperr.Invalidf("question %d takes one choice", i+1)
		}
		for _, c := range a.Choices {
			if !slices.Contains(q.Choices, c) {
				return apperr.Invalidf("question %d has no choice %q", i+1, c)
			}
		}
		if len(a.Text) > 8000 || strings.ContainsRune(a.Text, 0) {
			return apperr.Invalidf("the text of answer %d is too long or not text", i+1)
		}
	}
	return nil
}
