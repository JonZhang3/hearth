package runtime

import (
	"context"
	"errors"
	"log"
	"strconv"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A child works in its parent's Worktree, or in one of its own that Hearth
// makes for it. What it does there reaches the parent as a branch: Hearth
// neither merges it nor removes a Worktree that still holds work.

// agentWorktrees makes and removes the children's own Worktrees.
type agentWorktrees struct {
	projects *ProjectAdder
	// queue runs one change of a Project's Worktrees at a time.
	queue *KeyedOperationQueue
	// forget drops a removed Worktree from the navigation.
	forget func(worktree string)
}

// AttachAgentWorktrees lets children work in Worktrees of their own. Without
// it, as on an SSH host, every child shares its parent's.
func (s *ChatService) AttachAgentWorktrees(projects *ProjectAdder, queue *KeyedOperationQueue, forget func(worktree string)) {
	s.worktrees = &agentWorktrees{projects: projects, queue: queue, forget: forget}
}

// createdAgent is the answer to create_agent. Workspace is there when the child
// got a Worktree of its own.
type createdAgent struct {
	c.ChatAgent
	Workspace *createdAgentWorkspace `json:"workspace,omitempty"`
}

type createdAgentWorkspace struct {
	Branch string `json:"branch"`
	Path   string `json:"path"`
	// LeftOut counts the parent's uncommitted files, which the new Worktree
	// does not have.
	LeftOut int    `json:"uncommittedFilesLeftOut,omitempty"`
	Note    string `json:"note,omitempty"`
}

// createAgentWorktree makes a branch and a Worktree at the parent's current
// commit for a child about to be created.
func (s *ChatService) createAgentWorktree(ctx context.Context, parent c.ChatThread, title string) (*c.Worktree, *createdAgentWorkspace, error) {
	if s.worktrees == nil {
		return nil, nil, errors.New("Agents can't have worktrees of their own on this host. Create the agent without workspace")
	}
	s.storage.mu.Lock()
	err := s.storage.checkAgentLimitLocked(parent.ID, "")
	s.storage.mu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	worktree, err := s.storage.GetWorktree(parent.WorktreeID)
	if err != nil {
		return nil, nil, err
	}
	if worktree == nil {
		return nil, nil, errors.New("The worktree of this chat is unavailable")
	}
	project, err := s.storage.GetProject(worktree.ProjectID)
	if err != nil {
		return nil, nil, err
	}
	folder, err := s.storage.ResolveWorktreeBinding(worktree.ID)
	if err != nil {
		return nil, nil, err
	}
	if project == nil || folder.VCS != "git" {
		return nil, nil, errors.New("This folder is not a Git repository, so an agent can't have a worktree of its own. Create it without workspace, and don't let agents change the same files")
	}
	head, err := worktreeGit(ctx, worktree.Path, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return nil, nil, errors.New("This repository has no commit yet to start a worktree from. Commit first, or create the agent without workspace")
	}
	leftOut, err := uncommittedFiles(ctx, worktree.Path)
	if err != nil {
		return nil, nil, err
	}
	created, err := s.worktrees.queue.Run(project.ID, func() (any, error) {
		return s.worktrees.projects.CreateWorktree(ctx, c.WorktreeCreateInput{ProjectID: project.ID, BindingID: folder.ID, Name: title, BaseRef: strings.TrimSpace(head)})
	})
	if err != nil {
		return nil, nil, err
	}
	own := created.(*c.WorktreeCreateResult).Worktree
	s.publishProjects()
	workspace := &createdAgentWorkspace{Path: own.Path, LeftOut: leftOut}
	if own.Branch != nil {
		workspace.Branch = *own.Branch
	}
	if leftOut > 0 {
		workspace.Note = "The agent does not see your uncommitted files. If it needs them, commit them and create the agent again."
	}
	return &own, workspace, nil
}

// uncommittedFiles counts the files of a checkout with changes no commit has. It
// takes no lock, which a command of the child could fail on.
func uncommittedFiles(ctx context.Context, path string) (int, error) {
	status, err := worktreeGit(ctx, path, "--no-optional-locks", "status", "--porcelain=v1", "--untracked-files=all")
	return strings.Count(status, "\n"), err
}

// agentWorkspace reads what a child has in a Worktree of its own, or returns nil
// when it shares its parent's.
func (s *ChatService) agentWorkspace(ctx context.Context, child string) (*c.ChatAgentWorkspace, error) {
	s.storage.mu.Lock()
	thread, err := s.storage.chatThreadLocked(child)
	shared := ""
	if err == nil && thread.ParentThreadID != nil {
		shared, err = s.storage.chatThreadWorktreeLocked(ctx, *thread.ParentThreadID)
	}
	s.storage.mu.Unlock()
	if err != nil || shared == "" || shared == thread.WorktreeID {
		return nil, err
	}
	own, err := s.storage.GetWorktree(thread.WorktreeID)
	if err != nil {
		return nil, err
	}
	from, err := s.storage.GetWorktree(shared)
	if err != nil {
		return nil, err
	}
	if own == nil || from == nil || own.Availability != "available" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	checkouts, err := s.storage.WorktreeCheckouts(own.ID)
	if err != nil {
		return nil, err
	}
	var workspace *c.ChatAgentWorkspace
	for _, checkout := range checkouts {
		if checkout.Availability != "available" || checkout.BindingID == nil {
			continue
		}
		parent := from.Path
		if checkout.ID != own.ID {
			if parent, err = s.storage.repositoryIn(*from, *checkout.BindingID); err != nil {
				return nil, err
			}
		}
		state, err := agentCheckout(ctx, checkout.Path, parent)
		if err != nil {
			return nil, err
		}
		if workspace == nil {
			workspace = state
		} else if state.Commits > 0 || state.Uncommitted > 0 {
			workspace.Others = append(workspace.Others, *state)
		}
	}
	return workspace, nil
}

// agentCheckout reads what a child has in one repository that its parent, whose checkout
// is at parent, does not.
func agentCheckout(ctx context.Context, path, parent string) (*c.ChatAgentWorkspace, error) {
	workspace := &c.ChatAgentWorkspace{Path: path}
	// The child may have changed to another branch, or to none.
	if branch, err := worktreeGit(ctx, path, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		workspace.Branch = strings.TrimSpace(branch)
	}
	head, err := worktreeGit(ctx, parent, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return nil, err
	}
	count, err := worktreeGit(ctx, path, "rev-list", "--count", strings.TrimSpace(head)+"..HEAD")
	if err != nil {
		return nil, err
	}
	if workspace.Commits, err = strconv.Atoi(strings.TrimSpace(count)); err != nil {
		return nil, err
	}
	workspace.Uncommitted, err = uncommittedFiles(ctx, path)
	return workspace, err
}

// settledAgentRun is what a child's Turn leaves in a Worktree of its own, read
// before the Turn's end is stored: Git may take longer than the storage can be
// held. It is nil for every other Chat.
func (s *ChatService) settledAgentRun(execution *chatExecution, id string) *c.ChatAgentRun {
	if !execution.managedChild {
		return nil
	}
	workspace, err := s.agentWorkspace(context.Background(), id)
	if err != nil {
		log.Printf("Agent worktree: %v", err)
	}
	if workspace == nil {
		return nil
	}
	return &c.ChatAgentRun{TurnID: execution.logicalTurn, Workspace: workspace}
}

// releaseAgentWorktree removes a Worktree Hearth made for a child, with its
// branch, once the parent has all that is in it and nothing else uses it.
func (s *ChatService) releaseAgentWorktree(ctx context.Context, child, worktree string) error {
	if s.worktrees == nil {
		return nil
	}
	workspace, err := s.agentWorkspace(ctx, child)
	if err != nil || workspace == nil || workspace.Branch == "" {
		return err
	}
	if commits, uncommitted := workspace.Work(); commits > 0 || uncommitted > 0 {
		return nil
	}
	// The user, or a child of this child, may work there too.
	threads, err := s.storage.ListChatThreads(worktree)
	if err != nil {
		return err
	}
	for _, thread := range threads {
		if thread.ID != child && thread.ArchivedAt == nil {
			return nil
		}
	}
	return s.removeAgentWorktree(ctx, worktree, workspace.Branch)
}

// removeAgentWorktree deletes the checkouts and their branches. Git keeps a checkout
// with uncommitted files.
func (s *ChatService) removeAgentWorktree(ctx context.Context, id, branch string) error {
	worktree, err := s.storage.GetWorktree(id)
	if err != nil || worktree == nil {
		return err
	}
	checkouts, err := s.storage.WorktreeCheckouts(id)
	if err != nil {
		return err
	}
	_, err = s.worktrees.queue.Run(worktree.ProjectID, func() (any, error) {
		return s.worktrees.projects.RemoveWorktree(ctx, c.WorktreeRemoveInput{WorktreeID: id, DeleteWorktree: true, DeleteBranch: true, ExpectedBranch: &branch}, s.sessions, s.resources)
	})
	if err != nil {
		return err
	}
	if s.worktrees.forget != nil {
		for _, checkout := range checkouts {
			s.worktrees.forget(checkout.ID)
		}
	}
	s.publishProjects()
	return nil
}

// publishProjects tells the Desktop that the Worktrees of a Project changed
// without its own doing.
func (s *ChatService) publishProjects() {
	if _, err := s.events.Publish(c.RuntimeEvent{Type: "projects.changed"}); err != nil {
		log.Printf("Projects event: %v", err)
	}
}
