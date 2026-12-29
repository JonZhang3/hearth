package runtime

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// scriptStopTimeout bounds how long Stop waits for a command to exit after
// hanging up on it and forcing what remains.
const scriptStopTimeout = 5 * time.Second

type scriptRunKey struct{ worktree, script string }

// scriptRuns tracks each Worktree's command runs. Runs are not persisted:
// commands stop when Runtime does, and do not restart with it.
type scriptRuns struct {
	mu        sync.Mutex
	terminals *TerminalService
	events    *RuntimeEventBus
	runs      map[scriptRunKey]*c.ScriptRun
	// results holds what the agent gets of each finished command run from a
	// Chat's reply, keyed like runs. It outlives the command's Terminal.
	results map[scriptRunKey]c.CommandResult
	// exits closes once a run's exit is recorded, keyed like runs.
	exits map[scriptRunKey]chan struct{}
}

// AttachRuns lets the service run commands in Terminals and announce their
// state. Without it, run methods are unavailable.
func (s *ScriptService) AttachRuns(terminals *TerminalService, events *RuntimeEventBus) {
	s.runs = &scriptRuns{terminals: terminals, events: events, runs: map[scriptRunKey]*c.ScriptRun{}, results: map[scriptRunKey]c.CommandResult{}, exits: map[scriptRunKey]chan struct{}{}}
}

func (s *ScriptService) handleRun(ctx context.Context, request c.Request) (any, error) {
	if s.runs == nil {
		return nil, sshPromptError("METHOD_NOT_FOUND", "Running commands is unavailable.")
	}
	switch request.Method {
	case "script.run.list", "script.run.stopAll":
		id, err := c.ParseChatViewGetInput(request.Params)
		if err != nil {
			return nil, err
		}
		if request.Method == "script.run.stopAll" {
			return nil, s.runs.stopAll(ctx, id)
		}
		return s.runs.list(id), nil
	}
	input, err := c.ParseScriptRunInput(request.Params)
	if err != nil {
		return nil, err
	}
	switch request.Method {
	case "script.run.start":
		worktree, script, err := s.runnable(input)
		if err != nil {
			return nil, err
		}
		return s.startRun(input, worktree, *script)
	case "script.run.stop":
		return s.runs.stop(ctx, input)
	case "script.run.handOver":
		return s.confirmHandover(scriptRunKey{input.WorktreeID, input.ScriptID})
	case "script.run.release":
		return s.runs.releaseOutput(scriptRunKey{input.WorktreeID, input.ScriptID}), nil
	}
	return nil, sshPromptError("METHOD_NOT_FOUND", "Unknown command method.")
}

// runWorktree is a Worktree commands can run in.
func (s *ScriptService) runWorktree(id string) (*c.Worktree, error) {
	worktree, err := s.storage.GetWorktree(id)
	if err != nil {
		return nil, err
	}
	if worktree == nil || worktree.Availability != "available" {
		return nil, sshPromptError("WORKTREE_NOT_AVAILABLE", "The Worktree is unavailable.")
	}
	return worktree, nil
}

// runnable finds a command and the Worktree to run it in. One from a Chat's
// reply comes with the input and runs at the Worktree's root.
func (s *ScriptService) runnable(input c.ScriptRunInput) (*c.Worktree, *c.ScriptCreateInput, error) {
	worktree, err := s.runWorktree(input.WorktreeID)
	if err != nil {
		return nil, nil, err
	}
	if input.Reply != nil {
		return worktree, &c.ScriptCreateInput{Name: replyCommandTitle(input.Reply.Command), Command: replyCommandLine(*input.Reply), WorkingDirectory: "."}, nil
	}
	script, err := s.storage.GetScript(input.ScriptID)
	if err != nil {
		return nil, nil, err
	}
	// A command belongs to one Project; another Project's Worktree cannot run it.
	if script == nil || script.ProjectID != worktree.ProjectID {
		return nil, nil, sshPromptError("SCRIPT_NOT_FOUND", "The command no longer exists.")
	}
	return worktree, &c.ScriptCreateInput{Name: script.Name, Command: script.Command, WorkingDirectory: script.WorkingDirectory, BindingID: script.BindingID}, nil
}

// scriptRoot is where the commands of a Project's folder run for a Worktree: in
// it if it is one of that folder, or else in the folder itself.
func (s *ScriptService) scriptRoot(worktree c.Worktree, folder string) (string, error) {
	if folder == "" || worktree.BindingID == nil || *worktree.BindingID == folder {
		return worktree.Path, nil
	}
	own, err := s.storage.GetProjectHostBinding(*worktree.BindingID)
	if err != nil {
		return "", err
	}
	binding, err := s.storage.GetProjectHostBinding(folder)
	if err != nil {
		return "", err
	}
	// Commands saved for a Project on this computer also run on its SSH hosts,
	// each of which has that one folder.
	if own == nil || own.Host.Kind != "local" || binding == nil || binding.ProjectID != worktree.ProjectID || binding.Host.Kind != "local" {
		return worktree.Path, nil
	}
	return binding.RootPath, nil
}

// startRun runs a command on this computer, in its working directory inside
// its folder's checkout. A command already running there is returned as it is rather
// than started twice.
func (s *ScriptService) startRun(input c.ScriptRunInput, worktree *c.Worktree, script c.ScriptCreateInput) (*c.ScriptRun, error) {
	key := scriptRunKey{input.WorktreeID, input.ScriptID}
	if run := s.runs.get(key); run != nil && run.State != "exited" {
		return run, nil
	}
	if err := AssertLocalWorktree(s.storage, input.WorktreeID); err != nil {
		return nil, err
	}
	root, err := s.scriptRoot(*worktree, script.BindingID)
	if err != nil {
		return nil, err
	}
	dir, err := scriptDirectory(root, script.WorkingDirectory)
	if err != nil {
		return nil, err
	}
	term, err := s.runs.terminals.startCommand(input.WorktreeID, input.ScriptID, script.Name, dir, script.Command)
	if err != nil {
		return nil, err
	}
	run := &c.ScriptRun{WorktreeID: input.WorktreeID, ScriptID: input.ScriptID, Name: script.Name, State: "running", TabID: c.ScriptRunTabID(input.ScriptID), StartedAt: chatNow()}
	if input.Reply != nil {
		run.ThreadID, run.ReplyMessageID = input.Reply.ThreadID, input.Reply.MessageID
	}
	exited := make(chan struct{})
	s.runs.put(run, exited)
	go func() {
		<-term.Done()
		// The result is read before the exit shows, after which the person can
		// close the Terminal and release its output.
		var result *c.CommandResult
		if input.Reply != nil {
			result = s.runs.readResult(key, input.Reply.Command, term.ExitCode())
		}
		ended := s.runs.finish(key, run.StartedAt, term.ExitCode(), result)
		close(exited)
		if ended != nil && ended.Handover == c.ScriptHandoverSending {
			if _, err := s.handOver(*ended, *result, false); err != nil {
				log.Printf("Command result was not handed over: %v", err)
			}
		}
	}()
	return run, nil
}

// availability reports, for each of the Project's commands, whether its
// working directory exists in the Worktree. A Worktree that cannot run
// commands reports none.
func (s *ScriptService) availability(worktreeID string) ([]c.ScriptAvailability, error) {
	worktree, err := s.storage.GetWorktree(worktreeID)
	if err != nil || worktree == nil {
		return []c.ScriptAvailability{}, err
	}
	scripts, err := s.storage.ListScripts(worktree.ProjectID)
	if err != nil {
		return nil, err
	}
	directories := make([]c.ScriptHostDirectory, 0, len(scripts))
	for _, script := range scripts {
		directories = append(directories, c.ScriptHostDirectory{ScriptID: script.ID, Directory: script.WorkingDirectory, BindingID: script.BindingID})
	}
	return s.directoriesAvailable(worktreeID, directories)
}

// directoriesAvailable uses the same check as starting a command.
func (s *ScriptService) directoriesAvailable(worktreeID string, scripts []c.ScriptHostDirectory) ([]c.ScriptAvailability, error) {
	result := []c.ScriptAvailability{}
	worktree, err := s.storage.GetWorktree(worktreeID)
	if err != nil {
		return nil, err
	}
	if worktree == nil || worktree.Availability != "available" || AssertLocalWorktree(s.storage, worktreeID) != nil {
		return result, nil
	}
	for _, script := range scripts {
		root, err := s.scriptRoot(*worktree, script.BindingID)
		if err != nil {
			return nil, err
		}
		_, missing := scriptDirectory(root, script.Directory)
		result = append(result, c.ScriptAvailability{ScriptID: script.ScriptID, DirectoryMissing: missing != nil})
	}
	return result, nil
}

// checkDirectory reports whether a command could not start in a directory of
// the Worktree, using the same check as starting one.
func (s *ScriptService) checkDirectory(input c.ScriptDirectoryInput) (c.ScriptDirectoryResult, error) {
	worktree, err := s.storage.GetWorktree(input.WorktreeID)
	if err != nil || worktree == nil || worktree.Availability != "available" || AssertLocalWorktree(s.storage, input.WorktreeID) != nil {
		return c.ScriptDirectoryResult{}, err
	}
	root, err := s.scriptRoot(*worktree, input.BindingID)
	if err != nil {
		return c.ScriptDirectoryResult{}, err
	}
	_, missing := scriptDirectory(root, input.Directory)
	return c.ScriptDirectoryResult{Missing: missing != nil}, nil
}

// scriptDirectory resolves a command's working directory inside the
// checkout; one that leaves it, or is missing, is refused.
func scriptDirectory(root, relative string) (string, error) {
	dir := filepath.Join(root, filepath.FromSlash(relative))
	inside, err := filepath.Rel(root, dir)
	if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
		return "", sshPromptError("SCRIPT_DIRECTORY_INVALID", "The command's working directory is outside the Worktree.")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", sshPromptError("TERMINAL_CWD_UNAVAILABLE", "The command's working directory is unavailable.")
	}
	return dir, nil
}

func (r *scriptRuns) get(key scriptRunKey) *c.ScriptRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	if run := r.runs[key]; run != nil {
		copy := *run
		return &copy
	}
	return nil
}

func (r *scriptRuns) list(worktree string) []c.ScriptRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := []c.ScriptRun{}
	for key, run := range r.runs {
		if key.worktree == worktree {
			result = append(result, *run)
		}
	}
	slices.SortFunc(result, func(a, b c.ScriptRun) int { return strings.Compare(a.ScriptID, b.ScriptID) })
	return result
}

func (r *scriptRuns) put(run *c.ScriptRun, exited chan struct{}) {
	r.mu.Lock()
	copy := *run
	key := scriptRunKey{run.WorktreeID, run.ScriptID}
	r.runs[key], r.exits[key] = &copy, exited
	delete(r.results, key)
	r.mu.Unlock()
	r.publish(copy)
}

// finish records a run's exit and returns it, unless a newer run of the
// command replaced it. The result of a reply's command goes to its agent. There
// is none when the person stopped the command.
func (r *scriptRuns) finish(key scriptRunKey, startedAt string, code int, result *c.CommandResult) *c.ScriptRun {
	r.mu.Lock()
	run := r.runs[key]
	if run == nil || run.StartedAt != startedAt {
		r.mu.Unlock()
		return nil
	}
	ended := chatNow()
	// A run that was stopping exits because it was asked to.
	run.Stopped = run.State == "stopping"
	run.State, run.ExitCode, run.EndedAt = "exited", &code, &ended
	if result != nil && !run.Stopped {
		run.Handover, run.SecretsMasked = c.ScriptHandoverSending, result.SecretsMasked
		r.results[key] = *result
	}
	copy := *run
	r.mu.Unlock()
	r.publish(copy)
	return &copy
}

// stop ends a running command; an exited or unknown one is left as it is.
func (r *scriptRuns) stop(ctx context.Context, input c.ScriptRunInput) (*c.ScriptRun, error) {
	key := scriptRunKey{input.WorktreeID, input.ScriptID}
	r.mu.Lock()
	run := r.runs[key]
	if run == nil || run.State == "exited" {
		r.mu.Unlock()
		if run == nil {
			return nil, nil
		}
		copy := *run
		return &copy, nil
	}
	run.State = "stopping"
	stopping, exited := *run, r.exits[key]
	r.mu.Unlock()
	r.publish(stopping)
	if err := r.terminals.stopCommand(ctx, input.WorktreeID, input.ScriptID, scriptStopTimeout); err != nil {
		r.mu.Lock()
		if current := r.runs[key]; current != nil && current.State == "stopping" {
			current.State = "running"
		}
		r.mu.Unlock()
		if current := r.get(key); current != nil {
			r.publish(*current)
		}
		return nil, err
	}
	// The process has exited; wait for its watcher to record the code so the
	// reply carries it.
	select {
	case <-exited:
	case <-ctx.Done():
	}
	return r.get(key), nil
}

// stopAll stops every live command of a Worktree, as when its checkout is
// gone; Runtime's own runs decide, not what a desktop has seen.
func (r *scriptRuns) stopAll(ctx context.Context, worktree string) error {
	var errs []error
	for _, run := range r.list(worktree) {
		if run.State != "exited" {
			if _, err := r.stop(ctx, c.ScriptRunInput{WorktreeID: worktree, ScriptID: run.ScriptID}); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func (r *scriptRuns) publish(run c.ScriptRun) {
	if r.events != nil {
		_, _ = r.events.Publish(c.RuntimeEvent{Type: "script.runs.changed", ScriptRun: &run})
	}
}
