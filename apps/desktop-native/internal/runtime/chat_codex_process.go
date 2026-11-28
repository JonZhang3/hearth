package runtime

import (
	"context"
	"path/filepath"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// codexLaunchFingerprint covers what a Codex app-server reads at launch.
func (service *ChatService) codexLaunchFingerprint(config c.ProviderInstanceConfig, cwd string, env map[string]string, home string) string {
	dir := codexHome(env, home)
	return service.providerLaunchFingerprint(config, cwd, env, filepath.Join(dir, "config.toml"), filepath.Join(dir, "auth.json"))
}

// prewarmCodex starts the account's app-server and loads the Chat's thread
// into it, so the next Turn starts without either wait.
func (service *ChatService) prewarmCodex(thread c.ChatThread, target *chatLaunchTarget) {
	native := target.native
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		launch := codexHostLaunch{config: target.config, usageConfig: target.usageConfig, usageAccount: target.usageAccount, env: target.env, home: target.home}
		host, err := service.acquireCodexHost(ctx, launch)
		if err != nil {
			return
		}
		defer host.release()
		if native == nil || native.ResumeCursor == nil || native.ResumeCursor.ThreadID == "" {
			return
		}
		_, _ = service.openCodexThread(ctx, host, launch, codex.ThreadOptions{CWD: target.worktree.Path, ResumeID: native.ResumeCursor.ThreadID, RuntimeMode: thread.RuntimeMode, Selection: target.selection})
	}()
}
