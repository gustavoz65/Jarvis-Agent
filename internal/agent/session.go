package agent

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/conversation"
	"github.com/gustavoz65/jarvis-agent/internal/identity"
	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// SessionFactory fixes what a new session can do: its tools, permissions and system prompt.
type SessionFactory struct {
	Registry *tools.Registry
	Prompt   *PromptBuilder
}

// SessionOptions describe the session to create.
type SessionOptions struct {
	Kind        conversation.SessionKind
	Title       string
	Attended    bool
	Depth       int
	Permissions []string                    // never more than the user has
	Keep        func(tools.Definition) bool // narrows the tools; nil keeps all
	Extra       []string                    // OnRequest tools to add, whatever Keep says
}

// New prepares a session. The caller stores it.
func (f *SessionFactory) New(ctx context.Context, u identity.User, o SessionOptions) (conversation.Session, error) {
	s := conversation.Session{ID: uuid.Must(uuid.NewV7()), UserID: u.ID, Kind: o.Kind, Title: o.Title, Attended: o.Attended, Depth: o.Depth,
		Permissions: permissions.Intersect(o.Permissions, u.Permissions)}
	s.Tools = f.Registry.For(ctx, permissions.Principal{UserID: u.ID, SessionID: s.ID, Permissions: s.Permissions, Attended: s.Attended, Depth: s.Depth},
		func(d tools.Definition) bool {
			if d.OnRequest {
				return slices.Contains(o.Extra, d.ID)
			}
			return o.Keep == nil || o.Keep(d)
		})
	var err error
	s.SystemPrompt, err = f.Prompt.Build(ctx, u, s)
	return s, err
}
