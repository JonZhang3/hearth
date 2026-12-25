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

// Clone uses the original noninteractive Git boundary and preserves partial clone
// directories on failure so existing user files are never recursively cleaned up.
func (p *ProjectAdder) Clone(ctx context.Context, input c.ProjectCloneInput, progress func(string, int)) (*c.ProjectWithWorktrees, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	parsed, err := c.ParseProjectCloneInput(raw)
	if err != nil {
		return nil, sshPromptError("INVALID_PROJECT_CLONE_INPUT", "The Git remote or destination is not supported.")
	}
	name, err := c.ProjectCloneDirectory(parsed.RemoteURL)
	if err != nil {
		return nil, err
	}
	parent := p.expandHome(parsed.ParentPath)
	if !filepath.IsAbs(parent) {
		return nil, sshPromptError("PROJECT_CLONE_DESTINATION_UNAVAILABLE", "The Project parent directory is invalid.")
	}
	if err := os.MkdirAll(parent, 0755); err != nil {
		return nil, sshPromptError("PROJECT_CLONE_DESTINATION_UNAVAILABLE", "The Project parent directory cannot be accessed.")
	}
	parent, err = p.directory(parent)
	if err != nil {
		return nil, sshPromptError("PROJECT_CLONE_DESTINATION_UNAVAILABLE", "The Project parent directory cannot be accessed.")
	}
	destination := filepath.Join(parent, name)
	if err := p.outsideWorkRoot(destination); err != nil {
		return nil, err
	}
	if info, err := os.Stat(destination); err == nil {
		if !info.IsDir() {
			return nil, sshPromptError("PROJECT_CLONE_DESTINATION_NOT_EMPTY", "The clone destination must be an empty directory.")
		}
		entries, err := os.ReadDir(destination)
		if err != nil || len(entries) > 0 {
			return nil, sshPromptError("PROJECT_CLONE_DESTINATION_NOT_EMPTY", "The clone destination must be an empty directory.")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, sshPromptError("PROJECT_CLONE_DESTINATION_NOT_EMPTY", "The clone destination must be an empty directory.")
	}
	if progress != nil {
		progress("preparing", 0)
	}
	operation, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	command := exec.CommandContext(operation, "git", "clone", "--progress", "--", parsed.RemoteURL, destination)
	command.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -o BatchMode=yes", "LC_ALL=C")
	command.Stdout = io.Discard
	writer := &cloneProgressWriter{publish: progress}
	command.Stderr = writer
	configureProjectGit(command)
	command.WaitDelay = 2 * time.Second
	err = command.Run()
	writer.consume("", true)
	if errors.Is(operation.Err(), context.DeadlineExceeded) {
		return nil, sshPromptError("PROJECT_CLONE_TIMEOUT", "Git clone timed out.")
	}
	if errors.Is(err, exec.ErrNotFound) {
		return nil, sshPromptError("GIT_UNAVAILABLE", "Git is required to clone a repository.")
	}
	if err != nil {
		reason := strings.Join(writer.report, "\n")
		if reason == "" {
			reason = "Git could not clone the repository."
		}
		return nil, sshPromptError("PROJECT_CLONE_FAILED", reason)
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

// Sync preserves Project identity even when Git reports a different canonical
// main-worktree path. It cannot replace a remote binding with local discovery.
func (p *ProjectAdder) Sync(ctx context.Context, id string) (*c.ProjectWithWorktrees, error) {
	project, err := p.storage.GetProject(id)
	if err != nil {
		return nil, err
	}
	if project == nil {
		return nil, sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
	}
	binding, err := p.storage.GetLocalProjectBinding(id)
	if err != nil {
		return nil, err
	}
	if binding == nil {
		return nil, sshPromptError("REMOTE_EXECUTION_REQUIRED", "The Project must be synchronized on its owning host.")
	}
	root, err := p.directory(project.RootPath)
	if err != nil {
		return nil, err
	}
	records := p.inspect(ctx, root)
	vcs := project.VCS
	if len(records) > 0 {
		root, err = p.directory(records[0].path)
		if err != nil {
			return nil, err
		}
		vcs = "git"
	} else if vcs == "git" {
		probe, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, gitErr := projectGit(probe, 64*1024, false, "--version")
		cancel()
		if gitErr != nil {
			return nil, sshPromptError("GIT_UNAVAILABLE", "Git is not available on this machine.")
		}
		return nil, sshPromptError("NOT_GIT_REPOSITORY", "The Project directory is not a Git repository.")
	}
	result, err := p.save(ctx, root, vcs, records, project)
	if err != nil {
		return nil, err
	}
	return result.Project, nil
}

// RefreshLocal refreshes an existing local binding. Missing paths stay in the
// list with their original Worktree IDs and can recover when mounted again.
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
	result, err := p.Sync(ctx, id)
	if err == nil || ctx.Err() != nil {
		return result, err
	}
	info, statErr := os.Stat(binding.RootPath)
	if errors.Is(statErr, os.ErrNotExist) || statErr == nil && !info.IsDir() {
		if saveErr := p.storage.SyncLocalWorktrees(id, nil); saveErr != nil {
			return nil, saveErr
		}
		projects, listErr := p.storage.ListProjects()
		if listErr != nil {
			return nil, listErr
		}
		for _, project := range projects {
			if project.Project.ID == id {
				return &project, nil
			}
		}
	}
	return nil, err
}
