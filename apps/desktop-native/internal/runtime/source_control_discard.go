package runtime

import (
	"context"
	"errors"
	"os"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

var errSourceDiscardStale = &c.RuntimeError{
	Code: "GIT_CHANGE_STALE", Message: "The selected changes no longer match. Refresh and confirm the operation again.",
}

func discardSourceChanges(ctx context.Context, root *os.Root, in c.SourceControlRequest) error {
	dir := root.Name()
	status, err := readSourceStatus(ctx, dir)
	if err != nil {
		return err
	}
	current := make(map[c.ExplorerGitDecoration]bool, len(status.Entries))
	legacy := map[string]c.ExplorerGitDecoration{}
	for _, entry := range status.Entries {
		if entry.Area != "unstaged" && entry.Area != "untracked" {
			continue
		}
		current[entry.ExplorerGitDecoration] = true
		if entry.Area == in.Area {
			if entry.PreviousPath != "" {
				legacy[entry.PreviousPath] = entry.ExplorerGitDecoration
			}
			legacy[entry.Path] = entry.ExplorerGitDecoration
		}
	}
	targets := in.DiscardTargets
	if len(targets) == 0 {
		if len(in.Paths) == 0 {
			return errors.New("Invalid Git change paths")
		}
		// Older single-area requests remain valid. A mixed discard needs the
		// confirmed area for each file so it cannot switch from restore to delete.
		if in.Area == "working-tree" {
			return errSourceDiscardStale
		}
		targets = make([]c.ExplorerGitDecoration, 0, len(in.Paths))
		for _, path := range in.Paths {
			target, exists := legacy[path]
			if !exists {
				return errSourceDiscardStale
			}
			targets = append(targets, target)
		}
	}

	tracked, untracked, renameTargets := []string{}, []string{}, []string{}
	seen := map[c.ExplorerGitDecoration]bool{}
	for _, target := range targets {
		if seen[target] {
			continue
		}
		seen[target] = true
		if !current[target] || !sourcePath(target.Path) || (target.PreviousPath != "" && !sourcePath(target.PreviousPath)) {
			return errSourceDiscardStale
		}
		switch {
		case target.Area == "untracked":
			info, err := root.Lstat(target.Path)
			if err != nil {
				return err
			}
			if info.IsDir() {
				return errSourceDiscardStale
			}
			untracked = append(untracked, target.Path)
		case target.Status == "renamed" && target.PreviousPath != "":
			tracked = append(tracked, target.PreviousPath)
			renameTargets = append(renameTargets, target.Path)
		default:
			tracked = append(tracked, target.Path)
		}
	}
	var emptyTree string
	if len(renameTargets) > 0 {
		// Git can recognize an unstaged rename when its new path is marked
		// intent-to-add. With renames disabled, only that unstaged addition is
		// absent from the index baseline. Never remove a staged destination.
		additions := map[string]bool{}
		args := []string{"diff", "--name-only", "--diff-filter=A", "--no-renames", "--ita-invisible-in-index", "-z", "--"}
		err := runSourcePathBatches(dir, args, renameTargets, func(args []string) error {
			out, err := sourceGit(ctx, dir, args...)
			for _, path := range strings.Split(out, "\x00") {
				additions[path] = true
			}
			return err
		})
		if err != nil {
			return err
		}
		for _, path := range renameTargets {
			if !additions[path] {
				return errSourceDiscardStale
			}
		}
		tree, err := sourceGit(ctx, dir, "hash-object", "-t", "tree", "--stdin")
		if err != nil {
			return err
		}
		emptyTree = strings.TrimSpace(tree)
	}
	var progress sourceChangeProgress
	write := func(args []string) error {
		_, err := sourceGit(ctx, dir, args...)
		return progress.record(err)
	}
	if err := runSourcePathBatches(dir, []string{"restore", "--worktree", "--"}, tracked, write); err != nil {
		return err
	}
	if err := runSourcePathBatches(dir, []string{"restore", "--staged", "--worktree", "--source=" + emptyTree, "--"}, renameTargets, write); err != nil {
		return err
	}
	for _, path := range untracked {
		if err := ctx.Err(); err != nil {
			return progress.record(err)
		}
		if err := progress.record(root.Remove(path)); err != nil {
			return err
		}
	}
	return nil
}
