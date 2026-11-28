package runtime

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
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

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/ownership"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

type openCodeRequest func(context.Context, string, string, any, any) (*http.Response, error)

func openCodeWorktree(parent context.Context, config c.ProviderInstanceConfig, worktree string, env map[string]string) (openCodeRequest, func(), error) {
	return startOpenCodeWorktree(parent, config, worktree, env, nil)
}

// startOpenCodeWorktree connects to the configured server or starts one.
// register, when set, observes a started server: its PID, and a channel
// closed once the server exits.
func startOpenCodeWorktree(parent context.Context, config c.ProviderInstanceConfig, worktree string, env map[string]string, register func(int, <-chan struct{}) func()) (openCodeRequest, func(), error) {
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
	request := func(call context.Context, method, path string, input, result any) (*http.Response, error) {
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
			return nil, fmt.Errorf("OpenCode request returned HTTP %d", resp.StatusCode)
		}
		if path != "/event" {
			defer func() { _ = resp.Body.Close() }()
			if result != nil {
				err = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(result)
			}
		}
		return resp, err
	}
	ready = true
	return request, func() { cancel(); cleanupChild(); client.CloseIdleConnections() }, nil
}

type openCodeEventCursor string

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
				if err == nil {
					err = errors.New("OpenCode disconnected before the turn settled")
				}
				yield("", err)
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

func (p *chatProviderTurn) runOpenCode(parent context.Context) error {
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
	if p.config.ServerURL != nil {
		var closeWorktree func()
		if request, closeWorktree, err = openCodeWorktree(ctx, p.config, p.worktree, p.env); err != nil {
			return err
		}
		defer closeWorktree()
	} else {
		// The Chat's own server can outlive the turn and serve the next one.
		fingerprint := p.service.openCodeLaunchFingerprint(p.config, p.worktree, p.env, p.home)
		process, _ := p.service.providerProcesses.checkout(ctx, p.thread.ID, fingerprint).(*openCodeProcess)
		if process != nil {
			p.execution.timing.mark("reuse")
		} else {
			if process, err = p.service.startOpenCodeProcess(ctx, p.thread, p.config, p.worktree, p.env); err != nil {
				return err
			}
			p.execution.timing.mark("launch")
		}
		request = process.request
		defer func() {
			if p.settled && ctx.Err() == nil {
				p.keep(process, fingerprint, "")
			} else {
				go process.close()
			}
		}()
	}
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
	if p.thread.IsSideChat() {
		payload["system"] = sideChatPolicy
	}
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
		connected := regErr == nil && statuses[binding.name].Status == "connected" && binding.reached.Load()
		if connected {
			connected = call("GET", "/mcp", nil, &statuses) == nil
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if !connected && statuses[binding.name].Status == "connected" {
			// A registered but unusable endpoint should not be advertised to
			// the model. The listener stays unbound even if disconnect fails.
			stopCtx, stop := context.WithTimeout(ctx, 3*time.Second)
			_, _ = request(stopCtx, "POST", "/mcp/"+binding.name+"/disconnect", nil, nil)
			stop()
		}
		if err := binding.scopeSession(ctx, request, session, connected, slices.Sorted(maps.Keys(statuses))); err != nil {
			return err
		}
		if connected {
			binding.bind(request, session, outboundID)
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
		var images []map[string]string
		for _, part := range parts {
			if part["type"] == "file" {
				images = append(images, part)
			}
		}
		payload["parts"] = images
		payload["command"] = command
		payload["arguments"] = strings.TrimSpace(strings.TrimPrefix(p.text(), "/"+command))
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
	// Stop the exact remote session even when this local SSE reader is canceled.
	abortDone := make(chan struct{})
	stopAbort := context.AfterFunc(parent, func() {
		defer close(abortDone)
		timeout, stop := context.WithTimeout(context.Background(), 4*time.Second)
		defer stop()
		_, _ = request(timeout, "POST", "/session/"+session+"/abort", nil, nil)
	})
	defer func() {
		if !stopAbort() {
			<-abortDone
		}
	}()
	contentByPart := map[string]string{}
	kindByPart := map[string]string{}
	roles := map[string]string{}
	childRoles := map[[2]string]string{}
	userMessageID := ""
	active := false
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
		if recovering && (event["type"] == "server.heartbeat" || eventSession == session && (event["type"] == "session.idle" || event["type"] == "session.status" && chatProviderString(chatProviderObject(props, "status"), "type") == "idle")) {
			settled, recoverErr := recoverTurn()
			if recoverErr != nil || settled {
				return recoverErr
			}
			continue
		}
		if eventSession != session {
			continue
		}
		kind := chatProviderString(event, "type")
		if kind == "message.updated" || kind == "permission.asked" || kind == "question.asked" || kind == "session.status" && chatProviderString(chatProviderObject(props, "status"), "type") == "busy" {
			if err = markStarted(); err != nil {
				return err
			}
		}
		switch kind {
		case "session.idle":
			if active {
				return p.complete("completed")
			}
		case "session.status":
			status := chatProviderString(chatProviderObject(props, "status"), "type")
			if status == "busy" {
				active = true
			} else if status == "idle" && active {
				return p.complete("completed")
			}
		case "message.updated":
			id, role := chatProviderString(message, "id"), chatProviderString(message, "role")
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
			if role == "user" && id == outboundID {
				if err = p.recordEditBoundary(session, "before-message", id); err != nil {
					return err
				}
				userMessageID = id
				active = true
			}
		case "session.error":
			return errors.New("OpenCode could not complete the response")
		case "message.part.updated":
			if recovering {
				continue
			}
			id, kind := chatProviderString(part, "id"), chatProviderString(part, "type")
			messageID := chatProviderString(part, "messageID")
			if roles[messageID] != "assistant" || (userMessageID != "" && messageID == userMessageID) || id == "" || kind != "text" && kind != "reasoning" {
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
	return errors.New("OpenCode disconnected before the turn settled")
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
			return false, errors.New("OpenCode could not complete the response")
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
				state := chatProviderObject(part, "state")
				status := chatProviderString(state, "status")
				method := "item/started"
				if status == "completed" || status == "error" {
					method = "item/completed"
				}
				if status == "error" {
					status = "failed"
				}
				if err := p.emit(method, map[string]any{"item": map[string]any{"id": id, "type": "tool", "command": part["tool"], "status": status, "input": state["input"], "aggregatedOutput": state["output"], "error": state["error"]}}, ""); err != nil {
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
		finish := chatProviderString(info, "finish")
		settled = chatProviderObject(info, "time")["completed"] != nil && (finish == "stop" || finish == "length" || finish == "content-filter" || finish == "other")
	}
	if settled {
		return true, p.complete("completed")
	}
	return false, nil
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
