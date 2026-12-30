package api

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
	"github.com/gustavoz65/jarvis-agent/internal/identity"
	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// Operations of the permission group.
const (
	OpListTools      Operation = "list_tools"
	OpListRules      Operation = "list_rules"
	OpSetToolPolicy  Operation = "set_tool_policy"
	OpDropToolPolicy Operation = "drop_tool_policy"
	OpAuditLog       Operation = "audit_log"
	OpListApprovals  Operation = "list_approvals"
	OpDecideApproval Operation = "decide_approval"
)

func (s *Service) permissionOperations() map[Operation]binding {
	return map[Operation]binding{
		OpListTools:      {identity.ScopeAgent, operation(s.listTools)},
		OpListRules:      {identity.ScopeManage, operation(s.listRules)},
		OpSetToolPolicy:  {identity.ScopeManage, operation(s.setToolPolicy)},
		OpDropToolPolicy: {identity.ScopeManage, operation(s.dropToolPolicy)},
		OpAuditLog:       {identity.ScopeManage, operation(s.auditLog)},
		OpListApprovals:  {identity.ScopeApprovals, operation(s.listApprovals)},
		OpDecideApproval: {identity.ScopeApprovals, operation(s.decideApproval)},
	}
}

// ToolInfo describes a tool to the user.
type ToolInfo struct {
	ID          string              `json:"id"`
	Description string              `json:"description"`
	Effect      permissions.Effect  `json:"effect"`
	Location    string              `json:"location"`
	Permissions []string            `json:"permissions"`
	Policy      permissions.Verdict `json:"policy,omitempty"` // the user's rule, if any
	Default     permissions.Verdict `json:"default"`
}

func (s *Service) listTools(ctx context.Context, c identity.Caller, _ Empty) (List[ToolInfo], error) {
	rules, err := s.Permissions.Rules(ctx, c.User.ID)
	if err != nil {
		return List[ToolInfo]{}, err
	}
	policy := map[string]permissions.Verdict{}
	for _, r := range rules {
		policy[r.ToolID] = r.Verdict
	}
	p := permissions.Principal{UserID: c.User.ID, Permissions: c.User.Permissions, Attended: true}
	var out []ToolInfo
	for _, id := range s.Sessions.Registry.For(ctx, p, nil) {
		d, _ := s.Sessions.Registry.Definition(id)
		def := permissions.Decide(permissions.Request{Principal: p, Required: d.Permissions, Effect: d.Effect})
		out = append(out, ToolInfo{ID: id, Description: d.Description, Effect: d.Effect, Location: string(d.Location), Permissions: d.Permissions, Policy: policy[id], Default: def.Verdict})
	}
	return list(out, nil)
}

// ToolPolicyRequest sets the user's standing rule for a tool, or for a part of it: device.turn_on:lamp.
type ToolPolicyRequest struct {
	Tool    string `path:"id" json:"-"`
	Verdict string `json:"verdict"`
}

func (s *Service) setToolPolicy(ctx context.Context, c identity.Caller, r ToolPolicyRequest) (permissions.Rule, error) {
	v, err := permissions.ParseVerdict(r.Verdict)
	if err != nil {
		return permissions.Rule{}, err
	}
	d, ok := s.Sessions.Registry.ParseRule(r.Tool)
	if !ok {
		return permissions.Rule{}, apperr.NotFoundf("there is no tool %q", r.Tool)
	}
	if v == permissions.Allow && d.Effect == permissions.Destructive {
		return permissions.Rule{}, apperr.Invalidf("%s is destructive and always asks", d.ID)
	}
	rule := permissions.Rule{ToolID: r.Tool, Verdict: v}
	return rule, s.Permissions.SetRule(ctx, c.User.ID, rule)
}

func (s *Service) dropToolPolicy(ctx context.Context, c identity.Caller, r ToolPolicyRequest) (Empty, error) {
	return Empty{}, s.Permissions.DeleteRule(ctx, c.User.ID, r.Tool)
}

// AuditRequest pages the audit log backwards.
type AuditRequest struct {
	Before int64 `query:"before" json:"-"`
	Limit  int   `query:"limit" json:"-"`
}

func (s *Service) auditLog(ctx context.Context, c identity.Caller, r AuditRequest) (List[permissions.AuditEntry], error) {
	return list(s.Permissions.AuditLog(ctx, c.User.ID, r.Before, limitOr(r.Limit, 50, 200)))
}

// ListApprovalsRequest filters approvals by status; empty lists all.
type ListApprovalsRequest struct {
	Status string `query:"status" json:"-"`
}

// PendingApproval adds what the user could decide beyond this one time.
type PendingApproval struct {
	permissions.Approval
	Rule string `json:"rule,omitempty"` // the policy that would allow this same thing from now on
	// Destroys tells that something may be lost, or that nobody can tell what the call does.
	Destroys bool `json:"destroys,omitempty"`
}

func (s *Service) listApprovals(ctx context.Context, c identity.Caller, r ListApprovalsRequest) (List[PendingApproval], error) {
	all, err := s.Permissions.Approvals(ctx, c.User.ID, permissions.ApprovalStatus(r.Status))
	out := make([]PendingApproval, len(all))
	for i, a := range all {
		out[i].Approval = a
		if a.Status == permissions.Pending {
			call := tools.Call{Args: a.Arguments, Principal: permissions.Principal{UserID: c.User.ID}}
			out[i].Rule = s.Sessions.Registry.RuleFor(ctx, a.ToolID, call)
			out[i].Destroys = s.Sessions.Registry.Destroys(ctx, a.ToolID, call)
		}
	}
	return list(out, err)
}

func (s *Service) listRules(ctx context.Context, c identity.Caller, _ Empty) (List[permissions.Rule], error) {
	return list(s.Permissions.Rules(ctx, c.User.ID))
}

// DecideApprovalRequest answers an approval.
type DecideApprovalRequest struct {
	ID       uuid.UUID            `path:"id" json:"-"`
	Decision string               `json:"decision"` // approve or deny; answer or deny for a question
	Note     string               `json:"note"`     // shown to the model when denied
	Answers  []permissions.Answer `json:"answers"`  // one for each question, in order
}

func (s *Service) decideApproval(ctx context.Context, c identity.Caller, r DecideApprovalRequest) (permissions.Approval, error) {
	pending, err := s.Permissions.Approval(ctx, c.User.ID, r.ID)
	if err != nil {
		return permissions.Approval{}, err
	}
	yes := "approve"
	if pending.Kind == permissions.QuestionAsked {
		yes = "answer"
	}
	d := permissions.Settlement{Note: r.Note}
	switch r.Decision {
	case yes:
		d.Status = permissions.Approved
	case "deny":
		d.Status = permissions.Denied
	default:
		return permissions.Approval{}, apperr.Invalidf("decision must be %s or deny", yes)
	}
	if r.Decision == "answer" {
		if err := permissions.CheckAnswers(pending.Arguments, r.Answers); err != nil {
			return permissions.Approval{}, err
		}
		if d.Answer, err = json.Marshal(r.Answers); err != nil {
			return permissions.Approval{}, err
		}
	}
	if len(r.Note) > 1000 {
		return permissions.Approval{}, apperr.Invalidf("the note has at most 1000 characters")
	}
	a, err := s.Permissions.DecideApproval(ctx, c.User.ID, r.ID, d)
	if err == nil {
		s.Runner.Wake()
	}
	return a, err
}
