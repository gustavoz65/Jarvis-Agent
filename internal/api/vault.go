package api

import (
	"context"

	"github.com/gustavoz65/jarvis-agent/internal/identity"
	"github.com/gustavoz65/jarvis-agent/internal/vault"
)

// Operations of the vault. No operation returns a password.
const (
	OpSaveLogin   Operation = "save_login"
	OpListLogins  Operation = "list_logins"
	OpDeleteLogin Operation = "delete_login"
)

func (s *Service) vaultOperations() map[Operation]binding {
	return map[Operation]binding{
		OpSaveLogin:   {identity.ScopeManage, operation(s.saveLogin)},
		OpListLogins:  {identity.ScopeManage, operation(s.listLogins)},
		OpDeleteLogin: {identity.ScopeManage, operation(s.deleteLogin)},
	}
}

func (s *Service) saveLogin(ctx context.Context, c identity.Caller, r vault.Request) (vault.Login, error) {
	return s.Vault.Save(ctx, c.User.ID, r)
}

func (s *Service) listLogins(ctx context.Context, c identity.Caller, _ Empty) (List[vault.Login], error) {
	return list(s.Vault.List(ctx, c.User.ID))
}

// ByName names a login.
type ByName struct {
	Name string `path:"name" json:"-"`
}

func (s *Service) deleteLogin(ctx context.Context, c identity.Caller, r ByName) (Empty, error) {
	return Empty{}, s.Vault.Delete(ctx, c.User.ID, r.Name)
}
