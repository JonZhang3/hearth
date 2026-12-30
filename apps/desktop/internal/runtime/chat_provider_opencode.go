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
	"log"
	"maps"
	"net/http"
	"net/url"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/ownership"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

type openCodeRequest func(context.Context, string, string, any, any) (*http.Response, error)

func openCodeWorktree(parent context.Context, config c.ProviderInstanceConfig, worktree string, env map[string]string) (openCodeConnection, func(), error) {
	connect, closeServer, err := startOpenCodeWorktree(parent, config, worktree, maps.Clone(env), nil, func(stage string) { reportChatTurnStage(parent, stage) })
	if err != nil {
		return openCodeConnection{}, nil, err
	}
	conn := connect(worktree)
	conn.waitLoaded(parent)
	return conn, closeServer, nil
}

// startOpenCodeWorktree connects to the configured server or starts one.
// register, when set, observes a started server: its PID, and a channel
// closed once the server exits. report tells the ChatTurnStage* step of a
// server that has yet to convert its history. Without it the call does not wait
// for that.
func startOpenCodeWorktree(parent context.Context, config c.ProviderInstanceConfig, worktree string, env map[string]string, register func(int, <-chan struct{}) func(), report func(string)) (func(string) openCodeConnection, func(), error) {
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
	v2 := false
	if config.ServerURL != nil {
		endpoint, err = url.Parse(*config.ServerURL)
	} else {
		env["OPENCODE_SERVER_PASSWORD"] = uuid.NewString()
		env["OPENCODE_PASSWORD"] = env["OPENCODE_SERVER_PASSWORD"]
		args := append(append([]string{}, config.LaunchArgs...), "serve", "--hostname", "127.0.0.1", "--port", "0")
		diagnostics := &providers.OutputTail{}
		cmd, in, output, startErr := startProviderCommand(ctx, config.BinaryPath, args, providers.ProbeCommandOptions{Cwd: worktree, Env: probeEnvironmentEntries(env), Kind: config.Kind}, func(cmd *exec.Cmd) (io.ReadCloser, error) {
			cmd.Stderr = diagnostics
			return cmd.StdoutPipe()
		})
		if startErr != nil {
			return nil, nil, startErr
		}
		out := providerLines(output)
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
		// Only 1.x names itself in the line that tells the address.
		type listening struct {
			address string
			v2      bool
		}
		address := make(chan listening, 1)
		go func() {
			defer close(drained)
			defer close(address)
			for out.Scan() {
				if head, tail, ok := strings.Cut(out.Text(), "server listening"); ok {
					for _, field := range strings.Fields(tail) {
						if strings.HasPrefix(field, "http://") {
							select {
							case address <- listening{field, !strings.HasSuffix(head, "opencode ")}:
							default:
							}
							break
						}
					}
				}
			}
		}()
		select {
		case value, ok := <-address:
			if !ok {
				// The rest of what it wrote is read once it has exited.
				cleanupChild()
				cleanupChild = func() {}
				return nil, nil, providerStartFailure(errors.New("OpenCode server did not start"), diagnostics)
			}
			v2 = value.v2
			endpoint, err = url.Parse(value.address)
			if err == nil && (endpoint.Scheme != "http" || endpoint.Hostname() != "127.0.0.1") {
				return nil, nil, errors.New("OpenCode did not start on loopback")
			}
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(15 * time.Second):
			return nil, nil, providerStartFailure(errors.New("OpenCode server did not start in time"), diagnostics)
		}
	}
	if err != nil || endpoint == nil || endpoint.Host == "" || endpoint.User != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return nil, nil, errors.New("Invalid OpenCode server URL")
	}
	// The request outlives this call with a kept server; hold only the credentials.
	client := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	version := ""
	if config.ServerURL != nil || v2 {
		version, v2 = openCodeServerVersion(ctx, endpoint, client, env, v2)
	}
	user, password := openCodeCredentials(env, v2)
	connect := func(directory string) openCodeConnection {
		return openCodeConnection{request: newOpenCodeRequest(endpoint, client, user, password, directory, v2), v2: v2, version: version}
	}
	if v2 {
		if err := openCodeUnsupportedVersion(version); err != nil {
			return nil, nil, err
		}
		if report != nil {
			if err := waitOpenCodeMigration(ctx, connect(worktree).request, report); err != nil {
				return nil, nil, err
			}
		}
	}
	ready = true
	return connect, func() { cancel(); cleanupChild(); client.CloseIdleConnections() }, nil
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

func newOpenCodeRequest(endpoint *url.URL, client *http.Client, user, password, worktree string, v2 bool) openCodeRequest {
	events := "/event"
	if v2 {
		events = "/api/event"
	}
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
		if v2 {
			q.Set("location[directory]", worktree)
		} else if !strings.HasPrefix(path, "/global/") {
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
			if path != events || method != http.MethodGet {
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
			defer func() { _ = resp.Body.Close() }()
			if v2 {
				return nil, readOpenCodeAPIError(resp.StatusCode, resp.Body)
			}
			return nil, openCodeHTTPError(resp.StatusCode)
		}
		if path != events {
			defer func() { _ = resp.Body.Close() }()
			if result != nil {
				err = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(result)
			}
		}
		return resp, err
	}

}

var errOpenCodeOutcomeUnknown = errors.New("OpenCode could not confirm the outcome of this request. Check the session before retrying.")

var errOpenCodeAborted = errors.New("OpenCode: response interrupted")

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
	name := chatProviderString(failure, "name")
	if name == "MessageAbortedError" {
		return errOpenCodeAborted
	}
	detail := chatProviderString(chatProviderObject(failure, "data"), "message")
	err := errors.New("OpenCode could not complete the response")
	if detail != "" && name == "" {
		err = fmt.Errorf("OpenCode: %s", detail)
	} else if detail != "" {
		err = fmt.Errorf("OpenCode %s: %s", name, detail)
	} else if name != "" {
		err = fmt.Errorf("OpenCode: %s", name)
	}
	if name == "ProviderAuthError" {
		return chatFailure{error: err, reason: c.ChatFailureSignIn}
	}
	if status, ok := chatProviderObject(failure, "data")["statusCode"].(float64); ok {
		detail = fmt.Sprintf("%d %s", int(status), detail)
	}
	return readChatFailure(err, detail, time.Now())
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
func openCodeEvents(ctx context.Context, initial *http.Response, request openCodeRequest, path string, onReconnect func() error) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		stream := initial
		defer func() { _ = stream.Body.Close() }()
		var cursor openCodeEventCursor
		var lastPayload [sha256.Size]byte
		attempt, reconnected := 0, false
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
						replay := reconnected && first && eventID != "" && string(cursor) == eventID && digest == lastPayload
						if !replay && !yield(payload, nil) {
							return
						}
						// Every stream opens with a greeting. Anything more
						// shows that the service has recovered.
						if !first {
							attempt = 0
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
				next, err = request(ctx, http.MethodGet, path, cursor, nil)
				if err == nil {
					break
				}
			}
			if next == nil {
				yield("", errors.Join(errOpenCodeDisconnected, err))
				return
			}
			stream, reconnected = next, true
			if onReconnect != nil {
				if err := onReconnect(); err != nil {
					yield("", err)
					return
				}
			}
		}
	}
}

const sideReaderUnavailable = "The main chat reader is unavailable for this question. If the answer depends on new main-chat activity, tell the user that it cannot be checked."

func (p *chatProviderTurn) runOpenCode(parent context.Context) (turnErr error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var firstWriter *ownership.Lock
	defer func() {
		if firstWriter != nil {
			_ = firstWriter.Close()
		}
	}()
	var hostDone <-chan struct{}
	conn, release, err := p.service.acquireOpenCodeWorktree(ctx, p.config, p.worktree, p.env, &hostDone)
	if err != nil {
		return err
	}
	defer release()
	if conn.withoutPlugins {
		notice := map[string]string{"kind": "warning", "status": "done", "reason": c.ChatWarningPluginsMissing}
		if err := p.emit("provider.notice", map[string]any{"itemId": "opencode:plugins", "item": notice}, ""); err != nil {
			return err
		}
	}
	if conn.v2 {
		return p.runOpenCode2(parent, conn, release, hostDone)
	}
	request := conn.request
	call := func(method, path string, input, result any) error {
		requestCtx, stop := context.WithTimeout(ctx, 20*time.Second)
		defer stop()
		_, err := request(requestCtx, method, path, input, result)
		return err
	}
	session := p.resume
	if session == "" {
		reportChatTurnStage(ctx, c.ChatTurnStageOpening)
		var created struct{ ID string }
		if err = call("POST", "/session", map[string]string{}, &created); err != nil {
			return err
		}
		reportChatTurnStage(ctx, "")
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
	parts := openCodeChatParts(p.input)
	owner, model, ok := strings.Cut(p.selection.Model, "/")
	if !ok {
		return errors.New("OpenCode model identity has no Provider")
	}
	// OpenCode forks compare message IDs in timestamp order. Match its 48-bit
	// millisecond/counter prefix so our messages sort alongside Provider entries.
	outboundID := openCodeChatMessageID()
	payload := map[string]any{"messageID": outboundID, "parts": parts, "model": map[string]string{"providerID": owner, "modelID": model}}
	type mcpStatus struct{ Status string }
	var statuses map[string]mcpStatus
	disconnect := func(binding *openCodeAgentBinding) error {
		binding.revoke()
		cleanupCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		_, err := request(cleanupCtx, http.MethodPost, "/mcp/"+binding.name+"/disconnect", nil, nil)
		return err
	}
	connect := func(binding *openCodeAgentBinding) bool {
		if binding == nil {
			return false
		}
		var registered map[string]mcpStatus
		err := call(http.MethodPost, "/mcp", map[string]any{"name": binding.name, "config": binding.config}, &registered)
		if err == nil && registered[binding.name].Status == "connected" && binding.reached.Load() {
			return true
		}
		if registered[binding.name].Status == "connected" {
			_ = disconnect(binding)
		}
		return false
	}
	// A shared worktree can have two endpoints for this Chat, each with its
	// own tool names and invocation ownership checks.
	// OpenCode may register an endpoint even when its response is lost.
	if p.sharedAgent != nil {
		defer func() { _ = disconnect(p.sharedAgent) }()
	}
	if p.sharedBrowser != nil {
		defer func() { _ = disconnect(p.sharedBrowser) }()
	}
	readerConnected := connect(p.sharedAgent)
	browserConnected := connect(p.sharedBrowser)
	if readerConnected || browserConnected {
		statusErr := call(http.MethodGet, "/mcp", nil, &statuses)
		var disconnectErr error
		if readerConnected && (statusErr != nil || statuses[p.sharedAgent.name].Status != "connected") {
			disconnectErr = disconnect(p.sharedAgent)
			readerConnected = false
		}
		if browserConnected && (statusErr != nil || statuses[p.sharedBrowser.name].Status != "connected") {
			disconnectErr = errors.Join(disconnectErr, disconnect(p.sharedBrowser))
			browserConnected = false
		}
		if disconnectErr != nil {
			return fmt.Errorf("disconnect unverified OpenCode MCP: %w", disconnectErr)
		}
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err := p.askOutside(ctx, request, session); err != nil {
		return err
	}
	if readerConnected || browserConnected {
		var otherOwned []string
		if p.sharedBrowser != nil {
			otherOwned = []string{p.sharedBrowser.name}
		}
		if err := p.sharedAgent.scopeSession(ctx, request, session, true, slices.Sorted(maps.Keys(statuses)), otherOwned...); err != nil {
			return err
		}
	}
	if readerConnected {
		p.sharedAgent.bind(request, session, outboundID)
	}
	if browserConnected {
		p.sharedBrowser.bind(request, session, outboundID)
		p.execution.browserSource = browserToolSource{server: p.sharedBrowser.name, tools: p.sharedBrowser.browserTools}
	}
	policy := p.service.browserPolicy(p.thread)
	if policy != "" && !browserConnected {
		policy = browserUnavailableInstruction
	}
	if system := chatInstructions(roleInstructions(p.thread), p.context, policy); system != "" {
		payload["system"] = system
	}
	reference := ""
	if p.thread.IsSideChat() {
		reference = sideReadInstruction(*p.thread.ParentThreadID)
		if !readerConnected {
			reference = sideReaderUnavailable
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
		} else if parent.Err() != nil || errors.Is(turnErr, errOpenCodeFreeUsageLimit) {
			// The turn can end by the stop before the call above has begun.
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
					reconcile(fresh.request)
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
			state, _ := conn.writerAccess(check, session, "")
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
	if err := p.service.commitChatDispatch(p.execution); err != nil {
		return err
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
				if props["sessionID"] == session || p.execution.providerAgents[chatProviderString(props, "sessionID")] {
					live[chatProviderString(props, "id", "requestID")] = true
					if err := p.openCodeInteraction(readCtx, request, kind+".asked", props); err != nil {
						return false, err
					}
				}
			}
		}
		return false, p.expireUnlisted(live)
	}
	sessionIdle := func() bool {
		var statuses map[string]map[string]any
		return call(http.MethodGet, "/session/status", nil, &statuses) == nil && (statuses[session] == nil || statuses[session]["type"] == "idle")
	}
	// Declining a request ends OpenCode's run on the step that asked, without a
	// closing reply. A session at rest after such a step has ended the turn. The
	// second read covers a reply that arrived before the session came to rest.
	settleStopped := func() (bool, error) {
		if !p.openCodeStepEnded || p.openCodePending != "" || !sessionIdle() {
			return false, nil
		}
		if settled, err := recoverTurn(); err != nil || settled || !p.openCodeStepEnded {
			return settled, err
		}
		return true, p.complete("completed")
	}
	// A prompt that exceeds the context reports an error and then compacts.
	// The error stands only if the session goes idle without a new compaction.
	var overflow error
	overflowCompaction := ""
	retrying := false
	updateRetry := func(status map[string]any) error {
		waiting := status["type"] == "retry"
		if !retrying && !waiting {
			return nil
		}
		retrying = waiting
		return p.emit("provider.retry", map[string]any{"itemId": "opencode:retry", "item": status}, "")
	}
	resubscribe := func() error {
		recovering = true
		// The retry notification may have occurred during the disconnect.
		var statuses map[string]map[string]any
		if err := call(http.MethodGet, "/session/status", nil, &statuses); err == nil {
			if openCodeRetryLimit(statuses[session]) {
				return errOpenCodeFreeUsageLimit
			}
			if err := updateRetry(statuses[session]); err != nil {
				return err
			}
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
	streamCtx, stopStream := context.WithCancel(ctx)
	in, streamDone := readOpenCodeEvents(streamCtx, stream, request, "/event")
	defer func() {
		stopStream()
		_ = stream.Body.Close()
		<-streamDone
	}()
	wake := p.service.directSignal(p.execution)
	assistantObserved := false
	var receiptTimeout <-chan time.Time
	var receiptTimer *time.Timer
	defer func() {
		if receiptTimer != nil {
			receiptTimer.Stop()
		}
		if p.openCodePending == "" {
			return
		}
		if !p.execution.stopped() && ctx.Err() == nil {
			_, _ = recoverTurn()
		}
		if item, ok := p.openCodeDirect[p.openCodePending]; ok {
			_ = p.service.settleDirect(item, p.execution.logicalTurn, errChatDirectUnconfirmed, true)
			p.openCodePending = ""
		}
	}()
	for {
		var raw string
		select {
		case frame, ok := <-in:
			if !ok {
				if cause := context.Cause(ctx); cause != nil {
					return cause
				}
				return errOpenCodeDisconnected
			}
			if frame.reconnect != nil {
				frame.reconnect <- resubscribe()
				continue
			}
			if frame.err != nil {
				return frame.err
			}
			raw = frame.raw
		case <-wake:
			if !started || p.openCodePending != "" || p.command != "" || p.thread.IsSideChat() {
				continue
			}
			send, ok := p.service.nextDirect(p.execution)
			if !ok {
				continue
			}
			parts, err := p.directMedia(ctx, send)
			if errors.Is(err, errChatDirectIndependent) {
				wake = nil
				continue
			}
			if err != nil {
				_ = p.service.settleDirect(send, p.execution.logicalTurn, err, false)
				continue
			}
			if p.execution.stopped() {
				continue
			}
			if assistantObserved && sessionIdle() {
				// A session prompt would start a new OpenCode run. Let the
				// prior result settle before dispatching this message.
				wake = nil
				continue
			}
			if err := p.service.markDirectSent(send, false); err != nil {
				return err
			}
			body := maps.Clone(payload)
			id := openCodeChatMessageID()
			if p.openCodeDirect == nil {
				p.openCodeDirect = make(map[string]chatDirectInput)
			}
			p.openCodeDirect[id], p.openCodePending = send, id
			body["messageID"], body["parts"] = id, openCodeChatParts(parts)
			if readerConnected {
				p.sharedAgent.bindAdditionalPrompt(id)
			}
			if browserConnected {
				p.sharedBrowser.bindAdditionalPrompt(id)
			}
			if err := call(http.MethodPost, path, body, nil); err != nil && !openCodeDispatchUncertain(err) {
				delete(p.openCodeDirect, id)
				p.openCodePending = ""
				if err := p.service.settleDirect(send, p.execution.logicalTurn, err, false); err != nil {
					return err
				}
				continue
			}
			if receiptTimer != nil {
				receiptTimer.Stop()
			}
			receiptTimer = time.NewTimer(20 * time.Second)
			receiptTimeout = receiptTimer.C
			continue
		case <-receiptTimeout:
			receiptTimeout = nil
			id := p.openCodePending
			if id == "" {
				continue
			}
			if !sessionIdle() {
				receiptTimer.Reset(20 * time.Second)
				receiptTimeout = receiptTimer.C
				continue
			}
			if settled, err := recoverTurn(); err != nil || settled {
				return err
			}
			if p.openCodePending == id {
				if err := p.service.settleDirect(p.openCodeDirect[id], p.execution.logicalTurn, errChatDirectUnconfirmed, true); err != nil {
					return err
				}
				delete(p.openCodeDirect, id)
				p.openCodePending = ""
				if settled, err := recoverTurn(); err != nil || settled {
					return err
				}
				if settled, err := settleStopped(); err != nil || settled {
					return err
				}
			}
			continue
		case <-ctx.Done():
			return context.Cause(ctx)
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
			// The idle event may have been lost with the previous connection.
			if overflow != nil && p.autoCompactID == overflowCompaction && (idle || sessionIdle()) {
				return overflow
			}
			// A plugin can disable automatic continuation. In that case the
			// summary is the last message and idle confirms the turn is over.
			if idle && p.openCodePending == "" && p.autoCompactStatus == "completed" && p.openCodeContinuation == "" && !p.openCodeOverflow {
				return p.complete("completed")
			}
			if settled, err := settleStopped(); err != nil || settled {
				return err
			}
			continue
		}
		if eventSession != session {
			if p.execution.providerAgents[eventSession] {
				switch kind {
				case "question.asked", "permission.asked", "question.replied", "permission.replied", "question.rejected":
					if err := p.openCodeRequestEvent(ctx, request, kind, props); err != nil {
						return err
					}
				}
			}
			continue
		}
		switch kind {
		case "session.status":
			if openCodeRetryLimit(chatProviderObject(props, "status")) {
				return errOpenCodeFreeUsageLimit
			}
			err = updateRetry(chatProviderObject(props, "status"))
		case "message.updated":
			id, role := chatProviderString(message, "id"), chatProviderString(message, "role")
			if message["summary"] == true {
				if message["parentID"] == p.autoCompactID && message["error"] != nil {
					failure := openCodeResponseError(message["error"])
					if err := p.autoCompact("", "failed", failure.Error()); err != nil {
						return err
					}
					return failure
				}
				continue
			}
			parentID := chatProviderString(message, "parentID")
			_, directParent := p.openCodeDirect[parentID]
			if role == "assistant" && parentID != outboundID && !directParent && (p.openCodeContinuation == "" || parentID != p.openCodeContinuation) {
				continue
			}
			if role == "assistant" && directParent {
				if err := p.pickupOpenCodeDirect(parentID); err != nil {
					return err
				}
			}
			if role == "user" && id != outboundID {
				if _, owned := p.openCodeDirect[id]; owned {
					roles[id] = role
					continue
				}
				if p.autoCompactStatus == "running" {
					roles[id] = role
				}
				continue
			}
			if err = markStarted(); err != nil {
				return err
			}
			roles[id] = role
			if role == "user" && id == outboundID {
				if err = p.openCodeTurnDiff(message); err != nil {
					return err
				}
			}
			if role == "assistant" {
				assistantObserved = true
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
				if failure := openCodeFinishError(message); failure != nil {
					if errors.Is(failure, errOpenCodeAborted) {
						return p.complete("interrupted")
					}
					return failure
				}
				if len(p.openCodeDirect) == 0 && openCodeAssistantFinished(message) {
					// The user message owns the net diff; its update can race the
					// final assistant event. Never load the session-wide diff.
					probe, stop := context.WithTimeout(ctx, 2*time.Second)
					var row struct{ Info map[string]any }
					_, readErr := request(probe, http.MethodGet, "/session/"+session+"/message/"+outboundID, nil, &row)
					stop()
					if readErr == nil && row.Info["sessionID"] == session && row.Info["id"] == outboundID && row.Info["role"] == "user" {
						if err := p.openCodeTurnDiff(row.Info); err != nil {
							return err
						}
					}
					return p.complete("completed")
				}
			}
			if role == "user" && id == outboundID {
				if err = p.recordEditBoundary(session, "before-message", id); err != nil {
					return err
				}
				userMessageID = id
			}
		case "session.compacted":
			if p.autoCompactStatus == "running" {
				err = p.autoCompact("", "completed", "")
			}
		case "session.error":
			failure := openCodeResponseError(props["error"])
			if errors.Is(failure, errOpenCodeAborted) {
				return p.complete("interrupted")
			}
			if chatProviderString(chatProviderObject(props, "error"), "name") == "ContextOverflowError" {
				overflow, overflowCompaction = failure, p.autoCompactID
				continue
			}
			return failure
		case "message.part.updated":
			if started && part["type"] == "compaction" && part["auto"] == true {
				if owner := chatProviderString(part, "messageID"); owner != "" {
					if owner != p.autoCompactID {
						p.openCodeContinuation = ""
					}
					p.openCodeOverflow = part["overflow"] == true
					err = p.autoCompact(owner, "running", "")
				}
				break
			}
			if (part["synthetic"] == true || roles[chatProviderString(part, "messageID")] == "user") && p.openCodeCompactionContinuation(part) {
				p.openCodeContinuation = chatProviderString(part, "messageID")
				continue
			}
			if recovering {
				continue
			}
			id, kind := chatProviderString(part, "id"), chatProviderString(part, "type")
			messageID := chatProviderString(part, "messageID")
			if roles[messageID] != "assistant" || (userMessageID != "" && messageID == userMessageID) || id == "" {
				continue
			}
			if retrying {
				if err := updateRetry(nil); err != nil {
					return err
				}
			}
			if part["ignored"] == true || part["synthetic"] == true {
				continue
			}
			if kind == "text" || kind == "reasoning" {
				kindByPart[id] = kind
				text := chatProviderString(part, "text")
				if contentByPart[id] == text {
					continue
				}
				contentByPart[id] = text
			}
			err = p.emitOpenCodePart(id, part)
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
			if retrying {
				if err := updateRetry(nil); err != nil {
					return err
				}
			}
			contentByPart[id] += delta
			method := "item/agentMessage/delta"
			if kind == "reasoning" {
				method = "item/reasoning/textDelta"
			}
			err = p.emit(method, map[string]any{"itemId": id, "delta": delta}, "")
		case "todo.updated":
			err = p.emit("opencode.todo.updated", map[string]any{"plan": props["todos"]}, "")
		case "question.asked", "permission.asked", "question.replied", "permission.replied", "question.rejected":
			err = p.openCodeRequestEvent(ctx, request, kind, props)

		}
		if err != nil {
			return err
		}
	}
}

func (p *chatProviderTurn) openCodeRequestEvent(ctx context.Context, request openCodeRequest, kind string, props map[string]any) error {
	id := chatProviderString(props, "requestID")
	switch kind {
	case "question.replied":
		return p.closeRequest(id, props["answers"])
	case "question.rejected":
		return p.closeRequest(id, "decline")
	case "permission.replied":
		decision := map[string]string{"once": "accept", "always": "acceptAlways", "reject": "decline"}[chatProviderString(props, "reply")]
		if decision == "" {
			return p.withdrawRequest(id)
		}
		return p.closeRequest(id, decision)
	default:
		return p.openCodeInteraction(ctx, request, kind, props)
	}
}

// retryable keeps a request open when its answer did not get through, as the
// server still waits. An answer whose response was lost may have arrived: then
// the server tells that it is settled, or no longer lists or knows the request.
func (p *chatProviderTurn) retryable(id string, send chatProviderReply) chatProviderReply {
	var reply chatProviderReply
	reply = func(call context.Context, decision string, answers map[string][]string) error {
		err := send(call, decision, answers)
		if err == nil {
			return nil
		}
		p.mu.Lock()
		outcome, ended := p.outcomes[id]
		p.replies[p.requestIDs[id]] = reply
		p.mu.Unlock()
		if outcome != nil {
			return errors.Join(err, p.resolveRequest(id, outcome))
		}
		// 2.x refuses a second answer to a form as a conflict.
		var status openCodeHTTPError
		if ended || openCodeNotFound(err) || errors.As(err, &status) && status == http.StatusConflict {
			return errors.Join(err, p.expire(id))
		}
		return err
	}
	return reply
}

// endRequest records how the server ended a request, for a reply still under
// way. An outcome already known stays.
func (p *chatProviderTurn) endRequest(id string, outcome any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.outcomes[id] != nil {
		return
	}
	if p.outcomes == nil {
		p.outcomes = map[string]any{}
	}
	p.outcomes[id] = outcome
}

// closeRequest ends a request the server has an outcome for.
func (p *chatProviderTurn) closeRequest(id string, outcome any) error {
	p.endRequest(id, outcome)
	return p.resolveRequest(id, outcome)
}

// withdrawRequest ends a request the server no longer waits on.
func (p *chatProviderTurn) withdrawRequest(id string) error {
	p.endRequest(id, nil)
	return p.expire(id)
}

// expireUnlisted withdraws the requests missing from what the server lists.
func (p *chatProviderTurn) expireUnlisted(live map[string]bool) error {
	p.mu.Lock()
	var gone []string
	for id := range p.requestIDs {
		if !live[id] {
			gone = append(gone, id)
		}
	}
	p.mu.Unlock()
	for _, id := range gone {
		if err := p.withdrawRequest(id); err != nil {
			return err
		}
	}
	return nil
}

func (p *chatProviderTurn) openCodeInteraction(ctx context.Context, request openCodeRequest, kind string, props map[string]any) error {
	switch kind {
	case "question.asked":
		id := chatProviderString(props, "id", "requestID")
		rows, _ := props["questions"].([]any)
		if id == "" || strings.ContainsAny(id, "/\\?#%") || len(rows) == 0 {
			return nil
		}
		props["itemId"] = chatProviderString(chatProviderObject(props, "tool"), "callID")
		props["canDecline"] = true
		return p.request("provider.question", id, props, p.retryable(id, func(call context.Context, decision string, answers map[string][]string) error {
			if decision == "decline" {
				_, err := request(call, "POST", "/question/"+id+"/reject", nil, nil)
				return err
			}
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
		}))
	case "permission.asked":
		id := chatProviderString(props, "id")
		if id == "" || strings.ContainsAny(id, "/\\?#%") {
			return nil
		}
		enter, err := p.mayEnter(ctx, chatProviderString(props, "permission"), props["patterns"], chatProviderString(chatProviderObject(props, "tool"), "callID"))
		if err != nil {
			log.Printf("Folders for OpenCode in Chat %s: %v", p.thread.ID, err)
		} else if enter || p.thread.AutoAcceptPermissions || p.service.mcp.unprompted(chatProviderString(props, "permission"), openCodeToolName) {
			// Match the per-turn preference without granting future requests.
			if _, err := request(ctx, "POST", "/permission/"+id+"/reply", map[string]string{"reply": "once"}, nil); err == nil {
				return nil
			}
		}
		return p.request("provider.approval", id, openCodeApprovalPayload(props), p.retryable(id, func(call context.Context, decision string, _ map[string][]string) error {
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
		}))
	}
	return nil
}

// Recover only responses to our outbound message. A shared service can finish
// other turns while disconnected, and tool-call steps are not terminal replies.
func (p *chatProviderTurn) recoverOpenCodeMessages(ctx context.Context, request openCodeRequest, session, outbound string, recovered map[string][sha256.Size]byte, markStarted func() error) (bool, error) {
	var pages [][]openCodeMessage
	seen := map[string]bool{}
	cursor := ""
	for {
		query := url.Values{"limit": {"64"}}
		if cursor != "" {
			query.Set("before", cursor)
		}
		var page []openCodeMessage
		resp, err := request(ctx, http.MethodGet, "/session/"+session+"/message?"+query.Encode(), nil, &page)
		if err != nil {
			return false, err
		}
		page = slices.DeleteFunc(page, func(row openCodeMessage) bool { return row.Info["sessionID"] != session })
		start := slices.IndexFunc(page, func(row openCodeMessage) bool { return row.Info["id"] == outbound })
		found := start >= 0
		if found {
			page = page[start:]
		}
		// Auto-compaction creates its own user message and may then generate
		// a continuation parent. Resolve those links in chronological order.
		pages = append(pages, page)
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
	if slices.ContainsFunc(rows, func(row openCodeMessage) bool {
		return row.Info["role"] == "user" && row.Info["id"] == outbound ||
			row.Info["role"] == "assistant" && row.Info["parentID"] == outbound
	}) {
		if err := markStarted(); err != nil {
			return false, err
		}
	}
	settled := false
	p.openCodeStepEnded = false
	inTurn := false
	var lastPrompt openCodeMessage
	var compactionID, continuationID string
	var overflow, summaryFinished bool
	for _, row := range rows {
		info := row.Info
		if info["sessionID"] != session {
			continue
		}
		messageID := chatProviderString(info, "id")
		if messageID == "" {
			continue
		}
		if info["role"] == "user" {
			_, direct := p.openCodeDirect[messageID]
			if messageID == outbound || direct {
				inTurn = true
				lastPrompt = row
				if err := p.openCodeTurnDiff(info); err != nil {
					return false, err
				}
				if messageID == outbound {
					if err := p.recordEditBoundary(session, "before-message", outbound); err != nil {
						return false, err
					}
				}
				settled, p.openCodeStepEnded = false, false
				continue
			}
			if !inTurn {
				continue
			}
			linked := false
			for _, part := range row.Parts {
				if part["messageID"] != messageID || part["sessionID"] != session {
					continue
				}
				if part["type"] == "compaction" && part["auto"] == true {
					if p.autoCompactID != messageID {
						p.openCodeContinuation = ""
					}
					compactionID, continuationID, summaryFinished = messageID, "", false
					overflow = part["overflow"] == true
					p.openCodeOverflow = overflow
					if err := p.autoCompact(messageID, "running", ""); err != nil {
						return false, err
					}
					linked = true
					break
				}
			}
			// The original stream can identify the replay before the reconnect. With
			// no observed ID, claim at most one continuation after this summary.
			if !linked && compactionID != "" && continuationID == "" {
				marker := slices.ContainsFunc(row.Parts, func(part map[string]any) bool {
					return part["messageID"] == messageID && part["sessionID"] == session && openCodeContinuationMarker(part)
				})
				if messageID == p.openCodeContinuation || marker || (overflow && summaryFinished && openCodeMatchesReplay(lastPrompt, row)) {
					continuationID, p.openCodeContinuation = messageID, messageID
					lastPrompt = row
					linked = true
				}
			}
			if !linked {
				break
			}
			settled, p.openCodeStepEnded = false, false
			continue
		}
		if info["role"] != "assistant" {
			continue
		}
		if info["summary"] == true {
			if inTurn && info["parentID"] == compactionID && compactionID != "" {
				if info["error"] != nil {
					return false, openCodeResponseError(info["error"])
				}
				if openCodeAssistantFinished(info) {
					summaryFinished = true
					if err := p.autoCompact(compactionID, "completed", ""); err != nil {
						return false, err
					}
				}
			}
			continue
		}
		parentID := chatProviderString(info, "parentID")
		_, directParent := p.openCodeDirect[parentID]
		if parentID != outbound && !directParent && (continuationID == "" || parentID != continuationID) {
			continue
		}
		if directParent {
			if err := p.pickupOpenCodeDirect(parentID); err != nil {
				return false, err
			}
		}
		failure := openCodeFinishError(info)
		for _, part := range row.Parts {
			id := chatProviderString(part, "id")
			if id == "" || part["ignored"] == true || part["synthetic"] == true || part["sessionID"] != session || part["messageID"] != messageID {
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
			if err := p.emitOpenCodePart(id, part); err != nil {
				return false, err
			}
		}
		if failure != nil {
			if errors.Is(failure, errOpenCodeAborted) {
				return true, p.complete("interrupted")
			}
			return false, failure
		}
		settled = openCodeAssistantFinished(info)
		p.openCodeStepEnded = !settled && chatProviderObject(info, "time")["completed"] != nil
	}
	if settled && p.openCodePending == "" {
		return true, p.complete("completed")
	}
	return false, nil
}

func (p *chatProviderTurn) pickupOpenCodeDirect(id string) error {
	if id == "" || id != p.openCodePending {
		return nil
	}
	if err := p.service.settleDirect(p.openCodeDirect[id], p.execution.logicalTurn, nil, false); err != nil {
		return err
	}
	p.openCodePending = ""
	return nil
}

func openCodeChatMessageID() string {
	return fmt.Sprintf("msg_%012x%s", (time.Now().UnixMilli()<<12|1)&0xffffffffffff, strings.ReplaceAll(uuid.NewString(), "-", "")[:14])
}

func openCodeChatParts(input []codex.TurnInput) []map[string]string {
	parts := []map[string]string{}
	for _, part := range input {
		switch part.Type {
		case "text":
			parts = append(parts, map[string]string{"type": "text", "text": part.Text})
		case "image":
			mime, _, _ := strings.Cut(strings.TrimPrefix(part.URL, "data:"), ";")
			parts = append(parts, map[string]string{"type": "file", "mime": mime, "url": part.URL})
		}
	}
	return parts
}

type openCodeChatFrame struct {
	raw       string
	err       error
	reconnect chan error
}

// Keep SSE reads interruptible by direct sends while the turn goroutine alone
// projects events and rebuilds state after reconnect.
func readOpenCodeEvents(ctx context.Context, stream *http.Response, request openCodeRequest, path string) (<-chan openCodeChatFrame, <-chan struct{}) {
	in := make(chan openCodeChatFrame)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(in)
		notify := func(frame openCodeChatFrame) bool {
			select {
			case in <- frame:
				return true
			case <-ctx.Done():
				return false
			}
		}
		reconnect := func() error {
			reply := make(chan error, 1)
			if notify(openCodeChatFrame{reconnect: reply}) {
				select {
				case err := <-reply:
					return err
				case <-ctx.Done():
				}
			}
			return ctx.Err()
		}
		for raw, err := range openCodeEvents(ctx, stream, request, path, reconnect) {
			if !notify(openCodeChatFrame{raw: raw, err: err}) {
				return
			}
		}
	}()
	return in, done
}

func openCodeTextFile(name, text string) map[string]string {
	return map[string]string{"type": "file", "mime": "text/plain", "filename": name, "url": "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte(text))}
}

// The native compactor marks its generated continuation prompt. In overflow
// recovery it can instead replay the submitted text before session.compacted.
func (p *chatProviderTurn) openCodeCompactionContinuation(part map[string]any) bool {
	if p.autoCompactID == "" || part["type"] != "text" {
		return false
	}
	if p.openCodeContinuation != "" {
		return part["messageID"] == p.openCodeContinuation
	}
	if openCodeContinuationMarker(part) {
		return true
	}
	return p.openCodeOverflow && p.autoCompactStatus == "running" && chatProviderString(part, "text") != "" && chatProviderString(part, "text") == p.text()
}

func openCodeContinuationMarker(part map[string]any) bool {
	return part["type"] == "text" && part["synthetic"] == true && chatProviderObject(part, "metadata")["compaction_continue"] == true
}

// Overflow replays copy the previous user envelope and parts, replacing media
// with labels and assigning new IDs. Compare the durable prompt, including
// side Chat context and attachments that were added to the original request.
func openCodeMatchesReplay(prompt, replay openCodeMessage) bool {
	if len(prompt.Parts) == 0 || len(prompt.Parts) != len(replay.Parts) {
		return false
	}
	for _, key := range []string{"agent", "model", "format", "tools", "system"} {
		if !reflect.DeepEqual(prompt.Info[key], replay.Info[key]) {
			return false
		}
	}
	for i, original := range prompt.Parts {
		candidate := replay.Parts[i]
		if candidate["sessionID"] != replay.Info["sessionID"] || candidate["messageID"] != replay.Info["id"] {
			return false
		}
		expected := maps.Clone(original)
		if mime := chatProviderString(expected, "mime"); expected["type"] == "file" && (strings.HasPrefix(mime, "image/") || mime == "application/pdf") {
			name, _ := expected["filename"].(string)
			if expected["filename"] == nil {
				name = "file"
			}
			expected = map[string]any{"type": "text", "text": "[Attached " + mime + ": " + name + "]"}
		}
		actual := maps.Clone(candidate)
		for _, key := range []string{"id", "sessionID", "messageID"} {
			delete(expected, key)
			delete(actual, key)
		}
		if !reflect.DeepEqual(expected, actual) {
			return false
		}
	}
	return true
}

func openCodeFinishError(info map[string]any) error {
	if info["error"] != nil {
		return openCodeResponseError(info["error"])
	}
	if chatProviderObject(info, "time")["completed"] != nil {
		switch info["finish"] {
		case "length":
			return errors.New("OpenCode: response reached the output length limit")
		case "content-filter":
			return errors.New("OpenCode: response stopped by the content filter")
		}
	}
	return nil
}
func openCodeAssistantFinished(info map[string]any) bool {
	finish := chatProviderString(info, "finish")
	return chatProviderObject(info, "time")["completed"] != nil && (finish == "stop" || finish == "length" || finish == "content-filter" || finish == "other")
}

// Both stream updates and replayed snapshots carry absolute parts.
func (p *chatProviderTurn) emitOpenCodePart(id string, part map[string]any) error {
	switch part["type"] {
	case "patch":
		return p.edited(openCodeEditedParts(part)...)
	case "tool":
		return p.emitOpenCodeTool(id, part)
	case "text", "reasoning":
		kind := "agentMessage"
		if part["type"] == "reasoning" {
			kind = "reasoning"
		}
		return p.emit("provider.content.snapshot", map[string]any{"item": map[string]string{"id": id, "type": kind, "text": chatProviderString(part, "text")}}, "")
	default:
		return nil
	}
}

func (p *chatProviderTurn) emitOpenCodeTool(id string, part map[string]any) error {
	state := chatProviderObject(part, "state")
	status := chatProviderString(state, "status")
	if call := chatProviderString(part, "callID"); call != "" {
		id = call
	}
	if part["tool"] == "todowrite" && status != "error" {
		if status == "completed" {
			if todos := openCodeTodos(state); todos != nil {
				return p.emit("opencode.todo.updated", map[string]any{"plan": todos}, "")
			}
		}
		if status == "running" || status == "pending" {
			return nil
		}
	}
	if part["tool"] == "question" && len(historyRows(chatProviderObject(state, "input")["questions"])) > 0 {
		if status == "completed" || status == "error" {
			return p.emit("opencode.questionResult", map[string]any{"itemId": id, "item": state}, "")
		}
		return nil
	}
	method := "item/started"
	switch status {
	case "completed", "error", "failed", "declined", "timedOut", "interrupted":
		method = "item/completed"
	}
	if status == "error" {
		status = "failed"
	}
	if err := p.edited(openCodeEditedParts(part)...); err != nil {
		return err
	}
	return p.emit(method, map[string]any{"item": map[string]any{"id": id, "activityPhase": part["activityPhase"], "type": "tool", "command": part["tool"], "status": status, "input": state["input"], "nativePart": part}}, "")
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
		"itemId":             chatProviderString(chatProviderObject(props, "tool"), "callID"),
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

func (p *chatProviderTurn) openCodeTurnDiff(message map[string]any) error {
	files, ok := openCodeNetFiles(message)
	if !ok {
		return nil
	}
	if p.openCodePromptDiffs == nil {
		p.openCodePromptDiffs = make(map[string][]c.SourceControlDiff)
	}
	p.openCodePromptDiffs[chatProviderString(message, "id")] = files
	if len(p.openCodePromptDiffs) > 1 {
		byPath := make(map[string]c.SourceControlDiff)
		for _, changes := range p.openCodePromptDiffs {
			for _, file := range changes {
				if prior, seen := byPath[file.Path]; seen && !reflect.DeepEqual(prior, file) {
					// Independently based patches cannot establish the net
					// patch for a file changed under multiple native prompts.
					file = c.SourceControlDiff{Path: file.Path, State: "missing"}
				}
				byPath[file.Path] = file
			}
		}
		files = make([]c.SourceControlDiff, 0, len(byPath))
		for _, file := range byPath {
			files = append(files, file)
		}
		slices.SortFunc(files, func(a, b c.SourceControlDiff) int { return strings.Compare(a.Path, b.Path) })
	}
	return p.emit("provider.turnDiff", map[string]any{"files": files}, "")
}

func openCodeNetFiles(message map[string]any) ([]c.SourceControlDiff, bool) {
	rows, ok := chatProviderObject(message, "summary")["diffs"].([]any)
	if !ok {
		return nil, false
	}
	files := make([]c.SourceControlDiff, 0, len(rows))
	for _, raw := range rows {
		row := accountObject(raw)
		file := c.SourceControlDiff{State: "missing", Path: turnPatchPath(chatProviderString(row, "file", "path"), ""), Patch: chatProviderString(row, "patch")}
		if file.Patch != "" {
			file.State = "patch"
		}
		if n, ok := row["additions"].(float64); ok {
			file.Additions = new(int(n))
		}
		if n, ok := row["deletions"].(float64); ok {
			file.Deletions = new(int(n))
		}
		files = append(files, file)
	}
	return files, true
}
