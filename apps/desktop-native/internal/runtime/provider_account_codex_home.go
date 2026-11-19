package runtime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

// PrepareCodexAccountHome implements the original home preparation after the
// caller resolves sharedCodexHome and verifies the managed account's ownership.
// It never links account-owned history directories to the shared home.
func PrepareCodexAccountHome(sharedHome, managedHome string) error {
	if runtime.GOOS == "windows" {
		return errors.New("Windows managed account junction support is not implemented")
	}
	for _, name := range []string{"config.toml", "AGENTS.md", "AGENTS.override.md", "hooks.json", "keybindings.json", "prompts", "rules", "skills", "plugins"} {
		if err := linkProviderSharedEntry(filepath.Join(sharedHome, name), filepath.Join(managedHome, name)); err != nil {
			return err
		}
	}
	for _, name := range []string{"sessions", "archived_sessions", "sqlite", "shell_snapshots", "worktrees", "cache", "logs"} {
		path := filepath.Join(managedHome, name)
		info, err := accountOptionalStat(path, true)
		if err != nil {
			return err
		}
		if info != nil && info.IsDir() {
			continue
		}
		if info != nil {
			if info.Mode()&os.ModeSymlink == 0 {
				return fmt.Errorf("Managed Codex home entry %s conflicts with account state.", name)
			}
			if err := os.Remove(path); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(path, 0777); err != nil {
			return err
		}
	}
	return nil
}

func accountOptionalStat(path string, link bool) (os.FileInfo, error) {
	var info os.FileInfo
	var err error
	if link {
		info, err = os.Lstat(path)
	} else {
		info, err = os.Stat(path)
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil, nil
	}
	return info, err
}

// linkProviderSharedEntry preserves unique local directory entries and only
// replaces directories whose immediate names are all supplied by shared config.
func linkProviderSharedEntry(source, target string) error {
	sourceInfo, err := accountOptionalStat(source, false)
	if err != nil {
		return err
	}
	targetInfo, err := accountOptionalStat(target, true)
	if err != nil {
		return err
	}
	if sourceInfo == nil {
		if targetInfo != nil && targetInfo.Mode()&os.ModeSymlink != 0 {
			return os.Remove(target)
		}
		return nil
	}
	directory := sourceInfo.IsDir()
	if targetInfo != nil && targetInfo.Mode()&os.ModeSymlink != 0 {
		left, leftErr := filepath.EvalSymlinks(source)
		right, rightErr := filepath.EvalSymlinks(target)
		if leftErr == nil && rightErr == nil && left == right {
			return nil
		}
		if err := os.Remove(target); err != nil {
			return err
		}
	} else if targetInfo != nil && targetInfo.IsDir() {
		if !directory {
			return nil
		}
		entries, err := os.ReadDir(target)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			// existsSync treats inaccessible shared entries as absent as well.
			if _, err := os.Stat(filepath.Join(source, entry.Name())); err != nil {
				return nil
			}
		}
		if err := os.RemoveAll(target); err != nil {
			return err
		}
	} else if targetInfo != nil {
		if directory {
			return nil
		}
		if err := os.Remove(target); err != nil {
			return err
		}
	}
	return os.Symlink(source, target)
}
