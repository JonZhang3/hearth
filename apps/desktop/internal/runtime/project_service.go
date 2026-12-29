package runtime

import (
	"context"
	"errors"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProjectListStorage is the read-only part of the original RuntimeHost project
// surface. Mutation and refresh orchestration must be ported before routing them.
type ProjectListStorage interface {
	ListProjects() ([]c.ProjectWithWorktrees, error)
}

func HandleProjectList(storage ProjectListStorage, request c.Request) ([]c.ProjectWithWorktrees, error) {
	if request.Method != "project.list" {
		return nil, errors.New("unsupported project list method")
	}
	if err := c.ParseProjectListInput(request.Params); err != nil {
		return nil, err
	}
	return storage.ListProjects()
}

// cloneProgress publishes how far a clone got.
func cloneProgress(operation string, publish func(c.RuntimeEvent)) func(phase string, percent int) {
	return func(phase string, percent int) {
		publish(c.RuntimeEvent{
			Type: "project.clone.progress",
			CloneProgress: &c.ProjectCloneProgressEvent{
				Type: "project.clone.progress", OperationID: operation, Phase: phase, Percent: percent,
			},
		})
	}
}

// HandleLocalProjectMutation processes the local Project operations shared by the
// desktop Runtime and Relay. Callers admit requests and deliver progress events.
func (p *ProjectAdder) HandleLocalProjectMutation(ctx context.Context, request c.Request, publishProgress func(c.RuntimeEvent)) (any, error) {
	switch request.Method {
	case "project.create":
		input, err := c.ParseProjectCreateInput(request.Params)
		if err != nil {
			return nil, err
		}
		return p.Create(ctx, *input)
	case "project.add":
		input, err := c.ParseProjectAddInput(request.Params)
		if err != nil {
			return nil, err
		}
		return p.Add(ctx, *input)
	case "project.clone":
		input, err := c.ParseProjectCloneInput(request.Params)
		if err != nil {
			return nil, err
		}
		return p.Clone(ctx, *input, cloneProgress(input.OperationID, publishProgress))
	case "project.folder.clone":
		input, err := c.ParseProjectFolderCloneInput(request.Params)
		if err != nil {
			return nil, err
		}
		return p.CloneFolder(ctx, *input, cloneProgress(input.OperationID, publishProgress))
	case "project.folder.discard":
		input, err := c.ParseProjectFolderDiscardInput(request.Params)
		if err != nil {
			return nil, err
		}
		return nil, p.DiscardFolder(input.OperationID)
	default:
		return nil, errors.New("unsupported local project mutation")
	}
}
