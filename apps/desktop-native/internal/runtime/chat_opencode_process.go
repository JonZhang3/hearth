package runtime

import (
	"context"
	"maps"
	"path/filepath"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// openCodeProcess is a Chat's own OpenCode server. OpenCode reads sessions
// from its storage on every request, so a kept server never serves a stale
// copy of one another client changed.
type openCodeProcess struct {
	request   openCodeRequest
	stop      func()
	pid       int
	exited    <-chan struct{}
	launch    mcpLaunch
	closeOnce sync.Once
}

func (p *openCodeProcess) PID() int { return p.pid }

func (p *openCodeProcess) alive() bool {
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

func (p *openCodeProcess) close() {
	p.closeOnce.Do(func() {
		p.stop()
		ownProviderPIDs.Delete(p.pid)
		forgetKeptServer(p.pid)
		p.launch.cleanup()
	})
}

// idle has nothing to drain: a turn subscribes to server events only while it runs.
func (p *openCodeProcess) idle(stop <-chan struct{}, _ func()) { <-stop }

// openCodeLaunchFingerprint covers what an OpenCode server reads at launch.
func (service *ChatService) openCodeLaunchFingerprint(config c.ProviderInstanceConfig, cwd string, env map[string]string, home string) string {
	dir := nativeHookTarget("opencode", env, home, cwd).Directory
	data := env["XDG_DATA_HOME"]
	if !filepath.IsAbs(data) {
		data = filepath.Join(home, ".local", "share")
	}
	return service.providerLaunchFingerprint(config, cwd, env,
		filepath.Join(dir, "opencode.json"), filepath.Join(dir, "opencode.jsonc"), filepath.Join(data, "opencode", "auth.json"),
		filepath.Join(cwd, "opencode.json"), filepath.Join(cwd, "opencode.jsonc"), filepath.Join(cwd, ".opencode"))
}

// startOpenCodeProcess launches a Chat's own server with its MCP launch.
func (service *ChatService) startOpenCodeProcess(ctx context.Context, thread c.ChatThread, config c.ProviderInstanceConfig, cwd string, env map[string]string) (*openCodeProcess, error) {
	env = maps.Clone(env)
	launch, err := service.prepareAgentLaunch(ctx, config, cwd, env, config.LaunchArgs, thread.ID)
	if err != nil {
		return nil, err
	}
	config.LaunchArgs = launch.arguments
	p := &openCodeProcess{launch: launch}
	// The server outlives this request; its own context ends with close.
	serverCtx, cancel := context.WithCancel(context.Background())
	stop := context.AfterFunc(ctx, cancel)
	request, closeServer, err := startOpenCodeWorkspace(serverCtx, config, cwd, env, func(pid int, exited <-chan struct{}) func() {
		p.pid, p.exited = pid, exited
		ownProviderPIDs.Store(pid, struct{}{})
		recordKeptServer(pid)
		return service.resources.observeProcess(thread.WorkspaceID, "chat", thread.Title, func() int { return pid })
	})
	stop()
	if err != nil {
		cancel()
		ownProviderPIDs.Delete(p.pid)
		forgetKeptServer(p.pid)
		launch.cleanup()
		return nil, err
	}
	p.request = request
	p.stop = func() { closeServer(); cancel() }
	return p, nil
}

func (service *ChatService) prewarmOpenCode(thread c.ChatThread, target *chatLaunchTarget) {
	if target.config.ServerURL != nil {
		return // A configured server is already running.
	}
	cwd := target.workspace.Path
	fingerprint := service.openCodeLaunchFingerprint(target.config, cwd, target.env, target.home)
	service.prewarmProvider(thread, target, fingerprint, func(ctx context.Context) (providerProcess, string, error) {
		process, err := service.startOpenCodeProcess(ctx, thread, target.config, cwd, target.env)
		if err != nil {
			return nil, "", err
		}
		return process, "", nil
	})
}
