package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"io"
	"log"
	"strings"
	"sync"
)

// RemoteRelayServer owns admitted RPCs independently of attached SSH channels.
// Disconnecting a channel does not cancel host mutations or their durable receipts.
type RemoteRelayServer struct {
	mu           sync.Mutex
	hello        c.RemoteRelayHello
	receipts     *RemoteOperationStore
	log          relayEventLog
	handle       func(context.Context, c.Request) (any, error)
	active       int
	waiting      int             // The active requests that only wait, which a stop gives up.
	waits        context.Context // Ends when the service stops.
	stopWaits    context.CancelFunc
	requests     sync.WaitGroup
	draining     bool
	blockers     func() ([]string, error)
	stopped      chan struct{}
	Events       *RuntimeEventBus
	pumps        map[*int]func()
	chatSnapshot func(string) (c.RuntimeEvent, error)
}

// EnableChatDeltas sets the snapshot fallback before the first attachment.
// The Relay only sends patches on channels that opt in during replay setup.
func (s *RemoteRelayServer) EnableChatDeltas(snapshot func(string) (c.RuntimeEvent, error)) {
	s.chatSnapshot = snapshot
	s.hello.Capabilities = append(s.hello.Capabilities, c.RemoteChatDeltaCapability)
}

func NewRemoteRelayServer(hello c.RemoteRelayHello, receipts *RemoteOperationStore, handle func(context.Context, c.Request) (any, error)) (*RemoteRelayServer, error) {
	raw, err := json.Marshal(hello)
	if err != nil {
		return nil, err
	}
	parsed, err := c.ParseRemoteRelayHello(raw)
	if err != nil {
		return nil, err
	}
	if receipts == nil || handle == nil {
		return nil, errors.New("relay requires durable operation receipts and a host")
	}
	events, err := NewRuntimeEventBus(parsed.Incarnation)
	if err != nil {
		return nil, err
	}
	server := &RemoteRelayServer{hello: *parsed, receipts: receipts, log: relayEventLog{limit: maxRelayLogBytes}, handle: handle, stopped: make(chan struct{}), Events: events, pumps: map[*int]func(){}}
	server.hello.DataVersion = sqliteCurrentVersion()
	server.waits, server.stopWaits = context.WithCancel(context.Background())
	events.On(func(event c.RuntimeEventEnvelope) {
		if err := server.log.append(event); err != nil {
			log.Printf("Relay event %d was not kept: %v", event.Sequence, err) // Desktops see a gap.
			return
		}
		server.mu.Lock()
		pumps := []func(){}
		for _, pump := range server.pumps {
			pumps = append(pumps, pump)
		}
		server.mu.Unlock()
		for _, pump := range pumps {
			pump()
		}
	})
	return server, nil
}

// EnableLifecycle installs host-owned blocker inspection before the first attachment.
func (s *RemoteRelayServer) EnableLifecycle(blockers func() ([]string, error)) <-chan struct{} {
	s.blockers = blockers
	s.hello.Capabilities = append(s.hello.Capabilities, "relay-lifecycle")
	return s.stopped
}

// Reserve admission before inspecting host state so a mutation cannot slip
// between the final blocker check and retirement. Call host owners unlocked.
func (s *RemoteRelayServer) lifecycle(method string) (result any, retire bool, err error) {
	s.mu.Lock()
	active := s.active - s.waiting - 1
	reserved := method != "sshRelay.status" && !s.draining && active == 0
	if reserved {
		s.draining = true
	}
	s.mu.Unlock()
	if reserved {
		defer func() {
			if !retire {
				s.mu.Lock()
				s.draining = false
				s.mu.Unlock()
			}
		}()
	}
	blockers, err := s.blockers()
	if err != nil {
		return nil, false, err
	}
	status := c.RemoteRelayStatus{BuildID: s.hello.BuildID, Incarnation: s.hello.Incarnation, Blockers: blockers, ActiveRequests: float64(active)}
	if method == "sshRelay.status" {
		return status, false, nil
	}
	stopped := reserved && len(blockers) == 0
	if method == "sshRelay.stop" {
		if !stopped {
			return nil, false, sshPromptError("REMOTE_BUSY", "Remote work must finish before the service can stop.")
		}
		return nil, true, nil
	}
	return c.RemoteRelayStopResult{RemoteRelayStatus: status, Stopped: stopped}, stopped, nil
}
func relayEphemeral(method string) bool {
	if c.IsRemoteTerminalMethod(method) {
		return true
	}
	for _, suffix := range []string{".list", ".get", ".read", ".getSnapshot", ".createOptions", ".search", ".inspect", ".inspectClose", ".status", ".resolveReference", ".resolveReferences"} {
		if strings.HasSuffix(method, suffix) {
			return true
		}
	}
	switch method {
	case "chat.attachments.readImageChunk", c.ChatSuggestionCancelMethod:
		return true
	case "git.diff", "git.exportPatch", "git.history", "git.historyContext", "git.turnChanges", "git.commitFiles", "git.branches", "git.compare", "git.remotes", "git.turnDiffFiles",
		"provider.accounts.loginProgress", "provider.accounts.loginInput", "terminal.ackData", "terminal.ready", "project.directory.resolve", "script.discover", "script.run.ports", "script.availability", "script.directory.check", "worktree.webServers", "sshRelay.status", "sshRelay.stopIfIdle", c.SSHHostPortsMethod, "terminal.write", "terminal.resize", "terminal.setVisibility":
		return true
	}
	return false
}
func relayFailure(id string, err error) c.Response {
	var typed *c.RuntimeError
	if !errors.As(err, &typed) {
		typed = &c.RuntimeError{Code: "INTERNAL_ERROR", Message: err.Error()}
	}
	return c.Response{Kind: "response", ID: id, Error: typed}
}

// Serve answers a computer that is signed in to this one through SSH.
func (s *RemoteRelayServer) Serve(channel io.ReadWriteCloser) error {
	return s.serve(channel, remotePeer{})
}

func (s *RemoteRelayServer) serve(channel io.ReadWriteCloser, peer remotePeer) error {
	var writeMu sync.Mutex
	closed := false
	send := func(value any) error {
		frame, err := EncodeRemoteFrame(value)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		if closed {
			return io.ErrClosedPipe
		}
		for len(frame) > 0 {
			n, err := channel.Write(frame)
			if err != nil {
				return err
			}
			if n == 0 {
				return io.ErrShortWrite
			}
			frame = frame[n:]
		}
		return nil
	}
	defer func() { writeMu.Lock(); closed = true; writeMu.Unlock(); _ = channel.Close() }()
	if err := send(s.hello); err != nil {
		return err
	}
	var eventMu sync.Mutex
	subscribed := false
	chatDelta := false
	sent := uint64(0)
	outstanding := map[uint64]bool{}
	pump := func() {
		eventMu.Lock()
		defer eventMu.Unlock()
		// An event that is skipped brings no acknowledgement to continue after, so
		// this goes on until the channel is full or has everything.
		for subscribed && len(outstanding) < 32 {
			events, err := s.log.read(sent, 32-len(outstanding))
			if err != nil {
				_ = channel.Close()
				return
			}
			if len(events) == 0 {
				return
			}
			for _, event := range events {
				if event.Sequence > sent+1 {
					if err := send(map[string]any{"kind": "relay.gap", "sequence": event.Sequence - 1}); err != nil {
						_ = channel.Close()
						return
					}
				}
				if !peer.gets(event.Event) {
					sent = event.Sequence
					continue
				}
				if update := event.Event.ChatUpdated; update != nil && update.BaseSequence != nil && !chatDelta {
					if s.chatSnapshot == nil {
						_ = channel.Close()
						return
					}
					snapshot, err := s.chatSnapshot(update.ThreadID)
					if err != nil {
						// The Chat may have been removed since this replay entry.
						if err := send(c.RemoteRelayControl{Kind: "relay.gap", Sequence: float64(event.Sequence)}); err != nil {
							_ = channel.Close()
							return
						}
						sent = event.Sequence
						continue
					}
					event.Event = snapshot
				}
				if err := send(event); err != nil {
					_ = channel.Close()
					return
				}
				sent = event.Sequence
				outstanding[sent] = true
			}
		}
	}
	identity := new(int)
	s.mu.Lock()
	s.pumps[identity] = pump
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.pumps, identity); s.mu.Unlock() }()
	var channelMu sync.Mutex
	active := 0
	channelCtx, closeChannel := context.WithCancel(context.Background())
	defer closeChannel()
	previewCancels := map[string]context.CancelFunc{}
	browserEnabled := false
	browser := &relayBrowserHost{ctx: channelCtx, send: send, pending: make(map[string]chan c.BrowserAgentResult)}
	decoder := NewRemoteFrameDecoder(func(raw json.RawMessage) error {
		var kind struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
		}
		if err := json.Unmarshal(raw, &kind); err != nil {
			return err
		}
		if strings.HasPrefix(kind.Kind, "relay.") {
			if _, err := c.ParseRemoteRelayControl(raw); err != nil {
				return err
			}
		}
		switch kind.Kind {
		case "browser.enable":
			browserEnabled = true
			return nil
		case "browser.response":
			if !browserEnabled {
				return errors.New("Browser callbacks are not enabled")
			}
			return browser.receive(raw)
		case "relay.cancel":
			channelMu.Lock()
			cancel := previewCancels[kind.ID]
			channelMu.Unlock()
			if cancel != nil {
				cancel()
			}
			return nil
		case "relay.ping":
			return send(map[string]string{"kind": "relay.pong", "id": kind.ID})
		case "relay.resume":
			control, _ := c.ParseRemoteRelayControl(raw)
			eventMu.Lock()
			if subscribed {
				eventMu.Unlock()
				return errors.New("relay events already subscribed")
			}
			subscribed = true
			chatDelta = control.ChatDelta && s.chatSnapshot != nil
			if control.Incarnation == s.hello.Incarnation {
				sent = uint64(control.Sequence)
			}
			eventMu.Unlock()
			pump()
			return nil
		case "relay.ack":
			control, _ := c.ParseRemoteRelayControl(raw)
			eventMu.Lock()
			if uint64(control.Sequence) > sent {
				eventMu.Unlock()
				return errors.New("invalid relay acknowledgement")
			}
			for sequence := range outstanding {
				if sequence <= uint64(control.Sequence) {
					delete(outstanding, sequence)
				}
			}
			eventMu.Unlock()
			pump()
			return nil
		}
		request, err := c.ParseMigratedRelayRequest(raw)
		if err != nil {
			return err
		}
		if refusal := peer.refuse(request); refusal != nil {
			return send(relayFailure(request.ID, refusal))
		}
		s.mu.Lock()
		channelMu.Lock()
		if previewCancels[request.ID] != nil {
			channelMu.Unlock()
			s.mu.Unlock()
			return errors.New("duplicate active relay preview identity")
		}
		if s.draining || s.active >= 128 || active >= 64 {
			channelMu.Unlock()
			s.mu.Unlock()
			return send(relayFailure(request.ID, &c.RuntimeError{Code: "REMOTE_BUSY", Message: "The SSH relay request limit has been reached.", Retryable: true}))
		}
		active++
		s.active++
		s.requests.Add(1)
		requestCtx := context.Background()
		waits := request.Method == c.ChatSuggestionMethod
		if waits {
			s.waiting++
			requestCtx = s.waits
		}
		requestCtx = peer.context(requestCtx)
		if browserEnabled && relayStartsTurn(request.Method, request.Params) {
			route := c.BrowserAgentHost(func(ctx context.Context, req c.BrowserAgentRequest) c.BrowserAgentResult {
				return browser.call(request.ID, ctx, req)
			})
			requestCtx = context.WithValue(requestCtx, relayBrowserRouteKey{}, route)
		}
		var cancelPreview context.CancelFunc
		if request.Method == c.FilePreviewOpenMethod || request.Method == c.FilePreviewReadMethod {
			requestCtx, cancelPreview = context.WithCancel(peer.context(channelCtx))
			previewCancels[request.ID] = cancelPreview
		}
		channelMu.Unlock()
		s.mu.Unlock()
		go func() {
			defer s.requests.Done()
			defer func() {
				s.mu.Lock()
				s.active--
				if waits {
					s.waiting--
				}
				s.mu.Unlock()
				channelMu.Lock()
				active--
				if cancelPreview != nil {
					cancelPreview()
					delete(previewCancels, request.ID)
				}
				channelMu.Unlock()
			}()
			var opened *c.FilePreviewResource
			closePreview := func() {
				if opened != nil {
					input, _ := c.ParseFileRequest(request.Method, request.Params)
					params, _ := json.Marshal(c.FileRequest{OwnerID: input.OwnerID, ResourceID: opened.ResourceID})
					_, _ = s.handle(context.Background(), c.Request{Method: "files.preview.close", Params: params})
					opened = nil
				}
			}
			began := false
			retire := false
			execute := func() c.Response {
				if err := requestCtx.Err(); err != nil {
					return relayFailure(request.ID, err)
				}
				if !relayEphemeral(request.Method) {
					existing, err := s.receipts.Begin(request)
					if err != nil {
						return relayFailure(request.ID, err)
					}
					if existing != nil {
						return *existing
					}
					began = true
				}
				var result any
				var err error
				if s.blockers != nil && (request.Method == "sshRelay.stop" || request.Method == "sshRelay.stopIfIdle" || request.Method == "sshRelay.status") {
					result, retire, err = s.lifecycle(request.Method)
				} else {
					result, err = s.handle(requestCtx, request)
				}
				if err != nil {
					return relayFailure(request.ID, err)
				}
				if cancelPreview != nil {
					opened, _ = result.(*c.FilePreviewResource)
					if opened != nil && peer.maxFileBytes > 0 && opened.Size > peer.maxFileBytes {
						closePreview()
						return relayFailure(request.ID, remoteFileTooLarge(peer.maxFileBytes))
					}
					if err := requestCtx.Err(); err != nil {
						closePreview()
						return relayFailure(request.ID, err)
					}
				}
				raw, err := json.Marshal(result)
				if err != nil {
					return relayFailure(request.ID, err)
				}
				// One result that does not fit must not end the whole channel.
				if relayEphemeral(request.Method) && len(raw) > MaxRemoteFrameBytes-relayEnvelopeBytes {
					closePreview()
					return relayFailure(request.ID, errors.New("The result exceeds the SSH relay size limit."))
				}
				if _, err := c.ParseMigratedRelayResult(request.Method, raw); err != nil {
					return relayFailure(request.ID, err)
				}
				return c.Response{Kind: "response", ID: request.ID, OK: true, Result: raw}
			}
			response := execute()
			if retire {
				s.stopWaits()
				defer close(s.stopped)
			}
			if began {
				if err := s.receipts.Complete(response); err != nil {
					closePreview()
					_ = channel.Close()
					return
				}
			}
			if !response.OK {
				closePreview()
			}
			if err := send(response); err != nil {
				closePreview()
				_ = channel.Close()
			}
		}()
		return nil
	})
	buffer := make([]byte, 32*1024)
	for {
		n, err := channel.Read(buffer)
		if n > 0 {
			if decodeErr := decoder.Feed(buffer[:n]); decodeErr != nil {
				return decodeErr
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func (s *RemoteRelayServer) waitRequests() { s.requests.Wait() }
