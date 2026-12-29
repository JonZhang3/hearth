package main

import (
	"os"
	"path/filepath"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Set by the development launcher, including bundles opened from Finder.
var developmentBuild string

func defaultDesktopPaths() (string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	if developmentBuild != "1" {
		return filepath.Join(home, ".hearth"), filepath.Join(home, "hearth", "work"), nil
	}
	data := filepath.Join(home, ".hearth-dev")
	work := filepath.Join(home, "hearth-dev", "work")
	return data, work, nil
}

// homeRelativePath shows a local path under the user's home as "~/…", as
// shells and file managers do. Only local paths qualify: a remote host's home
// is another machine's, even when the text matches.
func homeRelativePath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	trimmed := strings.TrimRight(path, `/\`)
	if trimmed == home {
		return "~"
	}
	if strings.HasPrefix(trimmed, home+string(os.PathSeparator)) {
		return "~" + trimmed[len(home):]
	}
	return path
}

// worktreeDisplayPath is where w is on disk, shortened under the home
// directory when the checkout is on this machine.
func worktreeDisplayPath(project c.ProjectWithWorktrees, w c.Worktree) string {
	if binding := worktreeBinding(project, w); binding != nil && binding.Host.Kind != "local" {
		return w.Path
	}
	return homeRelativePath(worktreeFolder(w))
}

// worktreeFolder is what a Worktree takes on disk: the folder with the checkouts of all its
// repositories if it has one, or else its only checkout.
func worktreeFolder(w c.Worktree) string {
	if w.Shared() {
		return filepath.Dir(w.Path)
	}
	return w.Path
}

// projectDisplayPath is the Project's root as its main checkout presents it.
func projectDisplayPath(project c.ProjectWithWorktrees) string {
	for _, w := range project.Worktrees {
		if w.IsMainWorktree && w.Path == project.Project.RootPath {
			return worktreeDisplayPath(project, w)
		}
	}
	if project.HostBindings != nil {
		for _, binding := range *project.HostBindings {
			if binding.Host.Kind != "local" && binding.RootPath == project.Project.RootPath {
				return project.Project.RootPath
			}
		}
	}
	return homeRelativePath(project.Project.RootPath)
}
