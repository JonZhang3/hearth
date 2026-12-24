package runtime

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

var terminalLinkScheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
var terminalLinkPosition = regexp.MustCompile(`:([1-9][0-9]*)(?::([1-9][0-9]*))?$`)

func terminalLocalPath(path string) bool {
	return !strings.HasPrefix(path, "//") && !strings.HasPrefix(path, `\\`)
}

func terminalLinkDirectory(ctx context.Context, pane *terminalPane, value string) string {
	lower := strings.ToLower(value)
	if filepath.IsAbs(value) || strings.HasPrefix(value, "~/") || strings.HasPrefix(lower, "http:") ||
		strings.HasPrefix(lower, "https:") || strings.HasPrefix(lower, "file:") {
		return pane.cwd
	}
	pid := pane.term.ProcessID()
	if pane.providerLaunchDir != "" {
		if raw, err := os.ReadFile(filepath.Join(pane.providerLaunchDir, "agent-pid")); err == nil {
			if child, err := strconv.Atoi(string(raw)); err == nil && child > 0 {
				pid = child
			}
		}
	}
	cwd := terminalProcessDirectory(ctx, pid)
	if cwd == "" {
		cwd = pane.term.Dir()
	}
	if !filepath.IsAbs(cwd) || !terminalLocalPath(cwd) {
		cwd = pane.cwd
	}
	return cwd
}

func (s *TerminalService) resolveTerminalLink(ctx context.Context, value string, pane *terminalPane) (c.TerminalLink, error) {
	target, err := parseTerminalLink(value, terminalLinkDirectory(ctx, pane, value))
	if err != nil || target.Kind == "url" || target.Kind == "reveal" {
		return target, err
	}
	return s.locateTerminalLink(target)
}

// resolveHostedLink resolves a link of an SSH Terminal on its host. The desktop
// reaches that host's files only through a Worktree, where a script opens as
// text, so nothing here needs revealing and a path elsewhere is unavailable.
func (s *TerminalService) resolveHostedLink(ctx context.Context, value string, pane *terminalPane) (c.TerminalLink, error) {
	target, err := parseTerminalLink(value, terminalLinkDirectory(ctx, pane, value))
	if err != nil || target.Kind == "url" {
		return target, err
	}
	if target.Kind == "reveal" {
		info, err := os.Stat(target.Path)
		if err != nil {
			return target, err
		}
		target.Kind = "file"
		if info.IsDir() {
			target.Kind = "directory"
		}
	}
	if target, err = s.locateTerminalLink(target); err == nil && target.WorktreeID == "" {
		err = errors.New("The Terminal path is outside the Worktrees of this host.")
	}
	return target, err
}

// locateTerminalLink names the innermost Worktree holding a path.
func (s *TerminalService) locateTerminalLink(target c.TerminalLink) (c.TerminalLink, error) {
	projects, err := s.storage.ListProjects()
	if err != nil {
		return target, err
	}
	longest := 0
	for _, project := range projects {
		for _, worktree := range project.Worktrees {
			// Every file of the person is in the home directory; it is no
			// workspace to open them in.
			if worktree.ID == c.HomeWorktreeID || worktree.Availability != "available" || AssertLocalWorktree(s.storage, worktree.ID) != nil {
				continue
			}
			root, err := filepath.EvalSymlinks(worktree.Path)
			if err != nil || len(root) <= longest {
				continue
			}
			rel, err := filepath.Rel(root, target.Path)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				continue
			}
			longest, target.WorktreeID, target.RelativePath = len(root), worktree.ID, filepath.ToSlash(rel)
		}
	}
	if target.RelativePath == "." {
		target.Kind = "worktree"
	}
	return target, nil
}

func parseTerminalLink(value, cwd string) (c.TerminalLink, error) {
	unavailable := errors.New("The Terminal path is no longer available.")
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 8192 || strings.ContainsFunc(value, unicode.IsControl) || !terminalLocalPath(value) {
		return c.TerminalLink{}, unavailable
	}
	var target c.TerminalLink
	driveLetter := filepath.VolumeName(value) != ""
	if !driveLetter && terminalLinkScheme.MatchString(value) {
		// A bare filename can have a location suffix, such as main.go:42.
		scheme := strings.ToLower(terminalLinkScheme.FindString(value))
		if scheme == "http:" || scheme == "https:" || scheme == "file:" {
			link, err := url.Parse(value)
			if err != nil || link.User != nil || link.Opaque != "" {
				return target, unavailable
			}
			if scheme != "file:" {
				if link.Hostname() == "" {
					return target, unavailable
				}
				return c.TerminalLink{Kind: "url", URL: link.String()}, nil
			}
			if link.Host != "" && !strings.EqualFold(link.Host, "localhost") || !strings.HasPrefix(link.Path, "/") || !terminalLocalPath(link.Path) || strings.ContainsFunc(link.Path, unicode.IsControl) {
				return target, unavailable
			}
			value = link.Path
			if runtime.GOOS == "windows" && len(value) > 2 && value[2] == ':' {
				value = value[1:]
			}
		} else if suffix := terminalLinkPosition.FindStringSubmatchIndex(value); suffix == nil || strings.Contains(value[:suffix[0]], ":") {
			return target, unavailable
		}
	}
	if value == "~" || strings.HasPrefix(value, "~/") || strings.HasPrefix(value, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return target, unavailable
		}
		value = filepath.Join(home, strings.TrimLeft(value[1:], `/\`))
	}
	if !filepath.IsAbs(value) {
		value = filepath.Join(cwd, value)
	}
	resolved, err := filepath.EvalSymlinks(value)
	if err != nil {
		if suffix := terminalLinkPosition.FindStringSubmatch(value); suffix != nil {
			resolved, err = filepath.EvalSymlinks(strings.TrimSuffix(value, suffix[0]))
			target.Line, _ = strconv.Atoi(suffix[1])
			target.Column, _ = strconv.Atoi(suffix[2])
		}
	}
	if err != nil || !filepath.IsAbs(resolved) || !terminalLocalPath(resolved) {
		return target, unavailable
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
		return target, unavailable
	}
	target.Path, target.Kind = resolved, "file"
	if info.IsDir() {
		target.Kind = "directory"
	}
	for _, path := range []string{value, resolved} {
		if systemTargetNeedsReveal(path, info) {
			target.Kind = "reveal"
		}
	}
	return target, nil
}

// Reveal launchable items in the file manager so opening a path cannot run them.
func systemTargetNeedsReveal(path string, info os.FileInfo) bool {
	if info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
		return true
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".app", ".appimage", ".bat", ".cmd", ".command", ".com", ".desktop", ".exe", ".fish", ".hta", ".jar", ".js", ".jse", ".lnk", ".msi", ".pkg", ".pl", ".ps1", ".py", ".rb", ".reg", ".scpt", ".scr", ".sh", ".url", ".vbs", ".webloc", ".workflow", ".wsf", ".zsh":
		return true
	default:
		return false
	}
}
