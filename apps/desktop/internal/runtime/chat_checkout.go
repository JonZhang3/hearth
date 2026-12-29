package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// plannedCheckout keeps only what a person chooses of a plan.
func plannedCheckout(plan *c.ChatCheckout) *c.ChatCheckout {
	if plan == nil || !plan.NewWorktree && plan.Ref == "" {
		return nil
	}
	return &c.ChatCheckout{NewWorktree: plan.NewWorktree, Ref: plan.Ref}
}

func sameCheckout(a, b *c.ChatCheckout) bool {
	return a != nil && b != nil && a.NewWorktree == b.NewWorktree && a.Ref == b.Ref
}

// checkoutSettled refuses to run a Chat, or hand it to its host, before what
// it asked for is checked out: its Agent would change something else.
func checkoutSettled(thread *c.ChatThread) error {
	if thread.Checkout != nil {
		return sshPromptError("CHAT_CHECKOUT_PENDING", "This Chat's branch or Worktree is not ready yet.")
	}
	return nil
}

func validCheckout(plan *c.ChatCheckout) bool {
	if plan == nil {
		return true
	}
	if len(plan.Ref) > 1100 || strings.HasPrefix(plan.Ref, "-") {
		return false
	}
	return plan.NewWorktree || strings.HasPrefix(plan.Ref, "refs/heads/") || strings.HasPrefix(plan.Ref, "refs/remotes/")
}

// planCheckout sets what an unsent Chat's first message has checked out.
// Choosing the same again keeps a Worktree already created for it.
func (service *ChatService) planCheckout(input c.ChatCheckoutInput) (*c.ChatThreadSnapshot, error) {
	plan := plannedCheckout(input.Checkout)
	if !validCheckout(plan) {
		return nil, sshPromptError("WORKTREE_BASE_REQUIRED", "Choose a valid base branch or reference.")
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	err := service.storage.mutateChat(input.ThreadID, func(thread *c.ChatThread, _ *chatWrite) error {
		if !chatUnsent(thread) {
			return sshPromptError("CHAT_MOVE_NOT_EMPTY", "Only an unsent Chat can move to another Worktree.")
		}
		if plan != nil && thread.WorktreeID == c.HomeWorktreeID {
			return sshPromptError("WORKTREE_NOT_AVAILABLE", "An available Worktree is required.")
		}
		if !sameCheckout(thread.Checkout, plan) {
			thread.Checkout = plan
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return service.publish(input.ThreadID)
}

func chatUnsent(thread *c.ChatThread) bool {
	return thread.MessageCount == 0 && !thread.ConfigurationLocked && thread.Status == "idle" && thread.ActiveTurnID == nil &&
		thread.ArchivedAt == nil && len(thread.ComposerSubmissions) == 0
}

// PrepareChatCheckout carries out what an unsent Chat planned, in the
// repository and on the host it is in. git runs a source control request there.
func (s *RemoteProjectBindings) PrepareChatCheckout(ctx context.Context, request c.Request, local *ProjectAdder, chats *ChatService, git func(context.Context, c.Request) (any, error)) (*c.ChatCheckoutResult, error) {
	var input c.ChatCheckoutInput
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, err
	}
	snapshot, err := s.storage.ReadChatSnapshot(input.ThreadID, 1, nil)
	if err != nil {
		return nil, err
	}
	thread := snapshot.Thread
	if thread.Checkout == nil || !chatUnsent(&thread) {
		return nil, sshPromptError("CHAT_MOVE_NOT_EMPTY", "Only an unsent Chat can move to another Worktree.")
	}
	if thread.Checkout.NewWorktree {
		created, err := s.createChatWorktree(ctx, request, thread, local, chats, git)
		if err != nil {
			return nil, err
		}
		return &c.ChatCheckoutResult{Created: created}, nil
	}
	params, err := json.Marshal(c.SourceControlRequest{WorktreeID: thread.WorktreeID, ThreadID: thread.ID, Action: c.SourceControlChatSwitch,
		Branch: thread.Checkout.Ref, Paths: draftWorktreePaths(thread.DraftDocument)})
	if err != nil {
		return nil, err
	}
	request.Method, request.Params = "git.branch", params
	value, err := git(ctx, request)
	if err != nil {
		return nil, err
	}
	result := &c.ChatCheckoutResult{}
	switch value := value.(type) {
	case c.SourceControlMutation:
		result.Switched = &value
	case *c.SourceControlMutation:
		result.Switched = value
	default:
		return nil, errors.New("invalid branch switch result")
	}
	// Nothing is left to do: the message starts in the branch it asked for,
	// also when sending it fails now and is tried again.
	result.Snapshot, err = chats.keepCheckout(thread, nil)
	return result, err
}

// createChatWorktree creates the Worktree a Chat planned. The Chat remembers
// it until it moves there, so a send that failed after this creates no second
// one, and the draft may name other files by then.
func (s *RemoteProjectBindings) createChatWorktree(ctx context.Context, request c.Request, thread c.ChatThread, local *ProjectAdder, chats *ChatService, git func(context.Context, c.Request) (any, error)) (*c.WorktreeCreateResult, error) {
	plan := *thread.Checkout
	named := draftWorktreePaths(thread.DraftDocument)
	created, err := s.plannedWorktree(plan.WorktreeID)
	if err != nil {
		return nil, err
	}
	if created == nil {
		if created, err = s.requestChatWorktree(ctx, request, thread, &plan, named, local, chats); err != nil {
			return nil, err
		}
	}
	if containsAll(plan.Paths, named) {
		return created, nil
	}
	params, err := json.Marshal(c.SourceControlRequest{WorktreeID: created.Worktree.ID, Action: c.SourceControlChatPaths, Paths: named})
	if err != nil {
		return nil, err
	}
	request.Method, request.Params = "git.branch", params
	if _, err := git(ctx, request); err != nil {
		return nil, err
	}
	plan.Paths = named
	_, err = chats.keepCheckout(thread, &plan)
	return created, err
}

// requestChatWorktree asks the Chat's host for the Worktree of plan. What was
// asked is kept first: a host that could not say it created one answers only
// the very same request with it.
func (s *RemoteProjectBindings) requestChatWorktree(ctx context.Context, request c.Request, thread c.ChatThread, plan *c.ChatCheckout, named []string, local *ProjectAdder, chats *ChatService) (*c.WorktreeCreateResult, error) {
	binding, err := s.storage.ResolveWorktreeBinding(thread.WorktreeID)
	if err != nil {
		return nil, err
	}
	if binding == nil {
		return nil, sshPromptError("WORKTREE_NOT_AVAILABLE", "An available Worktree is required.")
	}
	for {
		repeated := plan.OperationID != ""
		if !repeated {
			plan.OperationID, plan.WorktreeID, plan.Paths = uuid.NewString(), "", named
			if _, err := chats.keepCheckout(thread, plan); err != nil {
				return nil, err
			}
		}
		params, err := json.Marshal(c.WorktreeCreateInput{OperationID: plan.OperationID, ProjectID: binding.ProjectID, BindingID: binding.ID,
			BaseRef: plan.Ref, RequiredPaths: plan.Paths})
		if err != nil {
			return nil, err
		}
		request.Method, request.Params = "worktree.create", params
		value, err := s.HandleWorktreeCreation(ctx, request, local)
		if err == nil {
			result, ok := value.(*c.WorktreeCreateResult)
			if !ok {
				return nil, errors.New("invalid Worktree creation result")
			}
			plan.OperationID, plan.WorktreeID = "", result.Worktree.ID
			_, err = chats.keepCheckout(thread, plan)
			return result, err
		}
		if binding.Host.Kind != "local" && !worktreeRequestSettled(err) {
			return nil, err
		}
		plan.OperationID, plan.Paths = "", nil
		if _, failed := chats.keepCheckout(thread, plan); failed != nil {
			return nil, errors.Join(err, failed)
		}
		// An earlier request that came to nothing is not what this send asked.
		if !repeated || ctx.Err() != nil {
			return nil, err
		}
	}
}

// plannedWorktree returns a Worktree created for a Chat earlier, if it is
// still there.
func (s *RemoteProjectBindings) plannedWorktree(id string) (*c.WorktreeCreateResult, error) {
	if id == "" {
		return nil, nil
	}
	projects, err := s.storage.ListProjects()
	if err != nil {
		return nil, err
	}
	for _, project := range projects {
		for _, worktree := range project.Worktrees {
			if worktree.ID == id && worktree.Availability == "available" {
				return &c.WorktreeCreateResult{Project: project, Worktree: worktree}, nil
			}
		}
	}
	return nil, nil
}

// keepCheckout records how far a Chat's plan got, nil once it is done, unless
// the person changed the plan or moved the Chat meanwhile.
func (service *ChatService) keepCheckout(from c.ChatThread, plan *c.ChatCheckout) (*c.ChatThreadSnapshot, error) {
	err := service.storage.mutateChat(from.ID, func(thread *c.ChatThread, _ *chatWrite) error {
		if thread.WorktreeID != from.WorktreeID || !sameCheckout(thread.Checkout, from.Checkout) {
			return sshPromptError("CHAT_THREAD_CHANGED", "The Chat changed before its branch or Worktree was ready.")
		}
		if thread.Checkout = nil; plan != nil {
			kept := *plan
			thread.Checkout = &kept
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return service.publish(from.ID)
}

// draftWorktreePaths lists the files and directories a draft names in its
// Worktree, relative to it.
func draftWorktreePaths(document json.RawMessage) []string {
	var paths []string
	for _, reference := range core.ReadChatDocument("", document).Contexts {
		if reference.Kind != "file" || reference.PathKind == "" || reference.Path != "" || !safeFileRelative(reference.Label) {
			continue
		}
		if path := normalizedFilePath(reference.Label); path != "" && !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	return paths
}

// worktreeRequestSettled reports a request for a Worktree that failed for
// good, so asking again cannot bring the Worktree it created. Failing to reach
// the host says nothing about what the host did.
func worktreeRequestSettled(err error) bool {
	var failure *c.RuntimeError
	if !errors.As(err, &failure) {
		return false
	}
	if failure.Code == "REMOTE_OUTCOME_UNKNOWN" {
		interrupted, _ := failure.Details["interrupted"].(bool)
		return interrupted
	}
	return failure.Code == "REMOTE_OPERATION_CONFLICT" || !strings.HasPrefix(failure.Code, "SSH_") && !strings.HasPrefix(failure.Code, "REMOTE_")
}

func containsAll(have, want []string) bool {
	return !slices.ContainsFunc(want, func(path string) bool { return !slices.Contains(have, path) })
}
