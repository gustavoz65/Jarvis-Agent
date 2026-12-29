package api

import (
	"context"

	"github.com/gustavoz65/jarvis-agent/internal/connections"
	"github.com/gustavoz65/jarvis-agent/internal/identity"
)

// Operations of the connections. No operation returns a credential.
const (
	OpSaveConnection    Operation = "save_connection"
	OpListConnections   Operation = "list_connections"
	OpRefreshConnection Operation = "refresh_connection"
	OpDeleteConnection  Operation = "delete_connection"
)

func (s *Service) connectionOperations() map[Operation]binding {
	return map[Operation]binding{
		OpSaveConnection:    {identity.ScopeManage, operation(s.saveConnection)},
		OpListConnections:   {identity.ScopeManage, operation(s.listConnections)},
		OpRefreshConnection: {identity.ScopeManage, operation(s.refreshConnection)},
		OpDeleteConnection:  {identity.ScopeManage, operation(s.deleteConnection)},
	}
}

func (s *Service) saveConnection(ctx context.Context, c identity.Caller, r connections.Request) (connections.Connection, error) {
	return s.Connections.Save(ctx, c.User.ID, r)
}

func (s *Service) listConnections(ctx context.Context, c identity.Caller, _ Empty) (List[connections.Connection], error) {
	return list(s.Connections.List(ctx, c.User.ID))
}

func (s *Service) refreshConnection(ctx context.Context, c identity.Caller, r ByName) (connections.Connection, error) {
	return s.Connections.Refresh(ctx, c.User.ID, r.Name)
}

func (s *Service) deleteConnection(ctx context.Context, c identity.Caller, r ByName) (Empty, error) {
	return Empty{}, s.Connections.Delete(ctx, c.User.ID, r.Name)
}
