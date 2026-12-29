package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/agent"
	"github.com/gustavoz65/jarvis-agent/internal/apperr"
	"github.com/gustavoz65/jarvis-agent/internal/conversation"
	"github.com/gustavoz65/jarvis-agent/internal/identity"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// KindPrompt is a task that gives the agent something to do with nobody watching.
const KindPrompt = "agent.prompt"

// PromptPayload is the content of a KindPrompt task.
type PromptPayload struct {
	Prompt string   `json:"prompt"`
	Tools  []string `json:"tools,omitempty"` // empty for every tool the user may use
}

// Prompter executes KindPrompt tasks.
type Prompter struct {
	Queue Store
	Runs  interface {
		User(ctx context.Context, id uuid.UUID) (identity.User, error)
		CreateRun(ctx context.Context, n conversation.NewRun) (conversation.Run, bool, error)
		FinalAnswer(ctx context.Context, run uuid.UUID) (string, error)
		CancelRun(ctx context.Context, user, run uuid.UUID) (conversation.Run, error)
	}
	Sessions      *agent.SessionFactory
	Engine        *agent.Engine
	MaxIterations int
	TokenBudget   int64
}

// Handle implements Handler.
func (p *Prompter) Handle(ctx context.Context, t Task) (string, error) {
	var in PromptPayload
	if err := json.Unmarshal(t.Payload, &in); err != nil {
		return "", Permanent(err)
	}
	user, err := p.Runs.User(ctx, t.UserID)
	if err != nil {
		return "", err
	}
	return p.Perform(ctx, t, user, agent.SessionOptions{Kind: conversation.Background, Title: t.Title, Permissions: user.Permissions,
		Keep: func(d tools.Definition) bool {
			return d.ID != "schedule.manage" && (len(in.Tools) == 0 || slices.Contains(in.Tools, d.ID))
		}}, in.Prompt, nil)
}

// Perform gives the agent a message in a new session and waits for its last answer. The run has the
// task as idempotency key, so a second attempt follows the run of the first instead of starting over.
// A run that failed is not repeated: it may already have changed something. started, if any, receives
// the session before the agent acts in it.
func (p *Prompter) Perform(ctx context.Context, t Task, user identity.User, o agent.SessionOptions, message string, started func(session uuid.UUID) error) (string, error) {
	session, err := p.Sessions.New(ctx, user, o)
	if err != nil {
		return "", err
	}
	run, _, err := p.Runs.CreateRun(ctx, conversation.NewRun{ID: uuid.Must(uuid.NewV7()), Session: &session, SessionID: session.ID, UserID: t.UserID,
		Message: message, IdempotencyKey: "task:" + t.ID.String(), MaxIterations: p.MaxIterations, TokenBudget: p.TokenBudget, Delay: 3 * time.Second})
	if err != nil {
		return "", err
	}
	if err := p.Queue.SetTaskRun(ctx, t.Lease(), run.ID); err != nil {
		return "", err
	}
	if started != nil {
		if err := started(run.SessionID); err != nil {
			return "", err
		}
	}
	if run, err = p.Engine.Follow(ctx, run.ID); err != nil {
		if errors.Is(err, ErrCancelled) { // without this, another process would continue the run
			end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if _, cancelErr := p.Runs.CancelRun(end, t.UserID, run.ID); !errors.Is(cancelErr, apperr.ErrConflict) {
				err = errors.Join(err, cancelErr)
			}
		}
		return "", err
	}
	answer, err := p.Runs.FinalAnswer(ctx, run.ID)
	if err != nil {
		return "", err
	}
	if run.Status != conversation.RunSucceeded {
		return answer, Permanent(fmt.Errorf("the run ended as %s: %w", run.Status, errors.New(run.StopReason+" "+run.Error)))
	}
	return answer, nil
}
