package runtime

import (
	"context"
	"errors"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProjectListStorage is the read-only part of the original RuntimeHost project
// surface. Mutation and refresh orchestration must be ported before routing them.
type ProjectListStorage interface {
	ListProjects() ([]c.ProjectWithWorkspaces, error)
}

func HandleProjectList(storage ProjectListStorage, request c.Request) ([]c.ProjectWithWorkspaces, error) {
	if request.Method != "project.list" {
		return nil, errors.New("unsupported project list method")
	}
	if err := c.ParseProjectListInput(request.Params); err != nil {
		return nil, err
	}
	return storage.ListProjects()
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
		return p.Clone(ctx, *input, func(phase string, percent int) {
			publishProgress(c.RuntimeEvent{
				Type: "project.clone.progress",
				CloneProgress: &c.ProjectCloneProgressEvent{
					Type: "project.clone.progress", OperationID: input.OperationID, Phase: phase, Percent: percent,
				},
			})
		})
	default:
		return nil, errors.New("unsupported local project mutation")
	}
}
