package runtime

import (
	"context"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// createCodexSideChat forks a persistent side chat in the account's shared
// app-server. Codex attaches the fork to its parent, so it survives restarts
// and is deleted with it; the parent may be running a Turn meanwhile, as the
// fork and both threads' Turns all run in the one app-server that may write them.
func (service *ChatService) createCodexSideChat(ctx context.Context, parent c.ChatThread, native chatNativeSession, usageConfig, config c.ProviderInstanceConfig, env map[string]string, home, cwd, id string) (*c.ChatThreadSnapshot, error) {
	if native.ModelSelection == nil {
		return nil, sshPromptError("PROVIDER_MODEL_UNAVAILABLE", "The Chat's model is not ready.")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	launch := codexHostLaunch{config: config, usageConfig: usageConfig, usageAccount: chatAccount(parent), env: env, home: home}
	host, err := service.acquireCodexHost(ctx, launch)
	if err != nil {
		return nil, err
	}
	defer host.release()
	source, err := service.openCodexThread(ctx, host, launch, codex.ThreadOptions{CWD: cwd, ResumeID: native.ResumeCursor.ThreadID, RuntimeMode: parent.RuntimeMode, Selection: native.ModelSelection})
	if err != nil {
		return nil, err
	}
	// The fork keeps its parent's agent tools but gets its own MCP bindings,
	// released with it rather than with the parent.
	mcp, err := service.prepareCodexThreadMCP(ctx, launch, cwd)
	if err != nil {
		return nil, err
	}
	client := host.host.Client()
	forked, err := client.ForkSide(ctx, codex.SideForkOptions{ThreadID: source.Thread.ID, CWD: cwd, RuntimeMode: parent.RuntimeMode, Selection: native.ModelSelection, Config: codexThreadConfig(mcp), Policy: sideChatPolicy, Boundary: sideChatBoundary})
	if err != nil {
		mcp.cleanup()
		return nil, err
	}
	host.markLoaded(forked.Thread.ID, mcp.cleanup)
	if err = mcp.verifyCodexThread(ctx, client, forked.Thread.ID); err != nil {
		_ = client.Request(context.Background(), "thread/delete", map[string]string{"threadId": forked.Thread.ID}, nil)
		host.forget(forked.Thread.ID)
		return nil, err
	}
	child, err := service.commitSideChat(parent, native, id, forked.Thread.ID, forked.Thread.ID, c.ChatSideModeFull)
	if err != nil {
		_ = client.Request(context.Background(), "thread/delete", map[string]string{"threadId": forked.Thread.ID}, nil)
		host.forget(forked.Thread.ID)
		return nil, err
	}
	return service.publish(child.ID)
}
