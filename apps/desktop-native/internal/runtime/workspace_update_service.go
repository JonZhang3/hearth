package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// WorkspaceUpdateRouter owns remote dispatch and mirror updates. It must obey
// explicit host routing and never report unhandled for an SSH-owned Workspace.
type WorkspaceUpdateRouter interface {
	RouteWorkspaceUpdate(context.Context, c.Request) (*c.Workspace, bool, error)
}
type WorkspaceUpdateStorage interface {
	WorkspaceExecutionStorage
	GetWorkspace(string) (*c.Workspace, error)
	UpdateWorkspaceDisplayName(string, string) (*c.Workspace, error)
}
type WorkspaceUpdateService struct {
	storage    WorkspaceUpdateStorage
	router     WorkspaceUpdateRouter
	operations *KeyedOperationQueue
}

func NewWorkspaceUpdateService(storage WorkspaceUpdateStorage, router WorkspaceUpdateRouter, operations *KeyedOperationQueue) *WorkspaceUpdateService {
	if storage == nil || router == nil || operations == nil {
		panic("Workspace update requires storage, routing and shared Project queue")
	}
	return &WorkspaceUpdateService{storage, router, operations}
}
func (s *WorkspaceUpdateService) Handle(ctx context.Context, request c.Request) (*c.Workspace, error) {
	if request.Method != "workspace.update" {
		return nil, errors.New("unsupported Workspace update method")
	}
	input, err := c.ParseWorkspaceUpdateInput(request.Params)
	if err != nil {
		return nil, err
	}
	request.Params, err = json.Marshal(input)
	if err != nil {
		return nil, err
	}
	if workspace, handled, err := s.router.RouteWorkspaceUpdate(ctx, request); err != nil || handled {
		return workspace, err
	}
	workspace, err := s.storage.GetWorkspace(input.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if workspace == nil {
		return nil, sshPromptError("WORKSPACE_NOT_FOUND", "Workspace "+input.WorkspaceID+" does not exist.")
	}
	result, err := s.operations.Run(workspace.ProjectID, func() (any, error) {
		// A partially composed router must never turn remote failure into local writes.
		if err := AssertLocalWorkspace(s.storage, input.WorkspaceID); err != nil {
			return nil, err
		}
		return s.storage.UpdateWorkspaceDisplayName(input.WorkspaceID, input.DisplayName)
	})
	if err != nil {
		return nil, err
	}
	return result.(*c.Workspace), nil
}
