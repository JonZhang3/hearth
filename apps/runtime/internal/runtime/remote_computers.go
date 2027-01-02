package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A computer that was paired with this one is used like an SSH host. Instead of
// commands, its connection offers three kinds of channels, and nothing else.
const (
	computerRequests = "requests" // What the Runtime over there does, see pairedComputerMethod.
	computerForward  = "forward"  // A port of that computer itself, for previews.
	computerArchive  = "archive"  // One transfer of files.

	remoteArchiveHeader = "Hearth-Archive"
	// computerPing finds out that the other computer is gone.
	computerPing = 15 * time.Second
	// computerAnswer bounds the first answer of the Runtime over there.
	computerAnswer = 20 * time.Second
)

func computerFlow() *http.HTTP2Config {
	flow := remoteChannelFlow()
	flow.SendPingTimeout, flow.PingTimeout = computerPing, computerPing
	return flow
}

// pairedComputerMethod is all that a paired computer may ask of this one. A new
// method stays refused until it is added here. Left out on purpose is what
// manages this computer rather than works on it: accounts, agents and their
// settings, and the Runtime itself.
func pairedComputerMethod(method string) bool {
	switch method {
	case "provider.list", "provider.refresh", "provider.accounts.list",
		"chat.archived.list", "chat.archived.delete", "chat.manage", "chat.thread.get", "chat.attachments.readImageChunk",
		"chatNavigation.getSnapshot", "chatNavigation.list",
		"project.list", "project.directory.resolve", "project.directory.list", "project.create", "project.add", "project.clone",
		"project.folder.clone", "project.folder.discard", "project.sync", "project.remove.inspect",
		"script.discover", c.SSHHostPortsMethod,
		"worktree.createOptions", "worktree.references.search", "worktree.create", "worktree.update", "worktree.detach.inspect", "worktree.remove.inspect":
		return true
	}
	return c.IsRemoteTerminalMethod(method) || c.IsRemoteChatExecutionMethod(method) || c.IsRemoteScriptMethod(method) ||
		c.IsSourceControlMethod(method) || c.IsFileRelayMethod(method)
}

// pairedPhoneMethod is all that a paired phone may ask of this computer. It is
// part of what a paired computer may: a phone shows Chats and works with them,
// but has no Terminals, files, Git or Projects to manage. It may create a
// Worktree, as a new Chat can start in one of its own.
func pairedPhoneMethod(method string) bool {
	switch method {
	case "provider.list", "project.list", "chatNavigation.getSnapshot", "chatNavigation.list",
		"chat.thread.get", "chat.attachments.readImageChunk", "chat.manage", "chat.archived.list", "worktree.create":
		return true
	}
	return c.IsRemoteChatExecutionMethod(method)
}

// remotePeer is the paired computer behind a connection. It is empty for one
// that is signed in through SSH, which may do everything.
type remotePeer struct {
	device       string
	phone        bool
	maxFileBytes int64
}

type remotePeerKey struct{}

func (p remotePeer) context(ctx context.Context) context.Context {
	if p.device == "" {
		return ctx
	}
	return context.WithValue(ctx, remotePeerKey{}, p)
}

// remoteDevice returns the paired computer that a request came from, if any.
func remoteDevice(ctx context.Context) string {
	peer, _ := ctx.Value(remotePeerKey{}).(remotePeer)
	return peer.device
}

// fromPhone reports a request of a paired phone.
func fromPhone(ctx context.Context) bool {
	peer, _ := ctx.Value(remotePeerKey{}).(remotePeer)
	return peer.phone
}

// gets reports whether an event is meant for this device.
func (p remotePeer) gets(event c.RuntimeEvent) bool {
	return p.phone || event.Type != c.HostProvidersChanged
}

// refuse returns why a request may not run.
func (p remotePeer) refuse(request c.Request) error {
	if p.device == "" {
		return nil
	}
	if p.phone && !pairedPhoneMethod(request.Method) || !pairedComputerMethod(request.Method) {
		return &c.RuntimeError{Code: "REMOTE_CONTROL_NOT_ALLOWED", Message: "This can only be done on that computer."}
	}
	if request.Method == c.ChatAttachmentUploadBeginMethod && p.maxFileBytes > 0 {
		var upload c.ChatAttachmentUploadBegin
		if err := json.Unmarshal(request.Params, &upload); err != nil {
			return err
		}
		if int64(upload.Size) > p.maxFileBytes {
			return remoteFileTooLarge(p.maxFileBytes)
		}
	}
	return nil
}

func remoteFileTooLarge(limit int64) error {
	return &c.RuntimeError{
		Code: "REMOTE_FILE_TOO_LARGE", Message: fmt.Sprintf("Files can be up to %d MB.", limit>>20),
		Details: map[string]any{"megabytes": strconv.FormatInt(limit>>20, 10)},
	}
}

// ServePhone answers the paired phone device until session ends. It offers the
// channel for requests alone.
func (a *RemoteAccess) ServePhone(device string, session io.ReadWriteCloser, maxFileBytes int64) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /"+computerRequests, a.requestsOf(remotePeer{device: device, phone: true, maxFileBytes: maxFileBytes}))
	_ = a.serve(session, func() error {
		return serveChannels(session, mux, computerFlow())
	})
}

// requestsOf serves the channel for the requests of a paired device.
func (a *RemoteAccess) requestsOf(peer remotePeer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		channel := newServedChannel(w, r)
		defer channel.end()
		if err := a.server.serve(channel, peer); err != nil && r.Context().Err() == nil {
			log.Printf("Connection of a paired device: %v", err)
		}
	}
}

// ServeComputer answers the paired computer device until session ends.
func (a *RemoteAccess) ServeComputer(device string, session io.ReadWriteCloser, maxFileBytes int64, ownsFolder func(string) bool) {
	peer := remotePeer{device: device, maxFileBytes: maxFileBytes}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /"+computerRequests, a.requestsOf(peer))
	mux.HandleFunc("POST /"+computerForward, func(w http.ResponseWriter, r *http.Request) {
		// Other computers in the network of this one are not part of the bargain.
		if host, _, err := net.SplitHostPort(r.Header.Get(remoteAddressHeader)); err != nil || !loopbackHost(host) {
			http.Error(w, "only ports of this computer are available", http.StatusForbidden)
			return
		}
		serveRemoteForward(w, r)
	})
	mux.HandleFunc("POST /"+computerArchive, func(w http.ResponseWriter, r *http.Request) {
		var job fileArchiveJob
		raw, err := base64.RawURLEncoding.DecodeString(r.Header.Get(remoteArchiveHeader))
		if err == nil {
			err = json.Unmarshal(raw, &job)
		}
		if err != nil || !ownsFolder(job.Root) {
			http.Error(w, "unknown folder", http.StatusForbidden)
			return
		}
		channel := newServedChannel(w, r)
		defer channel.end()
		if err := job.serve(channel, channel, maxFileBytes); err != nil && r.Context().Err() == nil {
			log.Printf("File transfer of a paired computer: %v", err)
		}
	})
	_ = a.serve(session, func() error {
		return serveChannels(session, mux, computerFlow())
	})
}

func loopbackHost(host string) bool {
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

// servedChannel is the end of a channel on the computer that is asked.
type servedChannel struct {
	io.Reader
	w       http.ResponseWriter
	control *http.ResponseController
	mu      sync.Mutex
	closed  bool // Nothing more is written.
	ended   bool // The handler returned, so w and control must not be used any more.
}

func newServedChannel(w http.ResponseWriter, r *http.Request) *servedChannel {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	channel := &servedChannel{Reader: r.Body, w: w, control: http.NewResponseController(w)}
	_ = channel.control.Flush()
	return channel
}

func (s *servedChannel) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	n, err := s.w.Write(p)
	if err == nil {
		err = s.control.Flush()
	}
	return n, err
}

// Close ends reading, after which the handler returns and the channel ends.
func (s *servedChannel) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.ended {
		return nil
	}
	return s.control.SetReadDeadline(time.Now())
}

// end is called before the handler returns. A request can outlive its channel
// and still try to answer, and net/http panics when w is used by then.
func (s *servedChannel) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed, s.ended = true, true
}

// computerTransport is the connection to a paired computer.
type computerTransport struct {
	channels *remoteChannels
	session  *watchedSession
}

// ComputerConnector connects to paired computers with dial, and to SSH hosts
// with ssh.
func ComputerConnector(dial func(context.Context, c.PairedComputer) (io.ReadWriteCloser, error), ssh SSHTransportConnector) SSHTransportConnector {
	return func(ctx context.Context, target SSHExecutionTarget, config c.SSHResolvedConfig, trustPath string, ask func(context.Context, SSHQuestion) (string, error)) (SSHTransport, error) {
		if target.Target.Computer == nil {
			return ssh(ctx, target, config, trustPath, ask)
		}
		connection, err := dial(ctx, *target.Target.Computer)
		if err != nil {
			return nil, err
		}
		return newComputerTransport(ctx, connection)
	}
}

func newComputerTransport(ctx context.Context, connection io.ReadWriteCloser) (*computerTransport, error) {
	session := &watchedSession{ReadWriteCloser: connection, listeners: map[*func()]bool{}}
	channels, err := newRemoteChannelsWith(ctx, session, computerFlow())
	if err != nil {
		_ = session.Close()
		return nil, err
	}
	return &computerTransport{channels, session}, nil
}

func (t *computerTransport) Kind() string { return "paired" }

func (t *computerTransport) Exec(string) (SSHChannel, error) {
	return nil, errors.New("a paired computer runs no commands for this one")
}

func (t *computerTransport) Forward(host string, port int) (SSHChannel, error) {
	return t.channels.open(computerForward, remoteAddressHeader, net.JoinHostPort(host, strconv.Itoa(port)))
}

func (t *computerTransport) archive(job fileArchiveJob) (SSHChannel, error) {
	return t.channels.open(computerArchive, remoteArchiveHeader, job.argument())
}

// attach opens the channel for requests.
func (t *computerTransport) attach(ctx context.Context) (*RemoteRPCClient, error) {
	channel, err := t.channels.open(computerRequests, "", "")
	if err != nil {
		return nil, err
	}
	client := NewRemoteRPCClient(channel, RelayRPCCodec{}, computerAnswer)
	if _, err := client.Ready(ctx); err != nil {
		client.Close()
		return nil, err
	}
	// Both say what they can do, and nobody replaces the Runtime over there.
	client.SetBuildCompatible(true)
	return client, nil
}

// probe waits for any answer of the other computer.
func (t *computerTransport) probe(ctx context.Context) {
	channel, err := t.channels.open(computerForward, remoteAddressHeader, "")
	if err != nil {
		return
	}
	stop := context.AfterFunc(ctx, func() { _ = channel.Close() })
	defer stop()
	_ = channel.Wait() // It refuses the empty address.
	_ = channel.Close()
}

func (t *computerTransport) Close() { _ = t.session.Close() }

func (t *computerTransport) OnClose(listener func()) func() { return t.session.onClose(listener) }

// watchedSession tells when a connection ends, whichever side ends it.
type watchedSession struct {
	io.ReadWriteCloser
	mu        sync.Mutex
	closed    bool
	listeners map[*func()]bool
}

func (s *watchedSession) Read(p []byte) (int, error) {
	n, err := s.ReadWriteCloser.Read(p)
	if err != nil {
		_ = s.Close()
	}
	return n, err
}

func (s *watchedSession) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	listeners := s.listeners
	s.listeners = nil
	s.mu.Unlock()
	err := s.ReadWriteCloser.Close()
	for listener := range listeners {
		(*listener)()
	}
	return err
}

func (s *watchedSession) onClose(listener func()) func() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		listener()
		return func() {}
	}
	entry := &listener
	s.listeners[entry] = true
	s.mu.Unlock()
	return func() { s.mu.Lock(); delete(s.listeners, entry); s.mu.Unlock() }
}

// CloseDeviceTerminals ends the Terminals that a paired computer started here.
func (s *TerminalService) CloseDeviceTerminals(device string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.mu.Lock()
	tabs := map[terminalKey]bool{}
	for key, pane := range s.panes {
		if pane.device == device {
			tabs[terminalKey{worktree: key.worktree, tab: key.tab}] = true
		}
	}
	var failures []error
	pending := map[terminalKey]*terminalRetirement{}
	for key := range tabs {
		exits, err := s.closeTabProcessesLocked(ctx, key)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		pending[key] = exits
	}
	s.mu.Unlock()
	for key, exits := range pending {
		if !awaitTerminalExit(ctx, key, exits, 5*time.Second) {
			failures = append(failures, errors.New("a Terminal did not end"))
			continue
		}
		s.mu.Lock()
		delete(s.stopping, key)
		s.mu.Unlock()
	}
	return errors.Join(failures...)
}
