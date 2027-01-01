package main

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	r "github.com/JonZhang3/hearth/apps/runtime/internal/runtime"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/mcphost"
	"github.com/JonZhang3/hearth/internal/runtimesocket"
)

const (
	// unattendedLimit is how long a Runtime stays with nothing to do and no
	// desktop, so one that crashed can come back to it.
	unattendedLimit = 30 * time.Second
	// hostWait is how long the Runtime waits for a host channel of a desktop
	// that has just connected.
	hostWait = 10 * time.Second
	// stopLimit bounds how long a stop waits for accepted requests.
	stopLimit = 10 * time.Second
)

// clients accepts the programs that use this Runtime over its socket and ends
// the Runtime once none needs it.
type clients struct {
	listener net.Listener
	build    string
	// service tells that this Runtime was started to run without a desktop.
	service string
	desktop *r.DesktopProcess
	// started closes when requests can be served by serve.
	started chan struct{}
	serve   func(ctx context.Context, connection io.ReadWriteCloser, desktop bool) error
	// attached runs when a desktop connects, with the environment of its session.
	attached func(environment map[string]string)
	// remote serves other computers.
	remote *r.RemoteAccess
	// controlled tells that other devices may connect to this computer.
	controlled func() bool
	// live counts the Chats at work.
	live func() int

	mu          sync.Mutex
	stopping    bool
	stopped     chan struct{}
	requests    map[*requestConnection]bool
	desktopID   string
	host        *mcphost.Client
	browser     *mcphost.BrowserClient
	hostChanged chan struct{}
	keepRunning atomic.Bool
	serving     sync.WaitGroup
}

// requestConnection is a requests channel. Ending its input lets the requests
// it already sent settle and answer.
type requestConnection struct {
	net.Conn
	role string
	// leave runs once the client sends nothing more. Requests it sent before
	// may still be running then.
	leave func()
	left  atomic.Bool
}

func (q *requestConnection) endInput() {
	_ = q.SetReadDeadline(time.Now())
}

func (q *requestConnection) Read(p []byte) (int, error) {
	n, err := q.Conn.Read(p)
	if err != nil {
		q.leave()
		// However the client left, the requests it sent are to settle.
		err = io.EOF
	}
	return n, err
}

func newClients(options runtimeOptions, desktop *r.DesktopProcess) (*clients, error) {
	listener, err := runtimesocket.Listen(options.root)
	if err != nil {
		return nil, err
	}
	executable, _ := os.Executable()
	return &clients{
		listener: listener, build: runtimesocket.Build(executable, options.appVersion), service: options.service, desktop: desktop,
		started: make(chan struct{}), stopped: make(chan struct{}), hostChanged: make(chan struct{}),
		requests: map[*requestConnection]bool{},
	}, nil
}

// accept serves connections until the listener closes. Requests wait until the
// Runtime has started.
func (s *clients) accept(ctx context.Context) {
	for {
		connection, err := s.listener.Accept()
		if err != nil {
			select {
			case <-s.stopped:
				return
			case <-ctx.Done():
				return
			case <-time.After(100 * time.Millisecond): // Such as too many open files.
				log.Printf("Accept a connection: %v", err)
				continue
			}
		}
		go s.greet(ctx, connection)
	}
}

func (s *clients) greet(ctx context.Context, raw net.Conn) {
	connection, hello, err := runtimesocket.Accept(raw)
	if err != nil {
		_ = raw.Close()
		return
	}
	welcome := runtimesocket.Welcome{PID: os.Getpid(), Build: s.build, Service: s.service}
	if hello.Protocol != runtimesocket.Protocol {
		welcome.Error = &c.RuntimeError{Code: "RUNTIME_PROTOCOL", Message: "Another version of Hearth is still running in the background. Stop it and try again."}
		_ = runtimesocket.Answer(connection, welcome)
		return
	}
	switch hello.Channel {
	case runtimesocket.ChannelRequests:
		s.serveRequests(ctx, connection, hello, welcome)
	case runtimesocket.ChannelHost, runtimesocket.ChannelBrowser:
		s.attachHost(connection, hello, welcome)
	case runtimesocket.ChannelRemote:
		s.serveRemote(ctx, connection, hello, welcome)
	default:
		welcome.Error = &c.RuntimeError{Code: "INVALID_REQUEST", Message: "Unknown channel."}
		_ = runtimesocket.Answer(connection, welcome)
	}
}

func (s *clients) serveRequests(ctx context.Context, raw net.Conn, hello runtimesocket.Hello, welcome runtimesocket.Welcome) {
	connection := &requestConnection{Conn: raw, role: hello.Role}
	desktop := hello.Role == runtimesocket.RoleDesktop
	connection.leave = sync.OnceFunc(func() {
		connection.left.Store(true)
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.requests, connection)
		if desktop {
			s.desktopID = ""
			s.desktop.Set(0)
			s.closeHosts()
		}
	})
	s.mu.Lock()
	switch {
	case s.stopping:
		s.mu.Unlock()
		_ = raw.Close() // The client starts a new Runtime once this one ended.
		return
	case desktop && s.desktopID != "":
		welcome.Error = &c.RuntimeError{Code: "RUNTIME_IN_USE", Message: "Hearth is already open with this data directory."}
		s.mu.Unlock()
		_ = runtimesocket.Answer(raw, welcome)
		return
	}
	s.requests[connection] = true
	s.serving.Add(1)
	if desktop {
		s.desktopID = hello.Desktop
		s.desktop.Set(hello.PID)
	}
	s.mu.Unlock()
	defer s.serving.Done()
	defer func() {
		_ = raw.Close()
		connection.leave()
	}()
	if runtimesocket.Answer(raw, welcome) != nil {
		return
	}
	select {
	case <-s.started:
	case <-ctx.Done():
		return
	}
	if desktop {
		s.attached(hello.Environment)
	}
	if err := s.serve(ctx, connection, desktop); err != nil && ctx.Err() == nil && !connection.left.Load() {
		log.Printf("Connection of a %s: %v", hello.Role, err)
	}
}

// endStatus ends the connections that only show that the Runtime runs. The
// desktop asks for it once its window and icon are there, so that the icon in
// the background does not go before.
func (s *clients) endStatus() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for other := range s.requests {
		if other.role == runtimesocket.RoleStatus {
			other.endInput()
		}
	}
}

// serveRemote answers another computer until it disconnects.
func (s *clients) serveRemote(ctx context.Context, connection net.Conn, hello runtimesocket.Hello, welcome runtimesocket.Welcome) {
	select {
	case <-s.started:
	case <-s.stopped:
		_ = connection.Close()
		return
	case <-ctx.Done():
		_ = connection.Close()
		return
	}
	if runtimesocket.Answer(connection, welcome) != nil {
		return
	}
	if err := s.remote.Serve(connection, hello.Agent); err != nil && !errors.Is(err, net.ErrClosed) {
		log.Printf("Connection of another computer: %v", err)
	}
}

// desktopConnected tells whether the desktop of this computer is open.
func (s *clients) desktopConnected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.desktopID != ""
}

// attachHost takes a channel on which the Runtime asks the desktop.
func (s *clients) attachHost(connection net.Conn, hello runtimesocket.Hello, welcome runtimesocket.Welcome) {
	s.mu.Lock()
	if s.stopping || hello.Desktop == "" || hello.Desktop != s.desktopID {
		s.mu.Unlock()
		welcome.Error = &c.RuntimeError{Code: "INVALID_REQUEST", Message: "This desktop is not connected."}
		_ = runtimesocket.Answer(connection, welcome)
		return
	}
	s.mu.Unlock()
	if runtimesocket.Answer(connection, welcome) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping || hello.Desktop != s.desktopID {
		_ = connection.Close() // The desktop left while it was answered.
		return
	}
	if hello.Channel == runtimesocket.ChannelHost {
		if s.host != nil {
			s.host.Close()
		}
		s.host = mcphost.NewClient(connection)
	} else {
		if s.browser != nil {
			s.browser.Close()
		}
		s.browser = mcphost.NewBrowserClient(connection)
	}
	close(s.hostChanged)
	s.hostChanged = make(chan struct{})
}

// callHost asks the connected desktop for a host operation. ok is false if
// there is no desktop.
func (s *clients) callHost(operation, value string) (result string, ok bool, err error) {
	deadline := time.After(hostWait)
	for {
		s.mu.Lock()
		host, changed, connected := s.host, s.hostChanged, s.desktopID != ""
		s.mu.Unlock()
		if !connected {
			return "", false, nil
		}
		if host != nil {
			result, err = host.Call(operation, value)
			return result, true, err
		}
		select {
		case <-changed:
		case <-deadline:
			return "", false, nil
		}
	}
}

// callBrowser runs an operation in the connected desktop's built-in browser.
func (s *clients) callBrowser(ctx context.Context, request c.BrowserAgentRequest) c.BrowserAgentResult {
	s.mu.Lock()
	browser := s.browser
	s.mu.Unlock()
	if browser == nil {
		return c.BrowserAgentResult{Error: "The built-in browser is available only while Hearth is open."}
	}
	select {
	case <-browser.Done():
		return c.BrowserAgentResult{Error: "The built-in browser is available only while Hearth is open."}
	default:
		return browser.Call(ctx, request)
	}
}

// stop ends the Runtime after the accepted requests have settled.
func (s *clients) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return
	}
	s.stopping = true
	close(s.stopped)
	_ = s.listener.Close()
	for connection := range s.requests {
		connection.endInput()
	}
}

// wait returns when the Runtime is to end: stopped by a client, by ctx, or
// because nobody needs it any more.
func (s *clients) wait(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	needed := time.Now()
	for waiting := true; waiting; {
		select {
		case <-ctx.Done():
			waiting = false
		case <-s.stopped:
			waiting = false
		case <-tick.C:
			if s.service != "" || s.keepRunning.Load() || s.desktopConnected() || s.controlled() || s.live() > 0 || s.remote.Connected() > 0 {
				needed = time.Now()
			} else if time.Since(needed) > unattendedLimit {
				waiting = false
			}
		}
	}
	s.stop()
	settled := make(chan struct{})
	go func() {
		s.serving.Wait()
		close(settled)
	}()
	select {
	case <-settled:
	case <-ctx.Done():
	case <-time.After(stopLimit):
	}
}

// close releases the channels to the desktop.
func (s *clients) close() {
	s.stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeHosts()
}

// closeHosts drops the channels of a desktop that left. The caller holds mu.
func (s *clients) closeHosts() {
	if s.host != nil {
		s.host.Close()
	}
	if s.browser != nil {
		s.browser.Close()
	}
	s.host, s.browser = nil, nil
}
