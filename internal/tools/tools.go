// Package tools defines what the agent can do. The engine knows tools only through these types, so a
// new tool never changes the engine.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/gustavoz65/jarvis-agent/internal/llm"
	"github.com/gustavoz65/jarvis-agent/internal/permissions"
)

// Location says where a tool does its work.
type Location string

// Locations.
const (
	Local  Location = "local"  // in this process or host
	Remote Location = "remote" // a service on the network
	Device Location = "device" // hardware reached through a gateway
)

// Concurrency says how a call may run next to others of the same batch.
type Concurrency string

// Concurrency modes. The zero value is the safe one.
const (
	Exclusive Concurrency = ""       // alone, and a barrier for the calls around it
	Shared    Concurrency = "shared" // no side effect that another call could notice
	Scoped    Concurrency = "scoped" // safe unless the scopes overlap; the tool implements Scoper
)

// Definition describes a tool.
type Definition struct {
	ID          string // stable and namespaced: computer.power_on
	Description string // read by the model
	Parameters  string // JSON Schema of an object
	Permissions []string
	Effect      permissions.Effect
	Location    Location
	Concurrency Concurrency
	// Idempotent tools may run again when a crash hides whether they ran.
	Idempotent bool
	// Untrusted tools return third-party content, which is framed as data.
	Untrusted bool
	// OnRequest tools are only offered to a session that was created with them by name.
	OnRequest bool
	Timeout   time.Duration // default 60s
	// MaxResultBytes bounds what enters the context; the rest stays readable. Default 50 KB.
	MaxResultBytes int
}

// Name is the ID as model APIs accept it, without dots.
func (d Definition) Name() string { return strings.ReplaceAll(d.ID, ".", "_") }

// Call is a validated request to run a tool.
type Call struct {
	ID        string // unique in the run; use it as an idempotency key together with the run ID
	Args      json.RawMessage
	Principal permissions.Principal
	Answer    json.RawMessage // what the user answered to a Questioner

	// Use calls another tool of the session on behalf of this one, under the same rules. Nobody can be
	// asked meanwhile, so what needs approval is denied, unless approved says that the user already
	// allowed changes. The result is complete. A failure is a *Failure.
	Use func(ctx context.Context, name string, args json.RawMessage, approved bool) (string, error)
}

// Bind decodes the arguments into v. They already passed the schema.
func (c Call) Bind(v any) error {
	if err := json.Unmarshal(c.Args, v); err != nil {
		return Failf(KindInvalidArguments, "cannot decode the arguments: %v", err)
	}
	return nil
}

// Result is what a tool returns: text, or structured data the model reads as JSON.
type Result struct {
	Text string
	Data any
}

// Text builds a text result.
func Text(s string) Result { return Result{Text: s} }

// JSON builds a structured result.
func JSON(v any) Result { return Result{Data: v} }

func (r Result) render() (string, error) {
	if r.Data == nil {
		return r.Text, nil
	}
	b, err := json.Marshal(r.Data)
	return string(b), err
}

// Tool is something the agent can do.
type Tool interface {
	Definition() Definition
	Execute(ctx context.Context, call Call) (Result, error)
}

// Assessor is implemented by tools whose risk depends on the arguments.
type Assessor interface {
	Assess(ctx context.Context, call Call) Assessment
}

// Assessment is the risk found in the arguments of a call.
type Assessment struct {
	Verdict  permissions.Verdict // Ask or Deny to harden the policy; "" for no opinion
	ReadOnly bool                // these arguments change nothing
	Destroys bool                // something may be lost, or nobody can tell beforehand what the call does
	Reason   string
}

// Narrower names what a call acts on, such as a device. The user can then allow that alone from now on,
// and not everything the tool does.
type Narrower interface{ Narrow(call Call) string }

// Questioner is implemented by tools whose call is a question to the user. The call waits for the
// answers, whatever the rules say, and then runs with them in Call.Answer.
type Questioner interface{ AsksUser() }

// Scoper is implemented by Scoped tools.
type Scoper interface {
	Scope(call Call) Scope
}

// Scope lists the hierarchical resources a call touches, such as "fs/dir/file".
type Scope struct{ Reads, Writes []string }

// Availability is implemented by tools that only make sense for some users.
type Availability interface {
	Available(ctx context.Context, p permissions.Principal) bool
}

// Error kinds shown to the model.
const (
	KindInvalidArguments = "invalid_arguments"
	KindUnknownTool      = "unknown_tool"
	KindDenied           = "denied"
	KindFailed           = "failed"
	KindTimeout          = "timeout"
	KindCancelled        = "cancelled"
	KindUnknownOutcome   = "unknown_outcome"
	KindNotFound         = "not_found"
	KindConflict         = "conflict"
	KindUnavailable      = "unavailable"
	KindRepeated         = "repeated_call"
)

// Failure is an error the model can act on.
type Failure struct {
	Kind    string
	Message string
	cause   error
}

func (f *Failure) Error() string { return f.Message }

func (f *Failure) Unwrap() error { return f.cause }

// Failf builds a Failure. An error formatted with %w stays reachable.
func Failf(kind, format string, args ...any) error {
	err := fmt.Errorf(format, args...)
	return &Failure{kind, err.Error(), errors.Unwrap(err)}
}

// Registry resolves tools. It is filled at startup and only read afterwards.
type Registry struct {
	byID   map[string]*entry
	byName map[string]*entry
	ids    []string
}

type entry struct {
	tool   Tool
	def    Definition
	schema *jsonschema.Schema
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{byID: map[string]*entry{}, byName: map[string]*entry{}}
}

var idPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)+$`)

// Register adds a tool. An invalid definition is a startup error.
func (r *Registry) Register(list ...Tool) error {
	for _, t := range list {
		d := t.Definition()
		if d.Timeout == 0 {
			d.Timeout = time.Minute
		}
		if d.MaxResultBytes == 0 {
			d.MaxResultBytes = 50 << 10
		}
		if err := validate(t, d); err != nil {
			return fmt.Errorf("tool %q: %w", d.ID, err)
		}
		if r.byName[d.Name()] != nil {
			return fmt.Errorf("tool %q: the name %q is taken", d.ID, d.Name())
		}
		schema, err := compile(d)
		if err != nil {
			return fmt.Errorf("tool %q: parameters: %w", d.ID, err)
		}
		e := &entry{t, d, schema}
		r.byID[d.ID], r.byName[d.Name()] = e, e
		r.ids = append(r.ids, d.ID)
	}
	slices.Sort(r.ids)
	return nil
}

func validate(t Tool, d Definition) error {
	switch {
	case !idPattern.MatchString(d.ID) || len(d.Name()) > 64:
		return errors.New("the ID must look like group.action, with at most 64 characters")
	case d.Description == "":
		return errors.New("a description is required")
	case !slices.Contains([]permissions.Effect{permissions.Read, permissions.Internal, permissions.Write, permissions.Destructive}, d.Effect):
		return fmt.Errorf("unknown effect %q", d.Effect)
	case !slices.Contains([]Location{Local, Remote, Device}, d.Location):
		return fmt.Errorf("unknown location %q", d.Location)
	}
	for _, p := range d.Permissions {
		if !permissions.Known(p) {
			return fmt.Errorf("unknown permission %q", p)
		}
	}
	if _, ok := t.(Scoper); d.Concurrency == Scoped && !ok {
		return errors.New("a scoped tool must implement Scoper")
	}
	return nil
}

func compile(d Definition) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(d.Parameters))
	if err != nil {
		return nil, err
	}
	if m, ok := doc.(map[string]any); !ok || m["type"] != "object" {
		return nil, errors.New(`must be a schema of type "object"`)
	}
	c := jsonschema.NewCompiler()
	url := "tool:///" + d.Name()
	if err := c.AddResource(url, doc); err != nil {
		return nil, err
	}
	return c.Compile(url)
}

// IDs lists every tool in a stable order.
func (r *Registry) IDs() []string { return slices.Clone(r.ids) }

// Definition returns a registered definition.
func (r *Registry) Definition(id string) (Definition, bool) {
	e, ok := r.byID[id]
	if !ok {
		return Definition{}, false
	}
	return e.def, true
}

// For lists the tools a principal may see: the ones whose permissions it holds, that are available to
// it, and that keep does not reject.
func (r *Registry) For(ctx context.Context, p permissions.Principal, keep func(Definition) bool) []string {
	out := []string{}
	for _, id := range r.ids {
		e := r.byID[id]
		if slices.ContainsFunc(e.def.Permissions, func(need string) bool { return !slices.Contains(p.Permissions, need) }) {
			continue
		}
		if a, ok := e.tool.(Availability); ok && !a.Available(ctx, p) {
			continue
		}
		if keep == nil || keep(e.def) {
			out = append(out, id)
		}
	}
	return out
}

func narrowRule(tool, what string) string { return tool + ":" + what }

// RuleFor is the rule that would allow a call from now on, and nothing else. It is empty when no rule
// can: the tool has no narrower part, or such a call always asks.
func (r *Registry) RuleFor(ctx context.Context, id string, c Call) string {
	e, ok := r.byID[id]
	if !ok || e.def.Effect == permissions.Destructive {
		return ""
	}
	n, ok := e.tool.(Narrower)
	if !ok || assess(ctx, e, c).Verdict != "" {
		return ""
	}
	what := n.Narrow(c)
	if what == "" {
		return ""
	}
	return narrowRule(id, what)
}

// Destroys reports whether something may be lost with a call. What is not known counts as such.
func (r *Registry) Destroys(ctx context.Context, id string, c Call) bool {
	e, ok := r.byID[id]
	return !ok || e.def.Effect == permissions.Destructive || assess(ctx, e, c).Destroys
}

// ParseRule returns the tool of a rule, which is for all of the tool or for a part of it.
func (r *Registry) ParseRule(rule string) (Definition, bool) {
	id, what, narrow := strings.Cut(rule, ":")
	e, ok := r.byID[id]
	if !ok {
		return Definition{}, false
	}
	if narrow {
		_, ok = e.tool.(Narrower)
		ok = ok && what != "" && len(what) <= 300
	}
	return e.def, ok
}

// Specs renders tools for the model, in the order of ids. Tools that no longer exist are skipped.
func (r *Registry) Specs(ids []string) []llm.ToolDef {
	var out []llm.ToolDef
	for _, id := range ids {
		if e, ok := r.byID[id]; ok {
			out = append(out, llm.ToolDef{Name: e.def.Name(), Description: e.def.Description, Parameters: json.RawMessage(e.def.Parameters)})
		}
	}
	return out
}

// resolve finds a tool by wire name among the ones the session was given.
func (r *Registry) resolve(name string, allowed []string) (*entry, error) {
	e, ok := r.byName[name]
	if !ok {
		e, ok = r.byID[name] // models sometimes echo the dotted ID
	}
	if ok && slices.Contains(allowed, e.def.ID) {
		return e, nil
	}
	names := make([]string, 0, len(allowed))
	for _, id := range allowed {
		if a, ok := r.byID[id]; ok {
			names = append(names, a.def.Name())
		}
	}
	return nil, Failf(KindUnknownTool, "there is no tool %q in this session. Available: %s", name, strings.Join(names, ", "))
}

// parse validates raw arguments and returns them in canonical form.
func (e *entry) parse(raw string) (json.RawMessage, error) {
	if strings.TrimSpace(raw) == "" {
		raw = "{}"
	}
	v, err := jsonschema.UnmarshalJSON(strings.NewReader(raw))
	if err != nil {
		return nil, Failf(KindInvalidArguments, "the arguments are not valid JSON: %v", err)
	}
	if err := e.schema.Validate(v); err != nil {
		var ve *jsonschema.ValidationError
		if errors.As(err, &ve) {
			return nil, Failf(KindInvalidArguments, "the arguments do not match the schema: %s", explain(ve))
		}
		return nil, err
	}
	return json.Marshal(v) // map keys come out sorted, so equal arguments have equal digests
}

func explain(ve *jsonschema.ValidationError) string {
	var out []string
	var walk func(*jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			where := "/" + strings.Join(e.InstanceLocation, "/")
			out = append(out, fmt.Sprintf("at %s: %s", where, e.ErrorKind.LocalizedString(printer)))
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(ve)
	if len(out) > 5 {
		out = append(out[:5], "…")
	}
	return strings.Join(out, "; ")
}
