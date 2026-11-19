package runtime

import (
	"context"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// SSHRemoteHostConnector owns workspace attachment after transport authentication.
// RPC success waits for it, matching RuntimeHost's connectHost ordering.
type SSHRemoteHostConnector interface {
	ConnectHost(context.Context, string) error
}
type SSHConnectionService struct {
	manager    *SSHConnectionManager
	workspaces SSHRemoteHostConnector
}

func NewSSHConnectionService(manager *SSHConnectionManager, workspaces SSHRemoteHostConnector) *SSHConnectionService {
	if manager == nil || workspaces == nil {
		panic("SSH connection service requires connection and remote workspace owners")
	}
	return &SSHConnectionService{manager: manager, workspaces: workspaces}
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
	case "sshConnection.connect", "sshConnection.disconnect":
		id, err := c.ParseSSHConnectionID(request.Params)
		if err != nil {
			return nil, err
		}
		if request.Method == "sshConnection.disconnect" {
			s.manager.Disconnect(id)
			return nil, nil
		}
		state, err := s.manager.Connect(ctx, id)
		if err != nil {
			return nil, err
		}
		if err = s.workspaces.ConnectHost(ctx, id); err != nil {
			return nil, err
		}
		return state, nil
	default:
		return nil, errors.New("unsupported SSH connection method")
	}
}
