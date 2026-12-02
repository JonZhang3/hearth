package runtime

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/ownership"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

type openCodeRequest func(context.Context, string, string, any, any) (*http.Response, error)

func openCodeWorktree(parent context.Context, config c.ProviderInstanceConfig, worktree string, env map[string]string) (openCodeRequest, func(), error) {
	connect, closeServer, err := startOpenCodeWorktree(parent, config, worktree, maps.Clone(env), nil)
	if err != nil {
		return nil, nil, err
	}
	return connect(worktree), closeServer, nil
}

// startOpenCodeWorktree connects to the configured server or starts one.
// register, when set, observes a started server: its PID, and a channel
// closed once the server exits.
func startOpenCodeWorktree(parent context.Context, config c.ProviderInstanceConfig, worktree string, env map[string]string, register func(int, <-chan struct{}) func()) (func(string) openCodeRequest, func(), error) {
	ctx, cancel := context.WithCancel(parent)
	ready := false
	cleanupChild := func() {}
	defer func() {
		if !ready {
			cancel()
			cleanupChild()
		}
	}()
	var endpoint *url.URL
	var err error
	if config.ServerURL != nil {
		endpoint, err = url.Parse(*config.ServerURL)
	} else {
		env["OPENCODE_SERVER_PASSWORD"] = uuid.NewString()
		args := append(append([]string{}, config.LaunchArgs...), "serve", "--hostname", "127.0.0.1", "--port", "0")
		cmd, in, out, startErr := startCatalogCommand(ctx, config.BinaryPath, args, providers.ProbeCommandOptions{Cwd: worktree, Env: probeEnvironmentEntries(env), Kind: config.Kind})
		if startErr != nil {
			return nil, nil, startErr
		}
		_ = in.Close()
		drained := make(chan struct{})
		cleanupChild = func() { cancel(); <-drained; _ = cmd.Wait() }
		if register != nil {
			release := register(cmd.Process.Pid, drained)
			closeChild := cleanupChild
			cleanupChild = func() {
				defer release()
				closeChild()
			}
		}
		address := make(chan string, 1)
		go func() {
			defer close(drained)
			defer close(address)
			for out.Scan() {
				if _, tail, ok := strings.Cut(out.Text(), "opencode server listening"); ok {
					for _, field := range strings.Fields(tail) {
						if strings.HasPrefix(field, "http://") {
							select {
							case address <- field:
							default:
							}
							break
						}
					}
				}
			}
		}()
		select {
		case value := <-address:
			endpoint, err = url.Parse(value)
			if err == nil && (endpoint.Scheme != "http" || endpoint.Hostname() != "127.0.0.1") {
				return nil, nil, errors.New("OpenCode did not start on loopback")
			}
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(15 * time.Second):
			return nil, nil, errors.New("OpenCode server did not start")
		}
	}
	if err != nil || endpoint == nil || endpoint.Host == "" || endpoint.User != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return nil, nil, errors.New("Invalid OpenCode server URL")
	}
	// The request outlives this call with a kept server; hold only the credentials.
	user, password := env["OPENCODE_SERVER_USERNAME"], env["OPENCODE_SERVER_PASSWORD"]
	if user == "" {
		user = "opencode"
	}
	client := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	ready = true
	return func(directory string) openCodeRequest {
		return newOpenCodeRequest(endpoint, client, user, password, directory)
	}, func() { cancel(); cleanupChild(); client.CloseIdleConnections() }, nil
}

type openCodeHTTPError int

func (status openCodeHTTPError) Error() string {
	return fmt.Sprintf("OpenCode request returned HTTP %d", int(status))
}

// A proxy or server can report failure after accepting a prompt.
func openCodeDispatchUncertain(err error) bool {
	var transport *url.Error
	var status openCodeHTTPError
	return errors.As(err, &transport) || errors.Is(err, errOpenCodeDisconnected) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &status) && (status >= 500 || status == http.StatusRequestTimeout)
}

func newOpenCodeRequest(endpoint *url.URL, client *http.Client, user, password, worktree string) openCodeRequest {
	return func(call context.Context, method, path string, input, result any) (*http.Response, error) {
		address := *endpoint
		path, extraQuery, _ := strings.Cut(path, "?")
		address.Path = strings.TrimRight(endpoint.Path, "/") + path
		q := address.Query()
		if extraQuery != "" {
			fields, err := url.ParseQuery(extraQuery)
			if err != nil {
				return nil, err
			}
			for key, values := range fields {
				q[key] = values
			}
		}
		if !strings.HasPrefix(path, "/global/") {
			q.Set("directory", worktree)
		}
		address.RawQuery = q.Encode()
		var body io.Reader
		lastEventID, resumeStream := input.(openCodeEventCursor)
		if input != nil && !resumeStream {
			raw, err := json.Marshal(input)
			if err != nil {
				return nil, err
			}
			body = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(call, method, address.String(), body)
		if err != nil {
			return nil, err
		}
		if resumeStream {
			if path != "/event" || method != http.MethodGet {
				return nil, errors.New("Invalid OpenCode event subscription")
			}
			if lastEventID != "" {
				req.Header.Set("Last-Event-ID", string(lastEventID))
			}
		} else if input != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if password != "" {
			req.SetBasicAuth(user, password)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			_ = resp.Body.Close()
			return nil, openCodeHTTPError(resp.StatusCode)
		}
		if path != "/event" {
			defer func() { _ = resp.Body.Close() }()
			if result != nil {
				err = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(result)
			}
		}
		return resp, err
	}

}

var errOpenCodeOutcomeUnknown = errors.New("OpenCode could not confirm the outcome of this request. Check the session before retrying.")

var errOpenCodeFreeUsageLimit = errors.New("OpenCode: Free usage limit reached")

// A quota exhaustion can arrive as a retryable 429. Only classify the
// provider's explicit quota message; transient rate limits can still recover.
func openCodeFreeUsageLimit(message string) bool {
	message = strings.ToLower(strings.TrimSpace(message))
	return strings.HasPrefix(message, "free usage limit reached") || strings.HasPrefix(message, "free usage exceeded")
}

func openCodeResponseError(value any) error {
	failure, _ := value.(map[string]any)
	if openCodeFreeUsageLimit(chatProviderString(chatProviderObject(failure, "data"), "message")) {
		return errOpenCodeFreeUsageLimit
	}
	return errors.New("OpenCode could not complete the response")
}

func openCodeRetryLimit(status map[string]any) bool {
	if status["type"] != "retry" {
		return false
	}
	// OpenCode Zen rewrites its API error for subscribers to session events.
	// The action reason is stable even when the displayed message changes.
	action := chatProviderObject(status, "action")
	return action["reason"] == "free_tier_limit" || openCodeFreeUsageLimit(chatProviderString(status, "message"))
}

type openCodeEventCursor string

var errOpenCodeDisconnected = errors.New("OpenCode disconnected before the turn settled")

// Subscribe again only to the original service. A lost event stream never
// authorizes a second prompt, session creation, or provider launch.
func openCodeEvents(ctx context.Context, initial *http.Response, request openCodeRequest, onReconnect func() error) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		stream := initial
		defer func() { _ = stream.Body.Close() }()
		var cursor openCodeEventCursor
		var lastPayload [sha256.Size]byte
		attempt := 0
		for {
			scan := bufio.NewScanner(stream.Body)
			scan.Buffer(make([]byte, 4096), 16<<20)
			var data []string
			var eventID string
			first := true
			for scan.Scan() {
				line := scan.Text()
				switch {
				case strings.HasPrefix(line, "id:"):
					eventID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
				case strings.HasPrefix(line, "data:"):
					data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
				case line == "":
					if len(data) > 0 {
						payload := strings.Join(data, "\n")
						digest := sha256.Sum256([]byte(payload))
						replay := attempt > 0 && first && eventID != "" && string(cursor) == eventID && digest == lastPayload
						if !replay && !yield(payload, nil) {
							return
						}
						first = false
						lastPayload = digest
					}
					if eventID != "" {
						cursor = openCodeEventCursor(eventID)
					}
					eventID = ""
					data = data[:0]
				}
			}
			if ctx.Err() != nil {
				yield("", context.Cause(ctx))
				return
			}
			_ = stream.Body.Close()
			var next *http.Response
			var err error
			for attempt < 3 {
				select {
				case <-ctx.Done():
					yield("", context.Cause(ctx))
					return
				case <-time.After(time.Second << attempt):
				}
				attempt++
				next, err = request(ctx, http.MethodGet, "/event", cursor, nil)
				if err == nil {
					break
				}
			}
			if next == nil {
				yield("", errors.Join(errOpenCodeDisconnected, err))
				return
			}
			stream = next
			if onReconnect != nil {
				if err := onReconnect(); err != nil {
					yield("", err)
					return
				}
			}
		}
	}
}

func (p *chatProviderTurn) runOpenCode(parent context.Context) (turnErr error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var request openCodeRequest
	var err error
	var firstWriter *ownership.Lock
	defer func() {
		if firstWriter != nil {
			_ = firstWriter.Close()
		}
	}()
	var release func()
	var hostDone <-chan struct{}
	request, release, err = p.service.acquireOpenCodeWorktree(ctx, p.config, p.worktree, p.env, &hostDone)
	if err != nil {
		return err
	}
	defer release()
	call := func(method, path string, input, result any) error {
		requestCtx, stop := context.WithTimeout(ctx, 20*time.Second)
		defer stop()
		_, err := request(requestCtx, method, path, input, result)
		return err
	}
	session := p.resume
	if session == "" {
		var created struct{ ID string }
		if err = call("POST", "/session", map[string]string{}, &created); err != nil {
			return err
		}
		session = created.ID
	}
	if session == "" || strings.ContainsAny(session, "/\\?#%") {
		return errors.New("Invalid OpenCode session identity")
	}
	// Resumed sessions are already locked by runTurn. Claim a newly created
	// cursor before publishing it or sending anything to the Provider.
	if p.resume == "" {
		firstWriter, err = acquireChatCursorWriter(session, p.config)
		if err != nil {
			return err
		}
	}
	if err = p.bind(session, session); err != nil {
		return err
	}
	agent := ""
	if p.thread.InteractionMode == "plan" {
		var agents []struct{ Name string }
		if err = call("GET", "/agent", nil, &agents); err != nil {
			return err
		}
		for _, entry := range agents {
			if strings.EqualFold(entry.Name, "plan") {
				agent = entry.Name
				break
			}
		}
		if agent == "" {
			return errors.New("This OpenCode worktree does not provide a Plan agent")
		}
	}
	stream, err := request(ctx, "GET", "/event", nil, nil)
	if err != nil {
		return err
	}
	defer func() { _ = stream.Body.Close() }()
	parts := []map[string]string{}
	for _, part := range p.input {
		if part.Type == "text" {
			parts = append(parts, map[string]string{"type": "text", "text": part.Text})
		}
		if part.Type == "image" {
			mime, _, _ := strings.Cut(strings.TrimPrefix(part.URL, "data:"), ";")
			parts = append(parts, map[string]string{"type": "file", "mime": mime, "url": part.URL})
		}
	}
	owner, model, ok := strings.Cut(p.selection.Model, "/")
	if !ok {
		return errors.New("OpenCode model identity has no Provider")
	}
	// OpenCode forks compare message IDs in timestamp order. Match its 48-bit
	// millisecond/counter prefix so our messages sort alongside Provider entries.
	outboundID := fmt.Sprintf("msg_%012x%s", (time.Now().UnixMilli()<<12|1)&0xffffffffffff, strings.ReplaceAll(uuid.NewString(), "-", "")[:14])
	payload := map[string]any{"messageID": outboundID, "parts": parts, "model": map[string]string{"providerID": owner, "modelID": model}}
	readerConnected := false
	if binding := p.sharedAgent; binding != nil {
		defer func() {
			binding.revoke()
			cleanupCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
			defer stop()
			_, _ = request(cleanupCtx, "POST", "/mcp/"+binding.name+"/disconnect", nil, nil)
		}()
		var statuses map[string]struct{ Status string }
		// Dynamic MCP registration is optional on shared servers. A gateway
		// may reject it, or the handshake may time out independently of Chat.
		regErr := call("POST", "/mcp", map[string]any{"name": binding.name, "config": binding.config}, &statuses)
		readerConnected = regErr == nil && statuses[binding.name].Status == "connected" && binding.reached.Load()
		if readerConnected {
			readerConnected = call("GET", "/mcp", nil, &statuses) == nil
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if !readerConnected && statuses[binding.name].Status == "connected" {
			// A registered but unusable endpoint should not be advertised to
			// the model. The listener stays unbound even if disconnect fails.
			stopCtx, stop := context.WithTimeout(ctx, 3*time.Second)
			_, _ = request(stopCtx, "POST", "/mcp/"+binding.name+"/disconnect", nil, nil)
			stop()
		}
		if err := binding.scopeSession(ctx, request, session, readerConnected, slices.Sorted(maps.Keys(statuses))); err != nil {
			return err
		}
		if readerConnected {
			binding.bind(request, session, outboundID)
		}
	}
	if policy := p.service.browserPolicy(p.thread); policy != "" {
		if !readerConnected {
			policy = browserUnavailableInstruction
		}
		payload["system"] = policy
	}
	reference := ""
	if p.thread.IsSideChat() {
		reference = sideReadInstruction(*p.thread.ParentThreadID)
		if !readerConnected {
			reference = "The main chat reader is unavailable for this question. If the answer depends on new main-chat activity, tell the user that it cannot be checked."
		}
		reference = sideChatBoundary + "\n\n" + reference
		if p.command == "" {
			payload["parts"] = append(parts, map[string]string{"type": "text", "text": reference})
		}
	}
	if agent != "" {
		payload["agent"] = agent
	}
	if variant := core.GetModelVariant(p.selection); variant != "" {
		payload["variant"] = variant
	}
	path := "/session/" + session + "/prompt_async"
	if command := p.command; command != "" {
		var catalog []struct{ Name string }
		if err := call("GET", "/command", nil, &catalog); err != nil {
			return err
		}
		known := false
		for _, item := range catalog {
			if item.Name == command {
				known = true
				break
			}
		}
		if !known {
			return errors.New("The OpenCode command is unavailable in this Worktree")
		}
		path = "/session/" + session + "/command"
		delete(payload, "system")
		files := []map[string]string{}
		for _, part := range parts {
			if part["type"] == "file" {
				files = append(files, part)
			}
		}
		// Keep contextual text out of native command arguments. The command
		// endpoint accepts file parts alongside the unexpanded arguments.
		commandText := p.text()
		if original := p.execution.input.Content; original != "" && strings.HasPrefix(commandText, original) {
			if extra := strings.TrimSpace(strings.TrimPrefix(commandText, original)); extra != "" {
				files = append(files, openCodeTextFile("chat-context.txt", extra))
			}
			commandText = original
		}
		if reference != "" {
			files = append(files, openCodeTextFile("main-chat-reference.txt", reference))
		}
		payload["parts"] = files
		payload["command"] = command
		payload["arguments"] = strings.TrimLeft(strings.TrimPrefix(commandText, "/"+command), " \t\r\n")
		payload["model"] = p.selection.Model
	}
	started := false
	markStarted := func() error {
		if started {
			return nil
		}
		started = true
		return p.started()
	}
	// Install cancellation before dispatch: the server may accept a prompt
	// even if its HTTP response never reaches this turn.
	abortSession := func() {
		timeout, stop := context.WithTimeout(context.Background(), 4*time.Second)
		defer stop()
		_, _ = request(timeout, "POST", "/session/"+session+"/abort", nil, nil)
	}
	abortDone := make(chan struct{})
	stopAbort := context.AfterFunc(parent, func() { defer close(abortDone); abortSession() })
	defer func() {
		if !stopAbort() {
			<-abortDone
		} else if errors.Is(turnErr, errOpenCodeFreeUsageLimit) {
			abortSession()
		}
	}()
	// Generation may outlive a lost acknowledgement. Keep the writer while
	// reconciling the original session and never dispatch a second prompt.
	defer func() {
		if parent.Err() != nil || !openCodeDispatchUncertain(turnErr) {
			return
		}
		recovered := make(map[string][sha256.Size]byte)
		reconcile := func(read openCodeRequest) bool {
			check, stop := context.WithTimeout(parent, 4*time.Second)
			defer stop()
			settled, err := p.recoverOpenCodeMessages(check, read, session, outboundID, recovered, markStarted)
			if settled && (err == nil || errors.Is(err, errChatTurnComplete)) {
				turnErr = err
				return true
			}
			return false
		}
		aborted := false
		unknownProbes := 0
		for parent.Err() == nil {
			select {
			case <-hostDone:
				// Only a reaped host can no longer execute tools. Its replacement
				// can read the durable result without resubmitting the prompt.
				release()
				check, stop := context.WithTimeout(parent, 10*time.Second)
				defer stop()
				fresh, drop, err := p.service.openCodeWorktree(check, p.config, p.worktree, p.env)
				if err == nil {
					defer drop()
					reconcile(fresh)
				}
				return
			default:
			}
			if reconcile(request) {
				return
			}
			if !aborted {
				check, stop := context.WithTimeout(parent, 4*time.Second)
				_, abortErr := request(check, "POST", "/session/"+session+"/abort", nil, nil)
				aborted = abortErr == nil
				stop()
			}
			check, stop := context.WithTimeout(parent, 4*time.Second)
			state, _ := openCodeWriterAccess(check, request, session, "")
			stop()
			if state == "available" {
				if !reconcile(request) && !aborted {
					turnErr = errOpenCodeOutcomeUnknown
				}
				return
			}
			// External hosts have no process-exit signal. Bound consecutive
			// inconclusive probes, while retaining the lease for a known busy session.
			if hostDone == nil && state == "unknown" {
				unknownProbes++
				if unknownProbes >= 3 {
					turnErr = errOpenCodeOutcomeUnknown
					return
				}
			} else {
				unknownProbes = 0
			}
			select {
			case <-parent.Done():
				return
			case <-hostDone:
			case <-time.After(500 * time.Millisecond):
			}
		}
	}()
	if strings.HasSuffix(path, "/command") {
		// Commands can wait for a permission reply before returning their HTTP response.
		// Keep reading this session's event stream while the request is in flight.
		var stopRequest context.CancelCauseFunc
		ctx, stopRequest = context.WithCancelCause(ctx)
		defer stopRequest(nil)
		done := make(chan struct{})
		defer func() { stopRequest(nil); <-done }()
		go func() {
			defer close(done)
			if _, err := request(ctx, "POST", path, payload, nil); err != nil {
				stopRequest(err)
				_ = stream.Body.Close()
			}
		}()
	} else {
		if err = call("POST", path, payload, nil); err != nil {
			return err
		}
		if err = markStarted(); err != nil {
			return err
		}
	}
	contentByPart := map[string]string{}
	kindByPart := map[string]string{}
	roles := map[string]string{}
	childRoles := map[[2]string]string{}
	userMessageID := ""

	recovering := false
	recoveredParts := make(map[string][sha256.Size]byte)
	recoverTurn := func() (bool, error) {
		readCtx, stop := context.WithTimeout(ctx, 20*time.Second)
		defer stop()
		settled, err := p.recoverOpenCodeMessages(readCtx, request, session, outboundID, recoveredParts, markStarted)
		if err != nil || settled {
			return settled, err
		}
		live := map[string]bool{}
		for _, kind := range []string{"permission", "question"} {
			var pending []map[string]any
			if _, err := request(readCtx, http.MethodGet, "/"+kind, nil, &pending); err != nil {
				return false, err
			}
			for _, props := range pending {
				if props["sessionID"] == session {
					live[chatProviderString(props, "id", "requestID")] = true
					if err := p.openCodeInteraction(readCtx, request, kind+".asked", props); err != nil {
						return false, err
					}
				}
			}
		}
		p.mu.Lock()
		var expired []string
		for providerID, id := range p.requestIDs {
			if !live[providerID] && p.replies[id] != nil {
				expired = append(expired, providerID)
			}
		}
		p.mu.Unlock()
		for _, id := range expired {
			if err := p.expire(id); err != nil {
				return false, err
			}
		}
		return false, nil
	}
	resubscribe := func() error {
		recovering = true
		// The retry notification may have occurred during the disconnect.
		var statuses map[string]map[string]any
		if err := call(http.MethodGet, "/session/status", nil, &statuses); err == nil && openCodeRetryLimit(statuses[session]) {
			return errOpenCodeFreeUsageLimit
		}
		settled, err := recoverTurn()
		if err != nil {
			return err
		}
		if settled {
			return errChatTurnComplete
		}
		return nil
	}
	for raw, readErr := range openCodeEvents(ctx, stream, request, resubscribe) {
		if readErr != nil {
			return readErr
		}
		var event map[string]any
		err = json.Unmarshal([]byte(raw), &event)
		if err != nil {
			return err
		}
		props := chatProviderObject(event, "properties")
		part := chatProviderObject(props, "part")
		message := chatProviderObject(props, "info")
		eventSession := chatProviderString(props, "sessionID")
		if eventSession == "" {
			eventSession = chatProviderString(part, "sessionID")
		}
		if eventSession == "" {
			eventSession = chatProviderString(message, "sessionID")
		}
		if err = p.openCodeAgent(session, eventSession, chatProviderString(event, "type"), props, message, part, childRoles); err != nil {
			return err
		}
		kind := chatProviderString(event, "type")
		idle := eventSession == session && (kind == "session.idle" || kind == "session.status" && chatProviderString(chatProviderObject(props, "status"), "type") == "idle")
		if idle || recovering && kind == "server.heartbeat" {
			// Idle belongs to the session; only the response to this outbound message can finish the turn.
			settled, err := recoverTurn()
			if err != nil || settled {
				return err
			}
			continue
		}
		if eventSession != session {
			continue
		}
		switch kind {
		case "session.status":
			if openCodeRetryLimit(chatProviderObject(props, "status")) {
				return errOpenCodeFreeUsageLimit
			}
		case "message.updated":
			id, role := chatProviderString(message, "id"), chatProviderString(message, "role")
			if role == "assistant" && message["parentID"] != outboundID {
				continue
			}
			if role == "user" && id != outboundID {
				continue
			}
			if err = markStarted(); err != nil {
				return err
			}
			roles[id] = role
			if role == "assistant" {
				tokens := chatProviderObject(message, "tokens")
				cache := chatProviderObject(tokens, "cache")
				used := contextTokenCount(tokens["input"], tokens["output"], tokens["reasoning"], cache["read"], cache["write"])
				if used < 0 {
					used = contextTokenCount(tokens["total"])
				}
				if err = p.reportUsage(used, nil); err != nil {
					return err
				}
			}
			// After a reconnect we rebuild parts from history. On an uninterrupted
			// stream all preceding parts have already been applied.
			if !recovering && role == "assistant" && id != "" && message["sessionID"] == session {
				if message["error"] != nil {
					return openCodeResponseError(message["error"])
				}
				if openCodeAssistantFinished(message) {
					return p.complete("completed")
				}
			}
			if role == "user" && id == outboundID {
				if err = p.recordEditBoundary(session, "before-message", id); err != nil {
					return err
				}
				userMessageID = id
			}
		case "session.error":
			return openCodeResponseError(props["error"])
		case "message.part.updated":
			if recovering {
				continue
			}
			id, kind := chatProviderString(part, "id"), chatProviderString(part, "type")
			messageID := chatProviderString(part, "messageID")
			if roles[messageID] != "assistant" || (userMessageID != "" && messageID == userMessageID) || id == "" {
				continue
			}
			if kind == "tool" {
				err = p.emitOpenCodeTool(id, part)
				break
			}
			if kind != "text" && kind != "reasoning" {
				continue
			}
			kindByPart[id] = kind
			text := chatProviderString(part, "text")
			if text == "" || contentByPart[id] == text {
				continue
			}
			contentByPart[id] = text
			name := "agentMessage"
			if kind == "reasoning" {
				name = "reasoning"
			}
			err = p.emit("provider.content.snapshot", map[string]any{"item": map[string]string{"id": id, "type": name, "text": text}}, "")
		case "message.part.delta":
			// In recovery, absolute snapshots supersede queued pre-snapshot deltas.
			if recovering {
				continue
			}
			id, delta := chatProviderString(props, "partID"), chatProviderString(props, "delta")
			kind := kindByPart[id]
			if id == "" || delta == "" || kind == "" || chatProviderString(props, "field") != "text" {
				continue
			}
			contentByPart[id] += delta
			method := "item/agentMessage/delta"
			if kind == "reasoning" {
				method = "item/reasoning/textDelta"
			}
			err = p.emit(method, map[string]any{"itemId": id, "delta": delta}, "")
		case "todo.updated":
			err = p.emit("opencode.todo.updated", map[string]any{"plan": props["todos"]}, "")
		case "question.asked", "permission.asked":
			err = p.openCodeInteraction(ctx, request, kind, props)
		case "question.replied":
			err = p.resolveRequest(chatProviderString(props, "requestID"), props["answers"])
		case "question.rejected", "permission.replied":
			err = p.expire(chatProviderString(props, "requestID"))

		}
		if err != nil {
			return err
		}
	}
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return errOpenCodeDisconnected
}

func (p *chatProviderTurn) openCodeInteraction(ctx context.Context, request openCodeRequest, kind string, props map[string]any) error {
	switch kind {
	case "question.asked":
		id := chatProviderString(props, "id", "requestID")
		rows, _ := props["questions"].([]any)
		if id == "" || strings.ContainsAny(id, "/\\?#%") || len(rows) == 0 {
			return nil
		}
		return p.request("provider.question", id, props, func(call context.Context, _ string, answers map[string][]string) error {
			results := make([][]string, 0, len(rows))
			for i, row := range rows {
				item, _ := row.(map[string]any)
				key := chatProviderString(item, "id", "questionId")
				if key == "" {
					key = fmt.Sprintf("question-%d", i+1)
				}
				results = append(results, append([]string{}, answers[key]...))
			}
			_, err := request(call, "POST", "/question/"+id+"/reply", map[string]any{"answers": results}, nil)
			return err
		})
	case "permission.asked":
		id := chatProviderString(props, "id")
		if id == "" || strings.ContainsAny(id, "/\\?#%") {
			return nil
		}
		if p.thread.AutoAcceptPermissions {
			// Match the per-turn preference without granting future requests.
			if _, err := request(ctx, "POST", "/permission/"+id+"/reply", map[string]string{"reply": "once"}, nil); err == nil {
				return nil
			}
		}
		return p.request("provider.approval", id, openCodeApprovalPayload(props), func(call context.Context, decision string, _ map[string][]string) error {
			var reply string
			switch decision {
			case "accept":
				reply = "once"
			case "acceptAlways":
				reply = "always"
			case "decline":
				reply = "reject"
			default:
				return errors.New("unsupported OpenCode approval decision")
			}
			_, err := request(call, "POST", "/permission/"+id+"/reply", map[string]any{"reply": reply}, nil)
			return err
		})
	}
	return nil
}

// Recover only responses to our outbound message. A shared service can finish
// other turns while disconnected, and tool-call steps are not terminal replies.
func (p *chatProviderTurn) recoverOpenCodeMessages(ctx context.Context, request openCodeRequest, session, outbound string, recovered map[string][sha256.Size]byte, markStarted func() error) (bool, error) {
	type message struct {
		Info  map[string]any
		Parts []map[string]any
	}
	var pages [][]message
	seen := map[string]bool{}
	cursor := ""
	for {
		query := url.Values{"limit": {"64"}}
		if cursor != "" {
			query.Set("before", cursor)
		}
		var page []message
		resp, err := request(ctx, http.MethodGet, "/session/"+session+"/message?"+query.Encode(), nil, &page)
		if err != nil {
			return false, err
		}
		found := slices.ContainsFunc(page, func(row message) bool { return row.Info["sessionID"] == session && row.Info["id"] == outbound })
		owned := slices.DeleteFunc(page, func(row message) bool {
			return row.Info["sessionID"] != session || (row.Info["id"] != outbound && row.Info["parentID"] != outbound)
		})
		pages = append(pages, owned)
		cursor = resp.Header.Get("X-Next-Cursor")
		if found || cursor == "" {
			break
		}
		if seen[cursor] || len(pages)*64 >= maxHistoryItems {
			return false, errors.New("OpenCode turn history exceeds the recovery limit")
		}
		seen[cursor] = true
	}
	slices.Reverse(pages)
	rows := slices.Concat(pages...)
	// The stream can disconnect before delivering its first dispatch event.
	// A persisted outbound message or its assistant reply confirms acceptance.
	if slices.ContainsFunc(rows, func(row message) bool {
		return row.Info["role"] == "user" && row.Info["id"] == outbound ||
			row.Info["role"] == "assistant" && row.Info["parentID"] == outbound
	}) {
		if err := markStarted(); err != nil {
			return false, err
		}
	}
	settled := false
	for _, row := range rows {
		info := row.Info
		if info["sessionID"] == session && info["role"] == "user" && info["id"] == outbound {
			if err := p.recordEditBoundary(session, "before-message", outbound); err != nil {
				return false, err
			}
		}
		messageID := chatProviderString(info, "id")
		if messageID == "" || info["sessionID"] != session || info["role"] != "assistant" || info["parentID"] != outbound {
			continue
		}
		if info["error"] != nil {
			return false, openCodeResponseError(info["error"])
		}
		for _, part := range row.Parts {
			id := chatProviderString(part, "id")
			if id == "" || part["sessionID"] != session || part["messageID"] != messageID {
				continue
			}
			raw, err := json.Marshal(part)
			if err != nil {
				return false, err
			}
			fingerprint := sha256.Sum256(raw)
			if recovered[id] == fingerprint {
				continue
			}
			recovered[id] = fingerprint
			name := "agentMessage"
			switch part["type"] {
			case "reasoning":
				name = "reasoning"
			case "text":
			case "tool":
				if err := p.emitOpenCodeTool(id, part); err != nil {
					return false, err
				}
				continue
			default:
				continue
			}
			if err := p.emit("provider.content.snapshot", map[string]any{"item": map[string]string{"id": id, "type": name, "text": chatProviderString(part, "text")}}, ""); err != nil {
				return false, err
			}
		}
		settled = openCodeAssistantFinished(info)
	}
	if settled {
		return true, p.complete("completed")
	}
	return false, nil
}

func openCodeTextFile(name, text string) map[string]string {
	return map[string]string{"type": "file", "mime": "text/plain", "filename": name, "url": "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte(text))}
}

func openCodeAssistantFinished(info map[string]any) bool {
	finish := chatProviderString(info, "finish")
	return chatProviderObject(info, "time")["completed"] != nil && (finish == "stop" || finish == "length" || finish == "content-filter" || finish == "other")
}

func (p *chatProviderTurn) emitOpenCodeTool(id string, part map[string]any) error {
	state := chatProviderObject(part, "state")
	status := chatProviderString(state, "status")
	method := "item/started"
	if status == "completed" || status == "error" {
		method = "item/completed"
	}
	if status == "error" {
		status = "failed"
	}
	return p.emit(method, map[string]any{"item": map[string]any{"id": id, "type": "tool", "command": part["tool"], "status": status, "input": state["input"], "aggregatedOutput": state["output"], "error": state["error"]}}, "")
}

func openCodeApprovalPayload(props map[string]any) map[string]any {
	// The current request and the rule proposed for future requests can differ.
	lines := func(key string) string {
		values, _ := props[key].([]any)
		var lines []string
		for _, value := range values {
			if text, ok := value.(string); ok && text != "" {
				lines = append(lines, text)
			}
		}
		return strings.Join(lines, "\n")
	}
	payload := map[string]any{
		"command":            chatProviderString(props, "permission"),
		"path":               lines("patterns"),
		"alwaysPatterns":     lines("always"),
		"availableDecisions": []string{"accept", "acceptAlways", "decline"},
	}
	if command := chatProviderString(chatProviderObject(props, "metadata"), "command"); command != "" && command != payload["path"] {
		payload["message"] = command
	}
	return payload
}
