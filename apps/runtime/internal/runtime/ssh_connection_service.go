package runtime

import (
	"context"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// SSHRemoteHostConnector owns worktree attachment after transport authentication.
// RPC success waits for it, matching RuntimeHost's connectHost ordering.
type SSHRemoteHostConnector interface {
	ConnectHost(context.Context, string) error
}
type SSHConnectionService struct {
	manager   *SSHConnectionManager
	worktrees SSHRemoteHostConnector
}

func NewSSHConnectionService(manager *SSHConnectionManager, worktrees SSHRemoteHostConnector) *SSHConnectionService {
	if manager == nil || worktrees == nil {
		panic("SSH connection service requires connection and remote worktree owners")
	}
	return &SSHConnectionService{manager: manager, worktrees: worktrees}
}
func (s *SSHConnectionService) Handle(ctx context.Context, request c.Request) (any, error) {
	switch request.Method {
	case "sshConnection.list":
		if err := c.ParseEmptySessionInput(request.Params); err != nil {
			return nil, err
		}
		return s.manager.List(), nil
	case "sshConnection.prompts", "sshConnection.answer":
		return s.manager.prompts.Handle(request)
	case "sshConnection.connect", "sshConnection.trust", "sshConnection.disconnect":
		id, err := c.ParseSSHConnectionID(request.Params)
		if err != nil {
			return nil, err
		}
		if request.Method == "sshConnection.disconnect" {
			s.manager.Disconnect(id)
			return nil, nil
		}
		connect := s.manager.Connect
		if request.Method == "sshConnection.trust" {
			connect = s.manager.TrustChangedKey
		}
		state, err := connect(ctx, id)
		if err != nil {
			return nil, err
		}
		if err = s.worktrees.ConnectHost(ctx, id); err != nil {
			return nil, err
		}
		return state, nil
	default:
		return nil, errors.New("unsupported SSH connection method")
	}
}
