package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func sourceRemoteURL(value string) bool {
	return value != "" && len(value) <= 4096 && sourceRef(value) && strings.IndexFunc(value, func(r rune) bool { return r < 32 || r == 127 }) < 0 &&
		value == strings.TrimSpace(value) && !strings.Contains(value, "::")
}

func visibleSourceURL(value string) string {
	value = strings.TrimSpace(value)
	if u, err := url.Parse(value); err == nil && u.Host != "" {
		u.User = nil
		u.RawQuery = ""
		u.Fragment = ""
		return u.String()
	}
	return value
}

func sourceRemotes(ctx context.Context, root string) ([]c.SourceControlRemote, error) {
	raw, err := sourceGit(ctx, root, "remote")
	result := []c.SourceControlRemote{}
	if err != nil {
		return result, err
	}
	for _, name := range strings.Split(strings.TrimSpace(raw), "\n") {
		if name == "" {
			continue
		}
		fetch, _ := sourceGit(ctx, root, "remote", "get-url", name)
		push, _ := sourceGit(ctx, root, "remote", "get-url", "--push", name)
		refs, _ := sourceGit(ctx, root, "for-each-ref", "--format=%(refname)", "refs/remotes/"+name)
		row := c.SourceControlRemote{Name: name, FetchURL: visibleSourceURL(fetch), PushURL: visibleSourceURL(push), Branches: []string{}}
		for _, ref := range strings.Fields(refs) {
			branch := strings.TrimPrefix(ref, "refs/remotes/"+name+"/")
			if branch == "HEAD" {
				if head, err := sourceGit(ctx, root, "symbolic-ref", "--quiet", ref); err == nil {
					value := strings.TrimPrefix(strings.TrimSpace(head), "refs/remotes/"+name+"/")
					row.HeadBranch = &value
				}
			}
			if branch != ref && branch != "HEAD" {
				row.Branches = append(row.Branches, branch)
			}
		}
		result = append(result, row)
	}
	return result, nil
}

// sourceRemoteMissing matches how Git and Git hosts say that a repository is
// gone, in lower case. Hosts give the same answer for one that the account may
// not see.
var sourceRemoteMissing = regexp.MustCompile(`repository not found|repository '[^\n]*' not found|does not appear to be a git repository|repository not exported|does(?: not|n't) exist or you do(?: not|n't) have|could not be found or you do(?: not|n't) have`)

// Classify at the transport owner without returning Git stderr, which can
// contain credentials embedded in a configured remote URL.
func sourceRemoteFailure(err error) *c.RuntimeError {
	text := strings.ToLower(err.Error())
	matches := func(values ...string) bool {
		for _, value := range values {
			if strings.Contains(text, value) {
				return true
			}
		}
		return false
	}
	code, message := "GIT_OPERATION_FAILED", "Git could not complete the remote operation."
	switch {
	case sourceRemoteMissing.MatchString(text):
		code, message = "GIT_REMOTE_NOT_FOUND", "The remote repository does not exist or the account has no access to it."
	case matches("could not resolve", "failed to connect", "connection refused", "network is unreachable", "operation timed out"):
		code, message = "GIT_NETWORK_FAILURE", "Git could not resolve or connect to the remote."
	case matches("authentication failed", "could not read username", "permission denied (publickey", "403"):
		code, message = "GIT_AUTHENTICATION_FAILED", "Git authentication failed."
	case matches("protected branch", "pre-receive hook declined", "repository rule"):
		code, message = "GIT_POLICY_REJECTED", "The remote rejected the update because of a repository rule."
	case matches("not possible to fast-forward", "cannot fast-forward"):
		code, message = "GIT_FAST_FORWARD_FAILED", "Git cannot fast-forward."
	case matches("non-fast-forward", "fetch first", "stale info"):
		code, message = "GIT_PUSH_REJECTED", "Git rejected a non-fast-forward update."
	case matches("conflict", "unmerged"):
		code, message = "GIT_CONFLICT", "Git reported a conflict."
	}
	return &c.RuntimeError{Code: code, Message: message, Retryable: true}
}

func mutateSourceRemote(ctx context.Context, root string, in c.SourceControlRequest) ([]c.SourceControlRemoteResult, error) {
	runGit := func(args ...string) error {
		_, err := sourceGit(ctx, root, append([]string{"-c", "protocol.ext.allow=never"}, args...)...)
		return err
	}
	remoteError := func(err error) error {
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return sourceRemoteFailure(err)
		}
		return nil
	}
	run := func(args ...string) error { return remoteError(runGit(args...)) }
	names, err := sourceGit(ctx, root, "remote")
	if err != nil {
		return nil, err
	}
	remotes := strings.Fields(names)
	if in.Remote != "" && !sourceRef(in.Remote) {
		return nil, errors.New("Invalid Git remote")
	}
	if in.Remote != "" && in.Action != "add" && !slices.Contains(remotes, in.Remote) {
		return nil, errors.New("The Git remote no longer exists")
	}
	if in.Branch != "" && (!sourceRef(in.Branch) || run("check-ref-format", "refs/heads/"+in.Branch) != nil) {
		return nil, errors.New("Invalid Git branch")
	}
	var results []c.SourceControlRemoteResult
	fetch := func(name string) {
		result := c.SourceControlRemoteResult{Remote: name}
		if err := run("fetch", "--prune", "--", name); err != nil {
			result.Error = err.Error()
		}
		results = append(results, result)
	}
	target := []string{}
	if in.Remote != "" {
		target = append(target, in.Remote)
	}
	if in.Remote != "" && in.Branch != "" {
		target = append(target, in.Branch)
	}
	switch in.Action {
	case "add":
		if !sourceRef(in.Remote) || !sourceRemoteURL(in.URL) {
			return nil, errors.New("Invalid Git remote")
		}
		if err := run("remote", "add", "--", in.Remote, in.URL); err != nil {
			return nil, err
		}
		if in.Fetch {
			fetch(in.Remote)
		}
	case "edit":
		if in.Remote == "" {
			return nil, errors.New("Select a Git remote")
		}
		if in.PushURL != nil && *in.PushURL != "" && !sourceRemoteURL(*in.PushURL) {
			return nil, errors.New("Invalid Git push URL")
		}
		if in.URL != "" {
			if !sourceRemoteURL(in.URL) {
				return nil, errors.New("Invalid Git remote URL")
			}
			if err := run("remote", "set-url", "--", in.Remote, in.URL); err != nil {
				return nil, err
			}
		}
		if in.PushURL != nil {
			if *in.PushURL == "" {
				_, _ = sourceGit(ctx, root, "config", "--unset-all", "remote."+in.Remote+".pushurl")
			} else {
				if !sourceRemoteURL(*in.PushURL) {
					return nil, errors.New("Invalid Git push URL")
				}
				if err := run("config", "--replace-all", "remote."+in.Remote+".pushurl", *in.PushURL); err != nil {
					return nil, err
				}
			}
		}
	case "rename":
		if in.Remote == "" || !sourceRef(in.NewName) {
			return nil, errors.New("Invalid Git remote")
		}
		return nil, run("remote", "rename", "--", in.Remote, in.NewName)
	case "remove":
		if in.Remote == "" {
			return nil, errors.New("Select a Git remote")
		}
		return nil, run("remote", "remove", "--", in.Remote)
	case "fetch-all":
		for _, name := range remotes {
			fetch(name)
		}
	case "fetch":
		if len(remotes) == 0 {
			return nil, nil
		}
		if in.Remote != "" {
			fetch(in.Remote)
		} else {
			return nil, run("fetch", "--prune")
		}
	case "pull", "fast-forward", "sync":
		args := []string{"pull", "--no-edit"}
		if in.Action == "fast-forward" {
			args = append(args, "--ff-only")
		}
		err := runGit(append(append(args, "--"), target...)...)
		var failure *projectGitFailure
		if in.Action != "fast-forward" && ctx.Err() == nil && errors.As(err, &failure) &&
			(strings.Contains(failure.stderr, "\nfatal: Need to specify how to reconcile divergent branches.") ||
				strings.HasPrefix(failure.stderr, "fatal: Need to specify how to reconcile divergent branches.")) {
			err = runGit(append([]string{"pull", "--no-edit", "--no-rebase", "--"}, target...)...)
		}
		if err != nil {
			return nil, remoteError(err)
		}
		if in.Action == "sync" {
			if err := run(append([]string{"push", "--"}, target...)...); err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, &sourceRemotePartial{phase: "push", cause: err}
			}
		}
	case "push", "force-push", "publish":
		args := []string{"push"}
		if in.Action == "force-push" {
			args = append(args, "--force-with-lease")
		}
		if in.Action == "publish" {
			if in.Remote == "" {
				return nil, errors.New("Select a Git remote")
			}
			args = append(args, "--set-upstream")
			if in.Branch == "" {
				target = append(target, "HEAD")
			}
		}
		return nil, run(append(append(args, "--"), target...)...)
	case "delete-branch":
		if in.Remote == "" || in.Branch == "" || in.Branch == "HEAD" {
			return nil, errors.New("Select a remote branch")
		}
		return nil, run("push", "--", in.Remote, ":refs/heads/"+in.Branch)
	case "push-to":
		if in.Remote == "" || in.Branch == "" {
			return nil, errors.New("Select a Git push target")
		}
		branch, err := sourceGit(ctx, root, "symbolic-ref", "--quiet", "--short", "HEAD")
		if err != nil {
			return nil, errors.New("Create a local branch before pushing")
		}
		ref := "HEAD"
		args := []string{"push"}
		if expected := in.ExpectedSource; expected != nil {
			head, err := sourceCommit(ctx, root, "HEAD")
			if err != nil || expected.Head != head || expected.Branch != strings.TrimSpace(branch) {
				return nil, errors.New("The source branch or commit changed")
			}
			ref = head
		} else if in.SetUpstream {
			args = append(args, "--set-upstream")
		}
		if err := run(append(args, "--", in.Remote, ref+":refs/heads/"+in.Branch)...); err != nil {
			return nil, err
		}
		if in.SetUpstream && in.ExpectedSource != nil {
			if err := run("config", "branch."+in.ExpectedSource.Branch+".remote", in.Remote); err != nil {
				return nil, err
			}
			return nil, run("config", "branch."+in.ExpectedSource.Branch+".merge", "refs/heads/"+in.Branch)
		}
	default:
		return nil, errors.New("Unsupported Git remote action")
	}
	return results, nil
}

func (s *SourceControlService) HandleHost(ctx context.Context, req c.Request, relay func(context.Context, string) (*RemoteRPCClient, error)) (any, error) {
	var in c.SourceControlRequest
	if json.Unmarshal(req.Params, &in) != nil || in.WorktreeID == "" {
		return nil, errors.New("Invalid Git request")
	}
	binding, err := s.files.storage.ResolveWorktreeBinding(in.WorktreeID)
	if err != nil {
		return nil, err
	}
	if binding == nil {
		return nil, sshPromptError("WORKTREE_NOT_AVAILABLE", "This Worktree has no execution host")
	}
	if len(req.Host) > 0 {
		var requested c.ExecutionHost
		if json.Unmarshal(req.Host, &requested) != nil || executionHostKey(requested) != executionHostKey(binding.Host) {
			return nil, sshPromptError("WORKTREE_HOST_MISMATCH", "The requested host differs from the Worktree owner")
		}
	}
	if binding.Host.Kind != "ssh" {
		return s.Handle(ctx, req)
	}
	if binding.Host.ConnectionProfileID == nil {
		return nil, errors.New("SSH Worktree has no connection")
	}
	profile := *binding.Host.ConnectionProfileID
	client, err := relay(ctx, profile)
	if err != nil {
		return nil, err
	}
	timeout := 50 * time.Second
	if req.Method == "git.remote" {
		timeout = c.SourceControlRemoteTimeout + 5*time.Second
	}
	result, err := client.Request(ctx, req.Method, req.Params, RemoteRPCOptions{ID: &req.ID, Timeout: &timeout})
	if err != nil {
		return nil, err
	}
	current, err := s.files.storage.ResolveWorktreeBinding(in.WorktreeID)
	if err != nil || current == nil || executionHostKey(current.Host) != executionHostKey(binding.Host) {
		return nil, sshPromptError("WORKTREE_HOST_MISMATCH", "The Worktree host changed during the Git operation")
	}
	if mutation, ok := result.(*c.SourceControlMutation); ok && !mutation.StatusUnavailable {
		_ = s.files.storage.recordSourceWorktreeRevision(ctx, in.WorktreeID, mutation.Status)
	}
	return result, nil
}

type sourceRemotePartial struct {
	phase string
	cause error
}

func (e *sourceRemotePartial) Error() string { return e.cause.Error() }
func (e *sourceRemotePartial) Unwrap() error { return e.cause }

func sourceRemoteRefs(ctx context.Context, root string) map[string]string {
	result := map[string]string{}
	value, err := sourceGit(ctx, root, "for-each-ref", "--format=%(refname)%09%(objectname)", "refs/remotes", "refs/tags")
	if err != nil {
		return result
	}
	for _, line := range strings.Split(value, "\n") {
		if ref, oid, ok := strings.Cut(line, "\t"); ok {
			result[ref] = oid
		}
	}
	return result
}

func sourceRemoteChanges(in c.SourceControlRequest, before, after map[string]string) *c.SourceControlRemoteChange {
	result := &c.SourceControlRemoteChange{Remote: in.Remote, Refs: []c.SourceControlRefChange{}}
	if in.Action == "rename" {
		result.NewName = &in.NewName
	}
	prefix := "refs/remotes/" + in.Remote + "/"
	var refs []string
	for ref := range before {
		if strings.HasPrefix(ref, prefix) {
			refs = append(refs, ref)
		}
	}
	slices.Sort(refs)
	for _, ref := range refs {
		name := strings.TrimPrefix(ref, prefix)
		for _, long := range []bool{true, false} {
			row := c.SourceControlRefChange{From: ref}
			if !long {
				row.From = in.Remote + "/" + name
			}
			if result.NewName != nil {
				next := "refs/remotes/" + in.NewName + "/" + name
				if _, ok := after[next]; ok {
					if !long {
						next = strings.TrimPrefix(next, "refs/remotes/")
					}
					row.To = &next
				}
			}
			result.Refs = append(result.Refs, row)
		}
	}
	return result
}

func sourceRemoteSummary(ctx context.Context, root, action string, before, after c.SourceControlStatus, oldRefs, newRefs map[string]string, results []c.SourceControlRemoteResult, partial *sourceRemotePartial) *c.SourceControlRemoteSummary {
	s := &c.SourceControlRemoteSummary{Action: action, Completed: partial == nil}
	if partial != nil {
		s.FailedPhase = partial.phase
	}
	for _, row := range results {
		if row.Error != "" {
			s.Completed = false
			s.FailedPhase = "fetch"
		}
	}
	if before.Head != nil && after.Head != nil && *before.Head != *after.Head {
		raw, _ := sourceGit(ctx, root, "rev-list", "--count", *before.Head+".."+*after.Head)
		s.Pulled, _ = strconv.Atoi(strings.TrimSpace(raw))
	}
	if action == "sync" && s.Completed {
		s.Pushed = max(0, before.Ahead-after.Ahead)
	}
	for ref, oid := range newRefs {
		if strings.HasPrefix(ref, "refs/remotes/") && strings.HasSuffix(ref, "/HEAD") {
			continue
		}
		old, found := oldRefs[ref]
		if old == oid {
			continue
		}
		if strings.HasPrefix(ref, "refs/tags/") {
			s.ChangedTags++
		} else if found {
			s.UpdatedBranches++
		} else {
			s.AddedBranches++
		}
	}
	for ref := range oldRefs {
		if strings.HasPrefix(ref, "refs/remotes/") && strings.HasSuffix(ref, "/HEAD") {
			continue
		}
		if _, ok := newRefs[ref]; !ok {
			if strings.HasPrefix(ref, "refs/tags/") {
				s.ChangedTags++
			} else {
				s.RemovedBranches++
			}
		}
	}
	s.Changed = s.Pulled+s.Pushed+s.UpdatedBranches+s.AddedBranches+s.RemovedBranches+s.ChangedTags > 0
	return s
}
