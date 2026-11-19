package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
	"github.com/google/uuid"
)

type composerCodexSession struct {
	*codex.Client
	release func()
}

func (session *composerCodexSession) Close() {
	session.Client.Close()
	session.release()
}

// Only the same local Codex execution context used for Chat can run these actions.
func (service *ChatService) composerCodexClient(ctx context.Context, thread c.ChatThread, resume, managed bool) (*composerCodexSession, string, error) {
	notReady := func() (*composerCodexSession, string, error) {
		return nil, "", sshPromptError("PROVIDER_NOT_READY", "The selected Chat provider is unavailable for this action.")
	}
	if service.registry == nil || thread.ProviderInstanceID == nil || thread.ModelID == nil ||
		(len(thread.ProviderAccountID) > 0 && string(thread.ProviderAccountID) != "null") {
		return notReady()
	}
	config, err := service.registry.Config(*thread.ProviderInstanceID)
	if err != nil {
		return nil, "", err
	}
	if config == nil || !config.Enabled || config.Kind != "codex" {
		return notReady()
	}
	workspace, err := service.storage.GetWorkspace(thread.WorkspaceID)
	if err != nil {
		return nil, "", err
	}
	binding, err := service.storage.ResolveWorkspaceBinding(thread.WorkspaceID)
	if err != nil {
		return nil, "", err
	}
	if workspace == nil || workspace.Availability != "available" || binding == nil || binding.Host.Kind != "local" {
		return notReady()
	}
	var cursor string
	if resume {
		session, err := service.storage.readChatNativeSession(thread.ID)
		if err != nil {
			return nil, "", err
		}
		if session == nil || session.ProviderInstanceID != config.InstanceID || session.Provider != "codex" ||
			session.CWD != workspace.Path || session.ResumeCursor == nil || session.ResumeCursor.ThreadID == "" {
			return notReady()
		}
		cursor = session.ResumeCursor.ThreadID
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, "", err
	}
	env, err := BuildProviderEnvironment(*config, environmentMap(), nil, home, workspace.Path)
	if err != nil {
		return nil, "", err
	}
	launch := mcpLaunch{cleanup: func() {}}
	if managed {
		launch, err = service.mcp.prepareLaunch(ctx, *config, workspace.Path, env, nil)
		if err != nil {
			return nil, "", err
		}
	}
	entries := probeEnvironmentEntries(env)
	var client *codex.Client
	err = providers.LaunchProviderProcess(config.BinaryPath, workspace.Path, entries, func(binary string) error {
		client, err = codex.Start(binary, workspace.Path, entries, launch.codex)
		return err
	})
	if err != nil {
		launch.cleanup()
		return nil, "", err
	}
	session := &composerCodexSession{client, launch.cleanup}
	stop := context.AfterFunc(ctx, session.Close)
	defer stop()
	if err := client.Initialize(ctx); err != nil {
		session.Close()
		return nil, "", err
	}
	if err := launch.verifyCodex(ctx, client, workspace.Path); err != nil {
		session.Close()
		return nil, "", err
	}

	if resume {
		registry, err := service.registry.Capture()
		if err != nil {
			session.Close()
			return nil, "", err
		}
		selection := registry.ResolveOperationalSelection(c.ModelSelection{InstanceID: config.InstanceID, Model: *thread.ModelID, Options: thread.ModelOptions})
		if selection == nil {
			session.Close()
			return notReady()
		}
		opened, err := client.OpenThread(ctx, codex.ThreadOptions{CWD: workspace.Path, ResumeID: cursor, RuntimeMode: thread.RuntimeMode, Selection: selection})
		if err != nil {
			session.Close()
			return nil, "", err
		}
		cursor = opened.Thread.ID
	}
	return session, cursor, nil
}

func (service *ChatService) composerMCPStatus(ctx context.Context, id string) ([]c.ChatComposerMCPServer, error) {
	snapshot, err := service.storage.ReadChatSnapshot(id, 1, nil)
	if err != nil {
		return nil, err
	}
	if snapshot.Thread.ArchivedAt != nil {
		return nil, errors.New("Chat is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client, _, err := service.composerCodexClient(ctx, snapshot.Thread, false, true)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	var result []c.ChatComposerMCPServer
	var next *string
	for range 20 {
		var page struct {
			Data []struct {
				Name, Status, State, Error string
				AuthStatus                 string
				RuntimeStatus, ToolsError  string
				Tools                      map[string]json.RawMessage
				Connected                  *bool
			}
			NextCursor *string
		}
		input := map[string]any{"detail": "toolsAndAuthOnly"}
		if next != nil {
			input["cursor"] = *next
		}
		if err := client.Request(ctx, "mcpServerStatus/list", input, &page); err != nil {
			return nil, err
		}
		for _, row := range page.Data {
			if row.Name == "" {
				continue
			}
			status := row.Status
			if status == "" {
				status = row.State
			}
			if status == "" {
				status = row.RuntimeStatus
			}
			if status == "" && (row.Connected != nil && *row.Connected || row.Tools != nil && row.ToolsError == "" && row.AuthStatus != "notLoggedIn") {
				status = "connected"
			}
			switch strings.ToLower(status) {
			case "connected", "ready", "ok", "online", "success":
				status = "connected"
			case "connecting", "starting", "pending":
				status = "connecting"
			case "error", "failed", "failure", "authenticationrequired":
				status = "error"
			default:
				status = "disconnected"
			}
			failure := ""
			if row.Error != "" || row.ToolsError != "" {
				failure = "MCP_OPERATION_FAILED"
			}
			result = append(result, c.ChatComposerMCPServer{Name: row.Name, Status: status, Error: failure})
		}
		if page.NextCursor == nil || *page.NextCursor == "" {
			return result, nil
		}
		next = page.NextCursor
	}
	return nil, errors.New("MCP server status pagination did not complete")
}

func (service *ChatService) startComposerCompaction(id string) (*c.ChatThreadSnapshot, error) {
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.closed || service.live[id] != nil {
		return nil, errors.New("Chat is busy")
	}
	snapshot, err := service.storage.ReadChatSnapshot(id, 1, nil)
	if err != nil {
		return nil, err
	}
	if snapshot == nil || snapshot.Thread.ArchivedAt != nil || snapshot.Thread.Status == "running" ||
		snapshot.Thread.MessageCount == 0 || snapshot.Thread.ProviderInstanceID == nil {
		return nil, errors.New("Chat is unavailable for compaction")
	}
	thread := snapshot.Thread
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	execution := &chatExecution{cancel: cancel, done: make(chan struct{}), workspaceID: thread.WorkspaceID, providerInstanceID: *thread.ProviderInstanceID}
	activity := c.ChatActivity{ID: uuid.NewString(), ThreadID: id, Kind: "compaction", EventType: "context.compaction.started", Status: "running", Payload: map[string]any{}, CreatedAt: chatNow(), UpdatedAt: chatNow()}
	if err := service.storage.mutateChat(id, func(current *c.ChatThread, write *chatWrite) error {
		activity.Ordinal = current.NextOrdinal
		current.NextOrdinal++
		write.Activities = append(write.Activities, activity)
		return nil
	}); err != nil {
		cancel()
		return nil, err
	}
	service.live[id] = execution
	go func() {
		defer close(execution.done)
		defer service.releaseExecution(id, execution)
		defer cancel()
		failure := service.runComposerCompaction(ctx, thread)
		execution.mu.Lock()
		stopped := !execution.stoppedAt.IsZero()
		execution.mu.Unlock()
		activity.Status, activity.EventType = "completed", "context.compaction.completed"
		if stopped {
			activity.Status, activity.EventType = "interrupted", "context.compaction.cancelled"
		} else if failure != nil {
			activity.Status, activity.EventType, activity.Detail = "failed", "context.compaction.failed", failure.Error()
		}
		activity.UpdatedAt = chatNow()
		if err := service.storage.mutateChat(id, func(_ *c.ChatThread, write *chatWrite) error {
			write.Activities = append(write.Activities, activity)
			return nil
		}); err != nil {
			return
		}
		_, _ = service.publish(id)
	}()
	return service.publish(id)
}

func (service *ChatService) runComposerCompaction(ctx context.Context, thread c.ChatThread) error {
	client, id, err := service.composerCodexClient(ctx, thread, true, true)
	if err != nil {
		return err
	}
	defer client.Close()
	if err := client.Request(ctx, "thread/compact/start", map[string]string{"threadId": id}, nil); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event, ok := <-client.Events():
			if !ok {
				return errors.New("Codex disconnected during compaction")
			}
			if event.Method != "item/completed" && event.Method != "turn/completed" {
				continue
			}
			var body struct {
				ThreadID string
				Item     struct{ Type string }
				Turn     struct{ Status string }
			}
			if json.Unmarshal(event.Params, &body) != nil || body.ThreadID != id {
				continue
			}
			if event.Method == "item/completed" && body.Item.Type == "contextCompaction" {
				return nil
			}
			if event.Method == "turn/completed" {
				if body.Turn.Status == "completed" {
					return nil
				}
				return errors.New("Codex context compaction " + body.Turn.Status)
			}
		}
	}
}
