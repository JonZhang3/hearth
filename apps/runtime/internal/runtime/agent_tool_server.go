package runtime

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// agentToolServer gives every running agent, in a Chat or a Terminal, its
// Hearth tools on one loopback port. The port opens with the first session and
// stays until the Runtime ends. The zero value is ready to use.
//
// Sessions share only the port. Each has its own address, secret and handlers,
// and its handlers know which Chat or Terminal they serve, so a request cannot
// choose the owner, the Worktree or the permissions of a tool call.
type agentToolServer struct {
	mu       sync.Mutex
	closed   bool
	host     string // The host and port that requests must name.
	server   *http.Server
	sessions map[string]*agentToolSession // By the random part of its address.
}

// agentToolSession is what one agent process, or one thread of a shared one,
// can reach. It ends with that process or thread.
type agentToolSession struct {
	server   *agentToolServer
	id       string                  // The random part of its address.
	secret   string                  // The bearer token its requests must carry.
	handlers map[string]http.Handler // By the last part of the address. Protected by server.mu.
	// ctx ends with the session. The MCP SDK runs a tool to its end whatever
	// happens to the request, so a tool that waits must watch ctx itself.
	ctx    context.Context
	cancel context.CancelFunc
}

// open starts a session, which serves nothing until it gets a handler. The
// caller must close it.
func (s *agentToolServer) open() (*agentToolSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("agent tool server is closed")
	}
	if s.server == nil {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		s.host, s.sessions = listener.Addr().String(), map[string]*agentToolSession{}
		server := &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second}
		s.server = server
		go func() {
			if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
				log.Printf("Serve agent tools: %v", err)
			}
		}()
	}
	ctx, cancel := context.WithCancel(context.Background())
	session := &agentToolSession{server: s, id: rand.Text(), secret: rand.Text(), handlers: map[string]http.Handler{}, ctx: ctx, cancel: cancel}
	s.sessions[session.id] = session
	return session, nil
}

// ServeHTTP passes a request to the session its address names. Requests from
// web pages, and those without that session's secret, reach no handler.
func (s *agentToolServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != s.host || r.Header.Get("Origin") != "" {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	id, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	s.mu.Lock()
	session := s.sessions[id]
	var handler http.Handler
	if session != nil {
		handler = session.handlers[name]
	}
	s.mu.Unlock()
	// One answer for all three, so it does not tell which addresses exist.
	if handler == nil || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+session.secret)) != 1 {
		http.NotFound(w, r)
		return
	}
	// The port outlives the session, so its end must end its requests.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(session.ctx, cancel)()
	http.MaxBytesHandler(handler, 1<<20).ServeHTTP(w, r.WithContext(ctx))
}

// close ends every session and the port. No session can open afterwards.
func (s *agentToolServer) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for id, session := range s.sessions {
		delete(s.sessions, id)
		session.cancel()
	}
	if s.server != nil {
		if err := s.server.Close(); err != nil {
			log.Printf("Close agent tool server: %v", err)
		}
	}
}

// serve makes the handler available under that name.
func (session *agentToolSession) serve(name string, handler http.Handler) {
	session.server.mu.Lock()
	defer session.server.mu.Unlock()
	session.handlers[name] = handler
}

// callContext is a tool call's context that also ends with the session.
func (session *agentToolSession) callContext(ctx context.Context) (context.Context, context.CancelFunc) {
	call, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(session.ctx, cancel)
	return call, func() { stop(); cancel() }
}

// address is where the agent reaches the handler of that name.
func (session *agentToolSession) address(name string) string {
	return "http://" + session.server.host + "/" + session.id + "/" + name
}

// headers are what the agent must send with each request.
func (session *agentToolSession) headers() map[string]string {
	return map[string]string{"Authorization": "Bearer " + session.secret}
}

// close makes the session's address invalid at once and ends the requests
// still open on it. Other sessions keep theirs.
func (session *agentToolSession) close() {
	session.server.mu.Lock()
	delete(session.server.sessions, session.id)
	session.server.mu.Unlock()
	session.cancel()
}
