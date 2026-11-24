package runtime

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// codexProcess is one Chat's Codex app-server with the resources bound to its launch.
type codexProcess struct {
	client    *codex.Client
	session   *codex.Session
	launch    mcpLaunch
	onEvent   func(codex.Message)
	closeOnce sync.Once
	// rollout is the active rollout of rolloutThread, found once per process.
	rollout, rolloutThread string
}

func newCodexProcess(client *codex.Client, launch mcpLaunch) *codexProcess {
	ownProviderPIDs.Store(client.PID(), struct{}{})
	return &codexProcess{client: client, launch: launch}
}

func (p *codexProcess) PID() int { return p.client.PID() }

func (p *codexProcess) alive() bool {
	select {
	case <-p.client.Done():
		return false
	default:
		return p.session == nil || p.session.Err() == nil
	}
}

func (p *codexProcess) close() {
	p.closeOnce.Do(func() {
		if p.session != nil {
			p.session.Close()
		} else {
			p.client.Close()
		}
		select {
		case <-p.client.Done():
		case <-time.After(3 * time.Second):
		}
		ownProviderPIDs.Delete(p.client.PID())
		if p.launch.cleanup != nil {
			p.launch.cleanup()
		}
	})
}

// idle drains events; a session fails once its event buffer fills.
func (p *codexProcess) idle(stop <-chan struct{}, activity func()) {
	events := p.client.Events()
	if p.session != nil {
		events = p.session.Events()
	}
	for {
		select {
		case <-stop:
			return
		case message, ok := <-events:
			if !ok {
				return
			}
			if p.onEvent != nil {
				p.onEvent(message)
			}
			activity()
		}
	}
}

// startCodexProcess launches and initializes a Codex app-server for a Chat.
func (service *ChatService) startCodexProcess(ctx context.Context, thread c.ChatThread, config c.ProviderInstanceConfig, cwd string, env map[string]string, usageConfig c.ProviderInstanceConfig, usageAccount *string) (*codexProcess, error) {
	launch, err := service.prepareAgentLaunch(ctx, config, cwd, env, nil, thread.ID)
	if err != nil {
		return nil, err
	}
	var client *codex.Client
	entries := probeEnvironmentEntries(env)
	err = providers.LaunchProviderProcess(config.BinaryPath, cwd, entries, func(binary string) error {
		var err error
		client, err = codex.Start(binary, cwd, entries, launch.codex)
		return err
	})
	if err != nil {
		launch.cleanup()
		return nil, err
	}
	process := newCodexProcess(client, launch)
	process.onEvent = func(message codex.Message) {
		if message.Method == "account/rateLimits/updated" {
			service.usage.ingestCodexLimits(usageConfig, usageAccount, message.Params)
		}
	}
	release := service.resources.observeProcess(thread.WorkspaceID, "chat", thread.Title, client.PID)
	go func() {
		<-client.Done()
		release()
	}()
	if err = client.Initialize(ctx); err == nil {
		err = launch.verifyCodex(ctx, client, cwd)
	}
	if err != nil {
		process.close()
		return nil, err
	}
	return process, nil
}

// codexLaunchFingerprint covers what a Codex app-server reads at launch.
func (service *ChatService) codexLaunchFingerprint(config c.ProviderInstanceConfig, cwd string, env map[string]string, home string) string {
	dir := codexHome(env, home)
	return service.providerLaunchFingerprint(config, cwd, env, filepath.Join(dir, "config.toml"), filepath.Join(dir, "auth.json"))
}

// rolloutFor returns the active rollout of thread, found once per process.
func (p *codexProcess) rolloutFor(ctx context.Context, env map[string]string, home, thread string) string {
	if p.rolloutThread != thread || p.rollout == "" {
		p.rollout, _ = locateCodexRollout(ctx, codexHome(env, home), thread)
		p.rolloutThread = thread
	}
	return p.rollout
}

func (service *ChatService) prewarmCodex(thread c.ChatThread, target *chatLaunchTarget) {
	cwd := target.workspace.Path
	fingerprint := service.codexLaunchFingerprint(target.config, cwd, target.env, target.home)
	service.prewarmProvider(thread, target, fingerprint, func(ctx context.Context) (providerProcess, string, error) {
		process, err := service.startCodexProcess(ctx, thread, target.config, cwd, target.env, target.usageConfig, target.usageAccount)
		if err != nil {
			return nil, "", err
		}
		native := target.native
		if native == nil || native.ResumeCursor == nil || native.ResumeCursor.ThreadID == "" {
			return process, "", nil
		}
		// Load the existing thread now, so the turn's resume finds it warm.
		opened, err := process.client.OpenThread(ctx, codex.ThreadOptions{CWD: cwd, ResumeID: native.ResumeCursor.ThreadID, RuntimeMode: thread.RuntimeMode, Selection: target.selection})
		if err == nil {
			process.session, err = codex.NewSession(process.client, opened.Thread.ID)
		}
		rollout := ""
		if err == nil {
			if rollout = process.rolloutFor(ctx, target.env, target.home, opened.Thread.ID); rollout == "" {
				err = errors.New("Codex rollout not found")
			}
		}
		if err != nil {
			process.close()
			return nil, "", err
		}
		return process, rollout, nil
	})
}
