package runtime

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// composerCodexSession is one composer action's use of the account's shared
// app-server, which also runs the Chat's Turns. A thread it loaded stays
// loaded there for the Chat's next Turn.
type composerCodexSession struct {
	*codex.Client
	host *codexHost
	// ephemeral is a thread opened only for this action, dropped on Close.
	ephemeral string
	// chat is the Chat's own thread when the action loaded it.
	chat string
}

func (session *composerCodexSession) Close() {
	if session.ephemeral != "" {
		session.host.unload(session.ephemeral)
	}
	if session.chat != "" {
		session.host.settle(session.chat)
	}
	session.host.release()
}

// Subscribe receives the events of a thread this action works on, without those
// of its sub-agents. It fails while a Turn of the Chat owns them.
func (session *composerCodexSession) Subscribe(thread string) (*codex.Subscription, error) {
	return session.host.host.SubscribeAlone(thread)
}

// composerCodexClient acquires the Chat's account app-server for a composer
// action. With resume it loads the Chat's own thread there and returns its
// ID; with managed and no resume it opens a throwaway thread carrying the
// Chat's MCP servers, whose ID it returns.
func (service *ChatService) composerCodexClient(ctx context.Context, thread c.ChatThread, resume, managed bool) (*composerCodexSession, string, error) {
	notReady := func() (*composerCodexSession, string, error) {
		return nil, "", sshPromptError("PROVIDER_NOT_READY", "The selected Chat provider is unavailable for this action.")
	}
	target, err := service.resolveChatLaunch(thread)
	if err != nil {
		var runtimeErr *c.RuntimeError
		if errors.As(err, &runtimeErr) {
			return notReady()
		}
		return nil, "", err
	}
	if target.config.Kind != "codex" {
		return notReady()
	}
	var cursor string
	if resume {
		native := target.native
		if native == nil || native.ResumeCursor == nil || native.ResumeCursor.ThreadID == "" {
			return notReady()
		}
		cursor = native.ResumeCursor.ThreadID
	}
	launch := codexHostLaunch{config: target.config, usageConfig: target.usageConfig, usageAccount: target.usageAccount, env: target.env, home: target.home}
	host, err := service.acquireCodexHost(ctx, launch)
	if err != nil {
		return nil, "", err
	}
	session := &composerCodexSession{Client: host.host.Client(), host: host}
	if !resume && !managed {
		return session, "", nil
	}
	options := codex.ThreadOptions{CWD: target.worktree.Path, ResumeID: cursor, RuntimeMode: thread.RuntimeMode, Selection: target.selection, Ephemeral: !resume}
	opened, err := service.openCodexThread(ctx, host, launch, thread, options)
	if err != nil {
		session.Close()
		return nil, "", err
	}
	if resume {
		session.chat = opened.Thread.ID
	} else {
		session.ephemeral = opened.Thread.ID
	}
	return session, opened.Thread.ID, nil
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

func (service *ChatService) composerProviderMCPStatus(ctx context.Context, cfg c.ProviderInstanceConfig, env map[string]string, cwd string) ([]c.ChatComposerMCPServer, error) {
	type server struct{ Name, Status, Error string }
	var rows []server
	switch cfg.Kind {
	case "opencode":
		conn, closeClient, err := service.openCodeWorktree(ctx, cfg, cwd, env)
		if err != nil {
			return nil, err
		}
		defer closeClient()
		status, err := conn.mcpStatus(ctx)
		if err != nil {
			return nil, err
		}
		for name, row := range status {
			if isOpenCodeAgentEndpoint(name) {
				continue
			}
			rows = append(rows, server{name, row.Status, row.Error})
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
		if config.Kind == "opencode" && config.ServerURL == nil {
			return service.composerProviderMCPStatus(ctx, config, env, worktree.Path)
		}
		launch, err := service.mcp.prepareLaunch(ctx, config, worktree.Path, env, config.LaunchArgs)
		if err != nil {
			return nil, err
		}
		defer launch.cleanup()
		config.LaunchArgs = launch.arguments
		return service.composerProviderMCPStatus(ctx, config, env, worktree.Path)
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
	// The Chat's own thread shows its MCP servers while the app-server holds
	// it. Loading it just to look would make Hearth a writer of a thread
	// another Codex client may have open, so otherwise a throwaway thread
	// with the same MCP servers answers.
	native, err := service.storage.readChatNativeSession(id)
	if err != nil {
		return nil, err
	}
	if native != nil && native.ResumeCursor != nil && native.ResumeCursor.ThreadID != "" {
		if host := service.runningCodexHost(native.ProviderInstanceID, native.account()); host != nil {
			defer host.release()
			if host.holds(native.ResumeCursor.ThreadID) {
				return listCodexComposerMCP(ctx, host.host.Client(), native.ResumeCursor.ThreadID)
			}
		}
	}
	client, loaded, err := service.composerCodexClient(ctx, snapshot.Thread, false, true)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	return listCodexComposerMCP(ctx, client.Client, loaded)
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
	service.beginWorkLocked(id, execution)
	go func() {
		defer close(execution.done)
		defer service.releaseExecution(id, execution)
		defer cancel()
		failure := service.runComposerCompaction(ctx, thread, execution)
		execution.reportStopFailure(failure)
		activity.Status, activity.EventType = "completed", "context.compaction.completed"
		if failure != nil && execution.stopped() && execution.stopFailure() == nil {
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
		if err := service.bringMovedSession(ctx, thread.ID); err != nil {
			return err
		}
		session, err := service.storage.readChatNativeSession(thread.ID)
		if err != nil {
			return err
		}
		if session == nil || session.ResumeCursor == nil || session.ResumeCursor.ThreadID == "" || session.Provider != cfg.Kind || session.ResumeCursor.Provider != cfg.Kind || session.ProviderInstanceID != cfg.InstanceID || session.CWD != worktree.Path {
			return errors.New("Chat session changed before compaction")
		}
		owned, env, home, err := service.chatLaunchEnvironment(thread, *cfg, worktree.Path)
		if err != nil {
			return err
		}
		access := service.providerSessionAccess(ctx, *session, owned, env, home)
		if access == "occupied" || cfg.Kind == "pi" && access != "available" {
			return errors.New("Chat session is unavailable for compaction")
		}
		if err := service.storage.passClaudeRewind(ctx, session, env, home); err != nil {
			return err
		}
		var questions *chatProviderTurn
		if owned.Kind == "pi" {
			questions = service.piActionQuestions(execution, thread, owned)
			defer questions.expirePiQuestions()
		}
		return service.compactProviderSession(ctx, owned, env, *session, thread, questions)
	}
	// Compaction writes the Chat's thread, so it needs the writer access a
	// Turn needs.
	target, err := service.resolveChatLaunch(thread)
	if err != nil {
		return err
	}
	if native := target.native; native != nil {
		lease, err := acquireChatWriter(*native, target.config)
		if err != nil {
			return err
		}
		if lease != nil {
			defer func() { _ = lease.Close() }()
		}
		if service.providerSessionAccess(ctx, *native, target.config, target.env, target.home) == "occupied" {
			return sshPromptError("PROVIDER_SESSION_OCCUPIED", "The Provider session has another writer.")
		}
	}
	client, id, err := service.composerCodexClient(ctx, thread, true, true)
	if err != nil {
		return err
	}
	defer client.Close()
	events, err := client.Subscribe(id)
	if err != nil {
		return err
	}
	defer events.Close()
	return compactCodexThread(ctx, client.Client, events)
}

// compactCodexThread returns once the compaction has ended. The app-server
// outlives this action, so cancelling ends the compaction there first: the
// Chat's next Turn must not start while it still rewrites the thread.
func compactCodexThread(ctx context.Context, client *codex.Client, events *codex.Subscription) error {
	id := events.ThreadID()
	request, abandon := context.WithCancel(context.WithoutCancel(ctx))
	defer abandon()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(codexAbandonGrace, abandon) })()
	if err := client.Request(request, "thread/compact/start", map[string]string{"threadId": id}, nil); err != nil {
		return err
	}
	compacted, turn := false, ""
	cancelled := ctx.Done()
	var overdue <-chan time.Time
	interrupt := func() {
		if overdue == nil || turn == "" {
			return
		}
		// A refusal means it ended meanwhile, which its own event reports.
		if err := client.InterruptTurn(request, id, turn); err != nil {
			log.Printf("Codex compaction was not interrupted: %v", err)
		}
	}
	for {
		select {
		case <-cancelled:
			cancelled, overdue = nil, time.After(codexAbandonGrace)
			interrupt()
		case <-overdue:
			return codex.ErrTurnNotStopped
		case event, ok := <-events.Events():
			if !ok {
				return errors.New("Codex disconnected during compaction")
			}
			if len(event.ID) > 0 && event.Method != "" {
				// No one here can answer; refuse it instead of leaving it waiting.
				_ = events.Respond(request, event.ID, nil, &codex.RPCError{Code: -32000, Message: "The Chat is compacting its context"})
				continue
			}
			if event.Method != "item/completed" && event.Method != "turn/started" && event.Method != "turn/completed" {
				continue
			}
			var body struct {
				ThreadID string
				Item     struct{ Type string }
				Turn     struct{ ID, Status string }
			}
			if json.Unmarshal(event.Params, &body) != nil || body.ThreadID != id {
				continue
			}
			// Compaction runs as a turn of its own. Settle when it ends, so the
			// Chat's next Turn does not start while it still runs.
			switch {
			case event.Method == "turn/started":
				turn = body.Turn.ID
				interrupt()
			case event.Method == "item/completed" && body.Item.Type == "contextCompaction":
				compacted = true
			case event.Method == "turn/completed":
				if compacted || body.Turn.Status == "completed" {
					return nil
				}
				return cmp.Or(ctx.Err(), errors.New("Codex context compaction "+body.Turn.Status))
			}
		}
	}
}

// Wait for the Provider's completion signal; accepting the request does not settle compaction.
func (service *ChatService) compactProviderSession(ctx context.Context, cfg c.ProviderInstanceConfig, env map[string]string, session chatNativeSession, thread c.ChatThread, questions *chatProviderTurn) error {
	cursor := session.ResumeCursor.ThreadID
	if cfg.Kind == "opencode" {
		if strings.ContainsAny(cursor, "/\\?#%") || thread.ModelID == nil {
			return errors.New("Invalid OpenCode compaction context")
		}
		owner, model, ok := strings.Cut(*thread.ModelID, "/")
		if !ok {
			return errors.New("Invalid OpenCode model")
		}
		conn, closeClient, err := service.openCodeWorktree(ctx, cfg, session.CWD, env)
		if err != nil {
			return err
		}
		defer closeClient()
		statuses, err := conn.statuses(ctx)
		if err != nil {
			return err
		}
		if statuses[cursor] != "" {
			return errors.New("OpenCode session is busy")
		}
		if conn.v2 {
			return conn.compact(ctx, cursor, openCodeModelRef{ProviderID: owner, ID: model, Variant: core.GetModelVariant(session.ModelSelection)})
		}
		call := conn.request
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
			_ = conn.abort(c, cursor)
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
		args = append(args, claudeResumeArgs(nil, cursor, session.ClaudeRewind)...)
		args = append(args, "--print", "--verbose", "--input-format", "stream-json", "--output-format", "stream-json", "--allowedTools", "")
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
	compacted := false
	for out.Scan() {
		var event map[string]any
		if err := json.Unmarshal(out.Bytes(), &event); err != nil {
			return err
		}
		if cfg.Kind == "pi" && event["type"] == "extension_ui_request" && questions != nil {
			if err := questions.handlePiQuestion(ctx, event, send); err != nil {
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
				return errors.New(cmp.Or(chatProviderString(event, "error"), "Pi compaction failed"))
			}
		}
		if cfg.Kind == "claude" && event["session_id"] == cursor {
			compacted = compacted || event["type"] == "system" && event["subtype"] == "compact_boundary"
			if event["type"] == "result" {
				// Claude can still be saving the compaction to its session. It is
				// there once Claude ends by itself.
				_ = in.Close()
				time.AfterFunc(10*time.Second, cancel)
			}
		}
	}
	if err := cmp.Or(ctx.Err(), out.Err()); err != nil {
		return err
	}
	if !compacted {
		return errors.New("Provider did not confirm compaction")
	}
	if session.ClaudeRewind != "" {
		return service.storage.settleClaudeRewind(ctx, thread.ID, cursor)
	}
	return nil
}
