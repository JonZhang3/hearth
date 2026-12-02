package runtime

import (
	"context"
	"path/filepath"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// piProcess is a Pi RPC process bound to the session file it opened.
type piProcess struct {
	*lineProcess
	session string
	side    bool
}

// piLaunchFingerprint covers what a Pi process reads at launch.
func (service *ChatService) piLaunchFingerprint(config c.ProviderInstanceConfig, cwd string, env map[string]string, home string) string {
	dir := hookTarget("pi", env, home, cwd).Directory
	return service.providerLaunchFingerprint(config, cwd, env,
		filepath.Join(dir, "settings.json"), filepath.Join(dir, "auth.json"),
		filepath.Join(cwd, ".pi", "settings.json"))
}

// startPiProcess launches Pi in RPC mode on a session file, or a new session.
func (service *ChatService) startPiProcess(ctx context.Context, thread c.ChatThread, config c.ProviderInstanceConfig, cwd string, env map[string]string, session string) (*piProcess, error) {
	launch, err := service.prepareAgentLaunch(ctx, config, cwd, env, config.LaunchArgs, thread)
	if err != nil {
		return nil, err
	}
	args := append(append([]string{}, launch.arguments...), "--mode", "rpc")
	if thread.IsSideChat() {
		args = append(args, "--append-system-prompt", sideChatBoundary+"\n\n"+sideReadInstruction(*thread.ParentThreadID))
	}
	if launch.browserPolicy != "" {
		args = append(args, "--append-system-prompt", launch.browserPolicy)
	}
	if session != "" {
		args = append(args, "--session", session)
	}
	base, err := service.startLineProcess(thread, config, cwd, env, args, launch)
	if err != nil {
		return nil, err
	}
	return &piProcess{lineProcess: base, session: session, side: thread.IsSideChat()}, nil
}

func (service *ChatService) prewarmPi(thread c.ChatThread, target *chatLaunchTarget) {
	if thread.InteractionMode == "plan" {
		return
	}
	cwd := target.worktree.Path
	target.env["PI_SKIP_VERSION_CHECK"] = "1"
	var session string
	if native := target.native; native != nil && native.ResumeCursor != nil {
		session = native.ResumeCursor.ThreadID
		if _, ok := statSessionFile(session); !ok {
			return
		}
	}
	fingerprint := service.piLaunchFingerprint(target.config, cwd, target.env, target.home)
	service.prewarmProvider(thread, target, fingerprint, func(ctx context.Context) (providerProcess, string, error) {
		process, err := service.startPiProcess(ctx, thread, target.config, cwd, target.env, session)
		if err != nil {
			return nil, "", err
		}
		return process, session, nil
	})
}
