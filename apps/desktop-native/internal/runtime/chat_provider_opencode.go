package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/ownership"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

type openCodeRequest func(context.Context, string, string, any, any) (*http.Response, error)

func openCodeWorkspace(parent context.Context, config c.ProviderInstanceConfig, workspace string, env map[string]string) (openCodeRequest, func(), error) {
	return startOpenCodeWorkspace(parent, config, workspace, env, nil)
}

func startOpenCodeWorkspace(parent context.Context, config c.ProviderInstanceConfig, workspace string, env map[string]string, register func(int) func()) (openCodeRequest, func(), error) {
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
		cmd, in, out, startErr := startCatalogCommand(ctx, config.BinaryPath, args, providers.ProbeCommandOptions{Cwd: workspace, Env: probeEnvironmentEntries(env), Kind: config.Kind})
		if startErr != nil {
			return nil, nil, startErr
		}
		_ = in.Close()
		drained := make(chan struct{})
		cleanupChild = func() { cancel(); <-drained; _ = cmd.Wait() }
		if register != nil {
			release := register(cmd.Process.Pid)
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
			q.Set("directory", workspace)
		}
		address.RawQuery = q.Encode()
		var body io.Reader
		if input != nil {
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
		if input != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if password := env["OPENCODE_SERVER_PASSWORD"]; password != "" {
			user := env["OPENCODE_SERVER_USERNAME"]
			if user == "" {
				user = "opencode"
			}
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

func (p *chatProviderTurn) runOpenCode(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	request, closeWorkspace, err := startOpenCodeWorkspace(ctx, p.config, p.workspace, p.env, func(pid int) func() {
		return p.service.resources.observeProcess(p.thread.WorkspaceID, "chat", p.thread.Title, func() int { return pid })
	})
	if err != nil {
		return err
	}
	var firstWriter *ownership.Lock
	defer func() {
		closeWorkspace()
		if firstWriter != nil {
			_ = firstWriter.Close()
		}
	}()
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
			return errors.New("This OpenCode workspace does not provide a Plan agent")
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
			return errors.New("The OpenCode command is unavailable in this Workspace")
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
	out := bufio.NewScanner(stream.Body)
	out.Buffer(make([]byte, 4096), 16<<20)
	contentByPart := map[string]string{}
	kindByPart := map[string]string{}
	roles := map[string]string{}
	childRoles := map[[2]string]string{}
	userMessageID := ""
	active := false
	var data []string
	for out.Scan() {
		line := out.Text()
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			continue
		}
		if line != "" || len(data) == 0 {
			continue
		}
		var event map[string]any
		err = json.Unmarshal([]byte(strings.Join(data, "\n")), &event)
		data = data[:0]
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
		case "question.asked":
			id := chatProviderString(props, "id", "requestID")
			rows, _ := props["questions"].([]any)
			if id == "" || strings.ContainsAny(id, "/\\?#%") || len(rows) == 0 {
				continue
			}
			err = p.request("provider.question", id, props, func(call context.Context, _ string, answers map[string][]string) error {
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
		case "question.replied":
			err = p.resolveRequest(chatProviderString(props, "requestID"), props["answers"])
		case "question.rejected", "permission.replied":
			err = p.expire(chatProviderString(props, "requestID"))
		case "permission.asked":
			id := chatProviderString(props, "id")
			if id == "" || strings.ContainsAny(id, "/\\?#%") {
				continue
			}
			if p.thread.AutoAcceptPermissions {
				// Match the per-turn preference without granting future requests.
				if err := call("POST", "/permission/"+id+"/reply", map[string]string{"reply": "once"}, nil); err == nil {
					continue
				}
			}
			err = p.request("provider.approval", id, openCodeApprovalPayload(props), func(call context.Context, decision string, _ map[string][]string) error {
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
		if err != nil {
			return err
		}
	}
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	if err = out.Err(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return errors.New("OpenCode disconnected before the turn settled")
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
