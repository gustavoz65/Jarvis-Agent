package connections

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// Tools returns the tools that reach every connection. What the services offer stays out of the
// context until the model asks for it, since some offer a hundred tools.
func (s *Service) Tools() []tools.Tool { return []tools.Tool{&find{s}, &call{s}} }

// PromptSection names the connections of a user.
func (s *Service) PromptSection(ctx context.Context, user uuid.UUID) (string, error) {
	all, err := s.Store.Connections(ctx, user)
	if err != nil || len(all) == 0 {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# Connections\nServices that the user connected. When a request is about one of them, look up what it does with connection_tools and use it with connection_call:")
	for _, c := range all {
		fmt.Fprintf(&b, "\n- %s: %s, %d tools", c.Name, c.Target, len(c.Tools))
	}
	return b.String(), nil
}

func (s *Service) connected(ctx context.Context, p permissions.Principal) bool {
	all, err := s.Store.Connections(ctx, p.UserID)
	return err == nil && len(all) > 0
}

// choice is the part of a call that says what it is about.
type choice struct {
	Connection string          `json:"connection"`
	Tool       string          `json:"tool"`
	Query      string          `json:"query"`
	Arguments  json.RawMessage `json:"arguments"`
}

func chosen(c tools.Call) (a choice) {
	_ = c.Bind(&a) // validated before
	return a
}

// pick finds a tool of a connection, and says what there is when it does not.
func (s *Service) pick(ctx context.Context, user uuid.UUID, a choice) (Connection, Tool, error) {
	all, err := s.Store.Connections(ctx, user)
	if err != nil {
		return Connection{}, Tool{}, err
	}
	i := slices.IndexFunc(all, func(c Connection) bool { return c.Name == a.Connection })
	if i < 0 {
		names := make([]string, len(all))
		for i, c := range all {
			names[i] = c.Name
		}
		return Connection{}, Tool{}, tools.Failf(tools.KindNotFound, "there is no connection %q. There are: %s", a.Connection, strings.Join(names, ", "))
	}
	j := slices.IndexFunc(all[i].Tools, func(t Tool) bool { return t.Name == a.Tool })
	if j < 0 {
		return all[i], Tool{}, tools.Failf(tools.KindNotFound, "%s has no tool %q. connection_tools lists what it has. If the service has it now, the user must run `jarvis connection refresh %s`", a.Connection, a.Tool, a.Connection)
	}
	return all[i], all[i].Tools[j], nil
}

type find struct{ s *Service }

func (*find) Definition() tools.Definition {
	return tools.Definition{ID: "connection.tools", Effect: permissions.Read, Location: tools.Remote, Concurrency: tools.Shared, Idempotent: true, Untrusted: true,
		Permissions: []string{permissions.ConnectionUse},
		Description: "Look up what the services the user connected can do. Without a tool, it lists the tools of every connection, or of one. With a connection and a tool, it returns the parameters to call it with.",
		Parameters: `{"type":"object","additionalProperties":false,"dependentRequired":{"tool":["connection"]},"properties":{
			"connection":{"type":"string","description":"Name of a connection"},
			"tool":{"type":"string","description":"Name of a tool of that connection, to see its parameters"},
			"query":{"type":"string","description":"Only list tools with this in the name or the description"}}}`}
}

func (t *find) Available(ctx context.Context, p permissions.Principal) bool {
	return t.s.connected(ctx, p)
}

func (t *find) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	a := chosen(c)
	if a.Tool != "" {
		_, tool, err := t.s.pick(ctx, c.Principal.UserID, a)
		if err != nil {
			return tools.Result{}, err
		}
		return tools.JSON(map[string]any{"connection": a.Connection, "tool": tool.Name, "description": tool.Description, "parameters": tool.Parameters}), nil
	}
	all, err := t.s.Store.Connections(ctx, c.Principal.UserID)
	if err != nil {
		return tools.Result{}, err
	}
	var b strings.Builder
	for _, one := range all {
		if a.Connection != "" && one.Name != a.Connection {
			continue
		}
		for _, tool := range one.Tools {
			if q := strings.ToLower(a.Query); strings.Contains(strings.ToLower(tool.Name+" "+tool.Description), q) {
				fmt.Fprintf(&b, "%s %s: %s\n", one.Name, tool.Name, summary(tool.Description))
			}
		}
	}
	if b.Len() == 0 {
		return tools.Text("No connected service has that."), nil
	}
	return tools.Text("connection, tool and what it does:\n" + b.String()), nil
}

// summary is the first sentence of a description, on one line.
func summary(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if i := strings.Index(s, ". "); i > 0 {
		s = s[:i]
	}
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

type call struct{ s *Service }

func (*call) Definition() tools.Definition {
	return tools.Definition{ID: "connection.call", Effect: permissions.Write, Location: tools.Remote, Untrusted: true, Timeout: 3 * time.Minute,
		Permissions: []string{permissions.ConnectionUse},
		Description: "Use a tool of a service the user connected. Look up its parameters with connection_tools first.",
		Parameters: `{"type":"object","additionalProperties":false,"required":["connection","tool"],"properties":{
			"connection":{"type":"string","minLength":1},"tool":{"type":"string","minLength":1},
			"arguments":{"type":"object","description":"The parameters of that tool"}}}`}
}

func (t *call) Available(ctx context.Context, p permissions.Principal) bool {
	return t.s.connected(ctx, p)
}

// Narrow implements tools.Narrower: a rule can be for one tool of one connection.
func (*call) Narrow(c tools.Call) string {
	a := chosen(c)
	return a.Connection + "/" + a.Tool
}

// Assess implements tools.Assessor. A service says itself what its tools do, so only a user who trusts
// it lets that spare a question. A claim to be dangerous is always believed.
func (t *call) Assess(ctx context.Context, c tools.Call) tools.Assessment {
	one, tool, err := t.s.pick(ctx, c.Principal.UserID, chosen(c))
	var missing *tools.Failure
	switch {
	case errors.As(err, &missing):
		return tools.Assessment{ReadOnly: true} // it will be refused, so there is nothing to approve
	case err != nil:
		return tools.Assessment{}
	case tool.Erases:
		return tools.Assessment{Verdict: permissions.Ask, Reason: "the service says that this may erase or replace something", Destroys: true}
	}
	return tools.Assessment{ReadOnly: tool.Reads && one.TrustReads}
}

func (t *call) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	a := chosen(c)
	if _, _, err := t.s.pick(ctx, c.Principal.UserID, a); err != nil {
		return tools.Result{}, err
	}
	if len(a.Arguments) == 0 {
		a.Arguments = json.RawMessage("{}")
	}
	var res *mcp.CallToolResult
	err := t.s.use(ctx, c.Principal.UserID, a.Connection, func(cs *mcp.ClientSession) (err error) {
		res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: a.Tool, Arguments: a.Arguments})
		return err
	})
	switch {
	case errors.Is(err, errSignedOut):
		return tools.Result{}, tools.Failf(tools.KindUnavailable, "%s ended the sign-in. The user must connect it again with `jarvis connection add`", a.Connection)
	case errors.Is(err, mcp.ErrConnectionClosed):
		return tools.Result{}, tools.Failf(tools.KindUnknownOutcome, "%s closed the connection before it answered, so this may or may not have happened. Check before trying again", a.Connection)
	case errors.Is(err, apperr.ErrInvalid), errors.Is(err, apperr.ErrUnavailable):
		return tools.Result{}, tools.Failf(tools.KindUnavailable, "%v", err)
	case err != nil:
		if ctx.Err() != nil {
			return tools.Result{}, err
		}
		return tools.Result{}, tools.Failf(tools.KindFailed, "%s: %v", a.Connection, err)
	}
	text := render(res)
	if res.IsError {
		return tools.Result{}, tools.Failf(tools.KindFailed, "%s: %s", a.Connection, text)
	}
	return tools.Text(text), nil
}

// render turns what a service returned into text.
func render(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		switch c := c.(type) {
		case *mcp.TextContent:
			parts = append(parts, c.Text)
		case *mcp.ImageContent:
			parts = append(parts, fmt.Sprintf("[a picture, %s, %d KB, which you cannot see]", c.MIMEType, len(c.Data)>>10))
		case *mcp.AudioContent:
			parts = append(parts, fmt.Sprintf("[audio, %s, %d KB, which you cannot hear]", c.MIMEType, len(c.Data)>>10))
		case *mcp.ResourceLink:
			parts = append(parts, fmt.Sprintf("[%s: %s]", c.Name, c.URI))
		case *mcp.EmbeddedResource:
			if c.Resource != nil {
				parts = append(parts, fmt.Sprintf("[%s]\n%s", c.Resource.URI, c.Resource.Text))
			}
		}
	}
	if len(parts) == 0 && res.StructuredContent != nil {
		if raw, err := json.Marshal(res.StructuredContent); err == nil {
			return string(raw)
		}
	}
	if len(parts) == 0 {
		return "It answered without any content."
	}
	return strings.Join(parts, "\n")
}
