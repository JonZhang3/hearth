package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var cloneProgressRecord = regexp.MustCompile(`([A-Za-z][A-Za-z ]{0,98}):\s+(\d{1,3})%`)
var clonePhaseNames = map[string]string{"Enumerating objects": "enumerating-objects", "Counting objects": "counting-objects", "Compressing objects": "compressing-objects", "Receiving objects": "receiving-objects", "Resolving deltas": "resolving-deltas", "Updating files": "updating-files", "Checking out files": "checking-out-files"}

type cloneProgressWriter struct {
	tail, last string
	publish    func(string, int)
	// report keeps the last lines that are not progress: why Git failed.
	report []string
}

// maxCloneReport bounds the lines kept from Git's output.
const maxCloneReport = 6

func (w *cloneProgressWriter) Write(data []byte) (int, error) {
	w.consume(string(data), false)
	return len(data), nil
}
func (w *cloneProgressWriter) consume(chunk string, flush bool) {
	text := w.tail + chunk
	parts := regexp.MustCompile(`[\r\n]+`).Split(text, -1)
	w.tail = parts[len(parts)-1]
	parts = parts[:len(parts)-1]
	if flush && w.tail != "" {
		parts = append(parts, w.tail)
		w.tail = ""
	}
	for _, part := range parts {
		match := cloneProgressRecord.FindStringSubmatch(part)
		if len(match) != 3 {
			line := strings.TrimSpace(part)
			if line != "" && !strings.HasPrefix(line, "Cloning into ") {
				w.report = append(w.report, line)
				w.report = w.report[max(0, len(w.report)-maxCloneReport):]
			}
			continue
		}
		phase := clonePhaseNames[strings.TrimSpace(match[1])]
		if phase == "" {
			phase = "cloning"
		}
		percent, _ := strconv.Atoi(match[2])
		percent = min(100, percent)
		key := phase + ":" + strconv.Itoa(percent)
		if key == w.last {
			continue
		}
		w.last = key
		if w.publish != nil {
			w.publish(phase, percent)
		}
	}
	// Git progress records are bounded; retain the suffix needed by the source regex.
	if len(w.tail) > 64*1024 {
		w.tail = w.tail[len(w.tail)-64*1024:]
	}
}

// Clone makes a Project of a repository it gets from a remote.
func (p *ProjectAdder) Clone(ctx context.Context, input c.ProjectCloneInput, progress func(string, int)) (*c.ProjectWithWorktrees, error) {
	destination, err := p.fetch(ctx, input, progress)
	if err != nil {
		return nil, err
	}
	result, err := p.Add(ctx, c.ProjectAddInput{Path: destination, Mode: "detect"})
	if err != nil {
		return nil, err
	}
	if result.Project == nil {
		return nil, sshPromptError("NOT_GIT_REPOSITORY", "The Project directory is not a Git repository.")
	}
	if progress != nil {
		progress("finalizing", 100)
	}
	return result.Project, nil
}

// cloneTimeout bounds a clone that nobody can end.
const cloneTimeout = 120 * time.Second

// fetch clones a repository into a new folder and returns that folder. It preserves partial
// clone directories on failure so existing user files are never recursively cleaned up.
func (p *ProjectAdder) fetch(ctx context.Context, input c.ProjectCloneInput, progress func(string, int)) (string, error) {
	destination, _, err := p.cloneDestination(input)
	if err != nil {
		return "", err
	}
	operation, cancel := context.WithTimeout(ctx, cloneTimeout)
	defer cancel()
	if err := gitClone(operation, input.RemoteURL, destination, progress); err != nil {
		return "", err
	}
	return destination, nil
}

// cloneDestination checks the folder that a clone makes, which can be there already if it
// is empty.
func (p *ProjectAdder) cloneDestination(input c.ProjectCloneInput) (destination string, exists bool, err error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return "", false, err
	}
	parsed, err := c.ParseProjectCloneInput(raw)
	if err != nil {
		return "", false, sshPromptError("INVALID_PROJECT_CLONE_INPUT", "The Git remote or destination is not supported.")
	}
	name, err := c.ProjectCloneDirectory(parsed.RemoteURL)
	if err != nil {
		return "", false, err
	}
	parent := p.expandHome(parsed.ParentPath)
	if !filepath.IsAbs(parent) {
		return "", false, sshPromptError("PROJECT_CLONE_DESTINATION_UNAVAILABLE", "The Project parent directory is invalid.")
	}
	if err := os.MkdirAll(parent, 0755); err != nil {
		return "", false, sshPromptError("PROJECT_CLONE_DESTINATION_UNAVAILABLE", "The Project parent directory cannot be accessed.")
	}
	parent, err = p.directory(parent)
	if err != nil {
		return "", false, sshPromptError("PROJECT_CLONE_DESTINATION_UNAVAILABLE", "The Project parent directory cannot be accessed.")
	}
	destination = filepath.Join(parent, name)
	if err := p.outsideWorkRoot(destination); err != nil {
		return "", false, err
	}
	entries, err := os.ReadDir(destination)
	if errors.Is(err, os.ErrNotExist) {
		return destination, false, nil
	}
	if err != nil || len(entries) > 0 {
		return "", false, sshPromptError("PROJECT_CLONE_DESTINATION_NOT_EMPTY", "The clone destination must be an empty directory.")
	}
	return destination, true, nil
}

// gitClone runs Git without letting it ask for anything, until ctx ends.
func gitClone(ctx context.Context, remote, destination string, progress func(string, int)) error {
	if progress != nil {
		progress("preparing", 0)
	}
	command := exec.CommandContext(ctx, "git", "clone", "--progress", "--", remote, destination)
	command.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -o BatchMode=yes", "LC_ALL=C")
	command.Stdout = io.Discard
	writer := &cloneProgressWriter{publish: progress}
	command.Stderr = writer
	configureProjectGit(command)
	command.WaitDelay = 2 * time.Second
	err := command.Run()
	writer.consume("", true)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return sshPromptError("PROJECT_CLONE_TIMEOUT", "Git clone timed out.")
	}
	if errors.Is(err, exec.ErrNotFound) {
		return sshPromptError("GIT_UNAVAILABLE", "Git is required to clone a repository.")
	}
	if err != nil {
		reason := strings.Join(writer.report, "\n")
		if reason == "" {
			reason = "Git could not clone the repository."
		}
		return sshPromptError("PROJECT_CLONE_FAILED", reason)
	}
	return nil
}

// Sync reads the folders of a Project again. It preserves the Project's identity
// even when Git reports a different canonical main-worktree path, and can't
// replace a remote binding with local discovery.
func (p *ProjectAdder) Sync(ctx context.Context, id string) (*c.ProjectWithWorktrees, error) {
	project, folders, err := p.localFolders(id)
	if err != nil {
		return nil, err
	}
	for i := range folders {
		if err := p.syncFolder(ctx, *project, &folders[i]); err != nil {
			return nil, err
		}
	}
	return p.projectWithWorktrees(id)
}

// localFolders reads a stored Project with its folders on this computer, of
// which there is at least one.
func (p *ProjectAdder) localFolders(id string) (*c.Project, []c.ProjectHostBinding, error) {
	project, err := p.storage.GetProject(id)
	if err != nil {
		return nil, nil, err
	}
	if project == nil {
		return nil, nil, sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
	}
	bindings, err := p.storage.ListProjectHostBindings(id)
	if err != nil {
		return nil, nil, err
	}
	folders := slices.DeleteFunc(bindings, func(binding c.ProjectHostBinding) bool { return binding.Host.Kind != "local" })
	if len(folders) == 0 {
		return nil, nil, sshPromptError("REMOTE_EXECUTION_REQUIRED", "The Project must be synchronized on its owning host.")
	}
	return project, folders, nil
}

// syncFolder records what one folder of a Project holds now.
func (p *ProjectAdder) syncFolder(ctx context.Context, project c.Project, binding *c.ProjectHostBinding) error {
	root, err := p.directory(binding.RootPath)
	if err != nil {
		return err
	}
	folder := localFolder{root: root, vcs: binding.VCS, records: p.inspect(ctx, root)}
	if len(folder.records) > 0 {
		if folder.root, err = p.directory(folder.records[0].path); err != nil {
			return err
		}
		folder.vcs = "git"
	} else if folder.vcs == "git" {
		probe, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, gitErr := projectGit(probe, 64*1024, false, "--version")
		cancel()
		if gitErr != nil {
			return sshPromptError("GIT_UNAVAILABLE", "Git is not available on this machine.")
		}
		return sshPromptError("NOT_GIT_REPOSITORY", "The Project directory is not a Git repository.")
	}
	return p.saveFolder(project, binding, folder)
}

// RefreshLocal refreshes the folders of a Project on this computer. Missing ones
// stay in the list with their original Worktree IDs and can recover when mounted
// again. Another folder's failure does not keep the rest from being read.
func (p *ProjectAdder) RefreshLocal(ctx context.Context, id string) (*c.ProjectWithWorktrees, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if id == c.StandaloneProjectID {
		return p.refreshStandalone()
	}
	binding, err := p.storage.GetLocalProjectBinding(id)
	if err != nil {
		return nil, err
	}
	if binding == nil {
		project, err := p.storage.GetProject(id)
		if err == nil && project == nil {
			err = sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
		}
		return nil, err
	}
	project, folders, err := p.localFolders(id)
	if err != nil {
		return nil, err
	}
	var failed error
	for i := range folders {
		folder := &folders[i]
		err := p.syncFolder(ctx, *project, folder)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil && folderGone(folder.RootPath) {
			err = p.storage.SyncWorktrees(id, nil, &folder.ID)
		}
		if failed == nil {
			failed = err
		}
	}
	if failed != nil {
		return nil, failed
	}
	return p.projectWithWorktrees(id)
}
