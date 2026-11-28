package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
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
	if resume {
		// Another app-server is about to load this thread.
		service.releaseIdleProvider(thread.ID)
	}
	notReady := func() (*composerCodexSession, string, error) {
		return nil, "", sshPromptError("PROVIDER_NOT_READY", "The selected Chat provider is unavailable for this action.")
	}
	if service.registry == nil || thread.ProviderInstanceID == nil || thread.ModelID == nil {
		return notReady()
	}
	config, err := service.registry.Config(*thread.ProviderInstanceID)
	if err != nil {
		return nil, "", err
	}
	if config == nil || !config.Enabled || config.Kind != "codex" {
		return notReady()
	}
	worktree, err := service.storage.GetWorktree(thread.WorktreeID)
	if err != nil {
		return nil, "", err
	}
	binding, err := service.storage.ResolveWorktreeBinding(thread.WorktreeID)
	if err != nil {
		return nil, "", err
	}
	if worktree == nil || worktree.Availability != "available" || binding == nil || binding.Host.Kind != "local" {
		return notReady()
	}
	var cursor string
	if resume {
		session, err := service.storage.readChatNativeSession(thread.ID)
		if err != nil {
			return nil, "", err
		}
		if session == nil || session.ProviderInstanceID != config.InstanceID || session.Provider != "codex" ||
			!equalChatAccounts(session.ProviderAccountID, thread.ProviderAccountID) || session.CWD != worktree.Path || session.ResumeCursor == nil || session.ResumeCursor.ThreadID == "" {
			return notReady()
		}
		cursor = session.ResumeCursor.ThreadID
	}
	owned, env, _, err := service.chatLaunchEnvironment(thread, *config, worktree.Path)
	if err != nil {
		return nil, "", err
	}
	config = &owned

	launch := mcpLaunch{cleanup: func() {}}
	if managed {
		launch, err = service.mcp.prepareLaunch(ctx, *config, worktree.Path, env, nil)
		if err != nil {
			return nil, "", err
		}
	}
	entries := probeEnvironmentEntries(env)
	var client *codex.Client
	err = providers.LaunchProviderProcess(config.BinaryPath, worktree.Path, entries, func(binary string) error {
		client, err = codex.Start(binary, worktree.Path, entries, launch.codex)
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
	if err := launch.verifyCodex(ctx, client, worktree.Path); err != nil {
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
		opened, err := client.OpenThread(ctx, codex.ThreadOptions{CWD: worktree.Path, ResumeID: cursor, RuntimeMode: thread.RuntimeMode, Selection: selection})
		if err != nil {
			session.Close()
			return nil, "", err
		}
		cursor = opened.Thread.ID
	}
	return session, cursor, nil
}

func composerMCPState(status string) string {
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
	return status
}

func composerProviderMCPStatus(ctx context.Context, cfg c.ProviderInstanceConfig, env map[string]string, cwd string) ([]c.ChatComposerMCPServer, error) {
	type server struct{ Name, Status, Error string }
	var rows []server
	switch cfg.Kind {
	case "opencode":
		call, closeClient, err := openCodeWorktree(ctx, cfg, cwd, env)
		if err != nil {
			return nil, err
		}
		defer closeClient()
		var status map[string]server
		if _, err = call(ctx, "GET", "/mcp", nil, &status); err != nil {
			return nil, err
		}
		for name, row := range status {
			row.Name = name
			rows = append(rows, row)
		}
	case "claude":
		var status struct{ MCPServers []server }
		claudeLaunchEnvironment(env)
		err := readClaudeControl(ctx, cfg, providers.ProbeCommandOptions{Cwd: cwd, Kind: cfg.Kind, Env: probeEnvironmentEntries(env)}, "mcp_status", &status)
		if err != nil {
			return nil, err
		}
		rows = status.MCPServers
	default:
		return nil, errors.New("Provider does not support MCP status")
	}
	result := make([]c.ChatComposerMCPServer, 0, len(rows))
	for _, row := range rows {
		if row.Name == "" {
			continue
		}
		item := c.ChatComposerMCPServer{Name: row.Name, Status: composerMCPState(row.Status)}
		if row.Error != "" {
			item.Error = "MCP_OPERATION_FAILED"
		}
		result = append(result, item)
	}
	slices.SortFunc(result, func(a, b c.ChatComposerMCPServer) int { return strings.Compare(a.Name, b.Name) })
	return result, nil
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
	thread := snapshot.Thread
	if service.registry == nil || thread.ProviderInstanceID == nil {
		return nil, errors.New("Provider unavailable")
	}
	cfg, err := service.registry.Config(*thread.ProviderInstanceID)
	if err != nil {
		return nil, err
	}
	if cfg == nil || !cfg.Enabled {
		return nil, errors.New("Provider unavailable")
	}
	if cfg.Kind != "codex" {
		worktree, err := service.historyWorktree(thread.WorktreeID)
		if err != nil {
			return nil, err
		}
		config, env, _, err := service.chatLaunchEnvironment(thread, *cfg, worktree.Path)
		if err != nil {
			return nil, err
		}
		launch, err := service.mcp.prepareLaunch(ctx, config, worktree.Path, env, config.LaunchArgs)
		if err != nil {
			return nil, err
		}
		defer launch.cleanup()
		config.LaunchArgs = launch.arguments
		return composerProviderMCPStatus(ctx, config, env, worktree.Path)
	}
	service.mu.Lock()
	execution := service.live[id]
	service.mu.Unlock()
	if execution != nil {
		execution.mu.Lock()
		client, session := execution.client, execution.session
		execution.mu.Unlock()
		if client != nil && session != nil {
			return listCodexComposerMCP(ctx, client, session.ThreadID())
		}
	}
	client, _, err := service.composerCodexClient(ctx, snapshot.Thread, false, true)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	return listCodexComposerMCP(ctx, client.Client, "")
}

func listCodexComposerMCP(ctx context.Context, client *codex.Client, threadID string) ([]c.ChatComposerMCPServer, error) {
	var result []c.ChatComposerMCPServer
	var next *string
	for range 20 {
		var page struct {
			Data []struct {
				Name, Status, State, Error string
				RuntimeStatus, ToolsError  string
				Connected                  *bool
			}
			NextCursor *string
		}
		input := map[string]any{"detail": "toolsAndAuthOnly"}
		if threadID != "" {
			input["threadId"] = threadID
		}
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
			// A tool catalog can be present even when a server is disconnected.
			switch {
			case status != "":
				status = composerMCPState(status)
			case row.Connected != nil && *row.Connected:
				status = "connected"
			case row.Connected != nil:
				status = "disconnected"
			case row.Error != "" || row.ToolsError != "":
				status = "error"
			default:
				status = "unknown"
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
	execution := &chatExecution{logicalTurn: uuid.NewString(), input: c.ChatSendInput{ThreadID: id}, actionQuestions: true, cancel: cancel, done: make(chan struct{}), worktreeID: thread.WorktreeID, providerInstanceID: *thread.ProviderInstanceID}
	_ = json.Unmarshal(thread.ProviderAccountID, &execution.providerAccountID)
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
		failure := service.runComposerCompaction(ctx, thread, execution)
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

func (service *ChatService) runComposerCompaction(ctx context.Context, thread c.ChatThread, execution *chatExecution) error {
	// Compaction resumes the session in a process of its own.
	service.releaseIdleProvider(thread.ID)
	if service.registry == nil || thread.ProviderInstanceID == nil {
		return errors.New("Chat provider unavailable")
	}
	cfg, err := service.registry.Config(*thread.ProviderInstanceID)
	if err != nil {
		return err
	}
	if cfg == nil || !cfg.Enabled {
		return errors.New("Chat provider unavailable")
	}
	if cfg.Kind != "codex" {
		worktree, err := service.historyWorktree(thread.WorktreeID)
		if err != nil {
			return err
		}
		session, err := service.storage.readChatNativeSession(thread.ID)
		if err != nil {
			return err
		}
		if session == nil || session.ResumeCursor == nil || session.ResumeCursor.ThreadID == "" || session.Provider != cfg.Kind || session.ResumeCursor.Provider != cfg.Kind || session.ProviderInstanceID != cfg.InstanceID || session.CWD != worktree.Path || !equalChatAccounts(session.ProviderAccountID, thread.ProviderAccountID) {
			return errors.New("Chat session changed before compaction")
		}
		owned, env, home, err := service.chatLaunchEnvironment(thread, *cfg, worktree.Path)
		if err != nil {
			return err
		}
		access := providerSessionAccess(ctx, *session, owned, env, home)
		if access == "occupied" || cfg.Kind == "pi" && access != "available" {
			return errors.New("Chat session is unavailable for compaction")
		}
		var questions *chatProviderTurn
		if owned.Kind == "pi" {
			questions = service.piActionQuestions(execution, thread, owned)
			defer questions.expirePiQuestions()
		}
		return compactProviderSession(ctx, owned, env, *session, thread, questions)
	}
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

// Wait for the Provider's completion signal; accepting the request does not settle compaction.
func compactProviderSession(ctx context.Context, cfg c.ProviderInstanceConfig, env map[string]string, session chatNativeSession, thread c.ChatThread, questions *chatProviderTurn) error {
	cursor := session.ResumeCursor.ThreadID
	if cfg.Kind == "opencode" {
		if strings.ContainsAny(cursor, "/\\?#%") || thread.ModelID == nil {
			return errors.New("Invalid OpenCode compaction context")
		}
		owner, model, ok := strings.Cut(*thread.ModelID, "/")
		if !ok {
			return errors.New("Invalid OpenCode model")
		}
		call, closeClient, err := openCodeWorktree(ctx, cfg, session.CWD, env)
		if err != nil {
			return err
		}
		defer closeClient()
		var statuses map[string]struct{ Type string }
		if _, err := call(ctx, "GET", "/session/status", nil, &statuses); err != nil {
			return err
		}
		if statuses == nil || statuses[cursor].Type != "" && statuses[cursor].Type != "idle" {
			return errors.New("OpenCode session is busy")
		}
		stream, err := call(ctx, "GET", "/event", nil, nil)
		if err != nil {
			return err
		}
		defer func() { _ = stream.Body.Close() }()
		// The shared server can outlive our request. Abort only this session on cancellation.
		aborted := make(chan struct{})
		stop := context.AfterFunc(ctx, func() {
			defer close(aborted)
			c, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			_, _ = call(c, "POST", "/session/"+cursor+"/abort", nil, nil)
		})
		defer func() {
			if !stop() {
				<-aborted
			}
		}()
		if _, err = call(ctx, "POST", "/session/"+cursor+"/summarize", map[string]string{"providerID": owner, "modelID": model}, nil); err != nil {
			return err
		}
		scanner := bufio.NewScanner(stream.Body)
		scanner.Buffer(make([]byte, 4096), 16<<20)
		for scanner.Scan() {
			data, ok := strings.CutPrefix(scanner.Text(), "data:")
			if !ok {
				continue
			}
			var event struct {
				Type       string
				Properties struct{ SessionID string }
			}
			if json.Unmarshal([]byte(data), &event) != nil || event.Properties.SessionID != cursor {
				continue
			}
			switch event.Type {
			case "session.compacted":
				return nil
			case "session.error":
				return errors.New("OpenCode compaction failed")
			}
		}
		if err := scanner.Err(); err != nil {
			return err
		}
		return errors.New("OpenCode disconnected before compaction completed")
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	args := append([]string{}, cfg.LaunchArgs...)
	switch cfg.Kind {
	case "claude":
		claudeLaunchEnvironment(env)
		args = append(args, "--resume", cursor, "--print", "--verbose", "--input-format", "stream-json", "--output-format", "stream-json", "--allowedTools", "")
	case "pi":
		args = append(args, "--mode", "rpc", "--session", cursor)
	default:
		return errors.New("Provider cannot compact this Chat")
	}
	cmd, in, out, err := startCatalogCommand(child, cfg.BinaryPath, args, providers.ProbeCommandOptions{Kind: cfg.Kind, Cwd: session.CWD, Env: probeEnvironmentEntries(env)})
	if err != nil {
		return err
	}
	defer func() { cancel(); _ = in.Close(); _ = cmd.Wait() }()
	id := uuid.NewString()
	var writeMu sync.Mutex
	send := func(value map[string]any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return json.NewEncoder(in).Encode(value)
	}
	if cfg.Kind == "claude" {
		err = send(map[string]any{"type": "user", "session_id": cursor, "parent_tool_use_id": nil, "message": map[string]any{"role": "user", "content": []map[string]string{{"type": "text", "text": "/compact"}}}})
	} else {
		err = send(map[string]any{"type": "get_state", "id": "state"})
	}
	if err != nil {
		return err
	}
	for out.Scan() {
		var event map[string]any
		if err := json.Unmarshal(out.Bytes(), &event); err != nil {
			return err
		}
		if cfg.Kind == "pi" && event["type"] == "extension_ui_request" && questions != nil {
			if err := questions.handlePiQuestion(event, send); err != nil {
				return err
			}
		}
		if cfg.Kind == "pi" && event["type"] == "response" {
			switch event["id"] {
			case "state":
				data := chatProviderObject(event, "data")
				if event["success"] != true || !sameHistoryPath(chatProviderString(data, "sessionFile"), cursor) {
					return errors.New("Pi compaction session changed")
				}
				if err := send(map[string]any{"type": "compact", "id": id}); err != nil {
					return err
				}
			case id:
				if event["success"] == true {
					return nil
				}
				return errors.New("Pi compaction failed")
			}
		}
		if cfg.Kind == "claude" && event["session_id"] == cursor {
			if event["type"] == "system" && event["subtype"] == "compact_boundary" {
				return nil
			}
			if event["type"] == "result" {
				break
			}
		}
	}
	if err := out.Err(); err != nil {
		return err
	}
	return errors.New("Provider did not confirm compaction")
}
