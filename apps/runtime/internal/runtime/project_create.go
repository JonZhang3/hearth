package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Create makes a new repository and a Project of it.
func (p *ProjectAdder) Create(ctx context.Context, input c.ProjectCreateInput) (*c.ProjectWithWorktrees, error) {
	target, _, err := p.createRepository(ctx, input)
	if err != nil {
		return nil, err
	}
	result, err := p.Add(ctx, c.ProjectAddInput{Path: target, Mode: "detect"})
	if err != nil {
		return nil, err
	}
	if result.Project == nil {
		return nil, sshPromptError("NOT_GIT_REPOSITORY", "The Project directory is not a Git repository.")
	}
	return result.Project, nil
}

// createRepository makes a folder with a new repository in it, or leaves nothing behind.
// It validates both Git identities before touching the target. existed tells that there was
// an empty folder before.
func (p *ProjectAdder) createRepository(ctx context.Context, input c.ProjectCreateInput) (target string, existed bool, err error) {
	raw, _ := json.Marshal(input)
	parsed, err := c.ParseProjectCreateInput(raw)
	if err != nil {
		return "", false, sshPromptError("INVALID_PROJECT_CREATE_INPUT", "The Project name or parent directory is invalid.")
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	_, err = projectGit(probe, 64*1024, true, "--version")
	cancel()
	if err != nil {
		return "", false, sshPromptError("GIT_UNAVAILABLE", "Git is required to create a new Project.")
	}
	for _, identity := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		probe, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err = projectGit(probe, 64*1024, true, "var", identity)
		cancel()
		if err != nil {
			return "", false, projectCreateGitError(err, "Git could not validate the author identity for the new Project.")
		}
	}
	parent := p.expandHome(parsed.ParentPath)
	if !filepath.IsAbs(parent) {
		return "", false, sshPromptError("PROJECT_CREATE_PARENT_UNAVAILABLE", "The Project parent directory is invalid.")
	}
	if err = os.MkdirAll(parent, 0755); err != nil {
		return "", false, sshPromptError("PROJECT_CREATE_PARENT_UNAVAILABLE", "The Project parent directory cannot be accessed.")
	}
	parent, err = p.directory(parent)
	if err != nil {
		return "", false, sshPromptError("PROJECT_CREATE_PARENT_UNAVAILABLE", "The Project parent directory cannot be accessed.")
	}
	target = filepath.Join(parent, parsed.Name)
	if err = p.outsideWorkRoot(target); err != nil {
		return "", false, err
	}
	if info, statErr := os.Stat(target); statErr == nil {
		if !info.IsDir() {
			return "", false, sshPromptError("PROJECT_CREATE_TARGET_NOT_EMPTY", "The Project target must be an empty directory.")
		}
		entries, readErr := os.ReadDir(target)
		if readErr != nil || len(entries) > 0 {
			return "", false, sshPromptError("PROJECT_CREATE_TARGET_NOT_EMPTY", "The Project target must be an empty directory.")
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", false, sshPromptError("PROJECT_CREATE_TARGET_NOT_EMPTY", "The Project target must be an empty directory.")
	}
	err = os.Mkdir(target, 0755)
	existed = errors.Is(err, os.ErrExist)
	if err != nil && !existed {
		return "", false, sshPromptError("PROJECT_CREATE_TARGET_UNAVAILABLE", "The Project target cannot be created.")
	}
	for _, args := range [][]string{{"-C", target, "init"}, {"-C", target, "commit", "--allow-empty", "-m", "Initial commit"}} {
		operation, cancel := context.WithTimeout(ctx, 30*time.Second)
		_, err = projectGit(operation, 1024*1024, true, args...)
		cancel()
		if err != nil {
			_ = clearFolder(target, existed)
			return "", false, projectCreateGitError(err, "Git could not initialize the new Project.")
		}
	}
	return target, existed, nil
}

func projectCreateGitError(err error, fallback string) error {
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "author identity unknown") || strings.Contains(message, "committer identity unknown") || strings.Contains(message, "unable to auto-detect email address") || strings.Contains(message, "empty ident name") {
		return sshPromptError("PROJECT_CREATE_GIT_IDENTITY_REQUIRED", "Git author identity is not configured. Configure user.name and user.email, then try again.")
	}
	return sshPromptError("PROJECT_CREATE_FAILED", fallback)
}

// projectGitFailure keeps bounded stderr internal so callers can classify Git
// failures without publishing raw process output or credentials to the UI.
type projectGitFailure struct {
	cause  error
	stderr string
}

func (e *projectGitFailure) Error() string { return e.cause.Error() + ": " + e.stderr }
func (e *projectGitFailure) Unwrap() error { return e.cause }
