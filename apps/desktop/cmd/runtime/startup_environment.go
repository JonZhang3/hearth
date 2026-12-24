package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// programPath keeps this process's PATH, on which it finds Providers, at what a
// program started now would get. When an enabled Provider is not on it, npm's
// folder for global packages follows: npm installs Providers there whether or
// not PATH has it.
type programPath struct {
	home       string
	configured func() ([]c.ProviderInstanceConfig, error)
	npmFile    string // Keeps npmFolder for the next launch, which need not wait for npm.

	mu        sync.Mutex
	npmFolder string // What npm last answered; it stays while npm does not answer.
}

func newProgramPath(home, npmFile string, configured func() ([]c.ProviderInstanceConfig, error)) *programPath {
	path := &programPath{home: home, npmFile: npmFile, configured: configured}
	if raw, err := os.ReadFile(npmFile); err == nil {
		if folder := string(raw); filepath.IsAbs(folder) && !strings.ContainsAny(folder, "\r\n"+string(os.PathListSeparator)) {
			path.npmFolder = folder
		}
	}
	return path
}

// load reads PATH anew, without asking npm.
func (p *programPath) load(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.read(ctx)
}

// findNpm asks npm for its folder if a Provider is still missing.
func (p *programPath) findNpm(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.askNpm(ctx)
}

// refresh does both, for tools and Providers installed since.
func (p *programPath) refresh(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.read(ctx)
	p.askNpm(ctx)
}

// find refreshes PATH for a Provider about to be used that is not on it.
func (p *programPath) find(ctx context.Context, config c.ProviderInstanceConfig) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lacks(os.Getenv("PATH"), config) {
		p.read(ctx)
		p.askNpm(ctx)
	}
}

func (p *programPath) read(ctx context.Context) {
	inherited := os.Getenv("PATH")
	path := currentPath(ctx, p.home)
	if path == "" {
		path = inherited
	}
	if p.npmFolder != "" && p.lacksAny(path) {
		path = joinNewFolders(path, p.npmFolder)
	}
	if path != inherited {
		_ = os.Setenv("PATH", path)
	}
}

func (p *programPath) askNpm(ctx context.Context) {
	path := os.Getenv("PATH")
	if !p.lacksAny(path) {
		return
	}
	folder := npmGlobalFolder(ctx, p.home, path)
	if folder == "" {
		return
	}
	if joined := joinNewFolders(path, folder); joined != path {
		_ = os.Setenv("PATH", joined)
	}
	if folder == p.npmFolder {
		return
	}
	p.npmFolder = folder
	err := os.MkdirAll(filepath.Dir(p.npmFile), 0700)
	if err == nil {
		err = os.WriteFile(p.npmFile, []byte(folder), 0600)
	}
	if err != nil {
		log.Printf("Remember npm's folder: %v", err)
	}
}

func (p *programPath) lacksAny(path string) bool {
	configs, err := p.configured()
	return err == nil && slices.ContainsFunc(configs, func(config c.ProviderInstanceConfig) bool { return p.lacks(path, config) })
}

// lacks reports an enabled Provider given by name that path does not have.
func (p *programPath) lacks(path string, config c.ProviderInstanceConfig) bool {
	if !config.Enabled || strings.ContainsAny(config.BinaryPath, `/\`) {
		return false
	}
	_, err := providers.ResolveExecutable(config.BinaryPath, p.home, []string{"PATH=" + path})
	return err != nil
}

// npmGlobalFolder asks npm where it puts the commands of global packages. It
// is empty without npm.
func npmGlobalFolder(ctx context.Context, home, path string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	environment := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(name, "PATH")
	})
	result, err := providers.RunProbeCommandResult(ctx, "npm", []string{"prefix", "--global"}, providers.ProbeCommandOptions{Cwd: home, Env: append(environment, "PATH="+path), Kind: "npm"})
	folder := strings.TrimSpace(result.Stdout)
	if err != nil || result.ExitCode != 0 || !filepath.IsAbs(folder) || strings.ContainsAny(folder, "\r\n"+string(os.PathListSeparator)) {
		return ""
	}
	if goruntime.GOOS != "windows" {
		folder = filepath.Join(folder, "bin")
	}
	return folder
}

// joinNewFolders appends the folders of added that path does not have.
func joinNewFolders(path, added string) string {
	key := func(folder string) string {
		if goruntime.GOOS == "windows" {
			folder = strings.ToLower(folder)
		}
		return filepath.Clean(folder)
	}
	seen := map[string]bool{}
	for _, folder := range filepath.SplitList(path) {
		seen[key(folder)] = true
	}
	separator := string(os.PathListSeparator)
	for _, folder := range filepath.SplitList(added) {
		if folder == "" || seen[key(folder)] {
			continue
		}
		seen[key(folder)] = true
		if path != "" {
			path = strings.TrimSuffix(path, separator) + separator
		}
		path += folder
	}
	return path
}

// Only operations that may launch a local executable wait for the shell probe.
func needsStartupPath(method string) bool {
	switch method {
	case "provider.list", "provider.applicationSettings.get", "provider.backgroundActivity.report", "provider.hostPower.update",
		"provider.cancelCommitMessageGeneration", "provider.piModels.get", "provider.piModels.save", "provider.openCodeProviders.get", "provider.openCodeProviders.save", "git.unwatch":
		return false
	case "chat.providerHistory.list", "chat.providerHistory.preview", "chat.providerHistory.import", "chat.branch.create", "chat.message.rewind", "chat.side.create", "chat.files.search", "chat.skills.list", "chat.mcp.status", "chat.thread.compact", "chat.suggestion.get", "chat.session.retry", "chat.turn.start", "chat.queue.action", "chat.manage", "chat.providerSession.unarchive", "chat.provider.prewarm", "terminal.attach",
		"project.add", "project.create", "project.clone", "project.remove", "project.remove.inspect",
		"project.refresh", "project.host.add", "project.host.bind", "project.host.sync", "project.host.unbind", "worktree.createOptions", "worktree.references.search",
		"worktree.create", "worktree.remove", "worktree.remove.inspect", "worktree.detach", "worktree.detach.inspect", "worktree.update",
		"sshPasswordless.configure", "sshPasswordless.revoke", "sshForward.create", "project.host.browse", "sshConnection.connect", "script.discover", "files.renameEntry", "files.searchChatPaths":
		return true
	}
	return strings.HasPrefix(method, "provider.") || strings.HasPrefix(method, "git.")
}
