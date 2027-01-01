package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/internal/relaylink"
	"github.com/coder/websocket"
)

const (
	// maxPerHost bounds the devices connected to one computer. Each needs one
	// connection.
	maxPerHost = 32
	// maxHosts bounds the computers that wait here, which the smallest container
	// has the memory for.
	maxHosts = 4_000
	// attemptsPerMinute bounds what one sender may open, and pairingsPerMinute
	// how many pairing codes it may try.
	attemptsPerMinute = 120
	pairingsPerMinute = 10
	// acceptLimit is how long a device waits for the computer to take it.
	acceptLimit = 15 * time.Second
	// roomLimit is how long a room stays open. A pairing code is valid for less.
	roomLimit = 10 * time.Minute
	// pingInterval finds computers that went away without a word, and keeps
	// proxies from closing a quiet connection.
	pingInterval = 30 * time.Second
	// idleLimit ends a joined connection that nothing goes over.
	idleLimit = 10 * time.Minute
)

type options struct {
	maxFileBytes   int64
	bytesPerSecond int64
	addressHeader  string
}

// relay knows who is connected right now, and nothing else.
type relay struct {
	options
	attempts, pairings *counter

	mu      sync.Mutex
	hosts   map[string]*host   // By address.
	rooms   map[string]*host   // By the name of the open room.
	waiting map[string]*device // By the ID of the connection.
}

// host is a computer that others may control.
type host struct {
	connection *websocket.Conn
	room       string
	roomTimer  *time.Timer
	devices    int
}

// device waits to be taken by a host.
type device struct {
	taken chan *websocket.Conn
	gone  chan struct{} // Closed once nobody takes from taken any more.
}

func newRelay(options options) *relay {
	return &relay{
		options: options, attempts: newCounter(attemptsPerMinute), pairings: newCounter(pairingsPerMinute),
		hosts: map[string]*host{}, rooms: map[string]*host{}, waiting: map[string]*device{},
	}
}

func (s *relay) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("GET "+relaylink.HostPath, s.limited(s.attempts, s.serveHost))
	mux.HandleFunc("GET "+relaylink.AcceptPath+"{id}", s.serveAccept)
	mux.HandleFunc("GET "+relaylink.ConnectPath+"{address}", s.limited(s.attempts, s.serveConnect))
	mux.HandleFunc("GET "+relaylink.PairPath+"{room}", s.limited(s.pairings, s.servePair))
	mux.HandleFunc("GET "+relaylink.ComputerPath+"{address}", s.limited(s.attempts, s.serveComputer))
	return mux
}

// limited refuses a sender that asks too often.
func (s *relay) limited(counter *counter, handle http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !counter.allow(s.sender(r), time.Now()) {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		handle(w, r)
	}
}

// sender names where a request came from. One network often has a whole /64 of
// IPv6 addresses, so these count as one.
func (s *relay) sender(r *http.Request) string {
	address, _, _ := net.SplitHostPort(r.RemoteAddr)
	if s.addressHeader != "" {
		address = r.Header.Get(s.addressHeader)
	}
	ip := net.ParseIP(address)
	if ip == nil || ip.To4() != nil {
		return address
	}
	return ip.Mask(net.CIDRMask(64, 128)).String()
}

func accept(w http.ResponseWriter, r *http.Request) (*websocket.Conn, bool) {
	connection, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return nil, false // Accept has answered.
	}
	connection.SetReadLimit(relaylink.MaxMessage)
	return connection, true
}

var (
	// hostToken and roomName are what computers send. Both are made by programs.
	hostToken = regexp.MustCompile(`^[0-9a-f]{64}$`)
	roomName  = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// serveHost keeps a computer reachable until it leaves.
func (s *relay) serveHost(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !hostToken.MatchString(token) {
		http.Error(w, "a token is required", http.StatusUnauthorized)
		return
	}
	address := relaylink.Address(token)
	connection, ok := accept(w, r)
	if !ok {
		return
	}
	defer func() { _ = connection.CloseNow() }()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	current := &host{connection: connection}
	s.mu.Lock()
	previous := s.hosts[address]
	if previous == nil && len(s.hosts) >= maxHosts {
		s.mu.Unlock()
		_ = connection.Close(websocket.StatusTryAgainLater, "the relay is full")
		return
	}
	s.hosts[address] = current
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.hosts[address] == current {
			delete(s.hosts, address)
		}
		s.closeRoom(current)
	}()
	if previous != nil {
		// The same computer came back, for example over another network.
		_ = previous.connection.CloseNow()
	}
	if err := relaylink.Send(ctx, connection, relaylink.Message{Kind: relaylink.KindReady, MaxFileBytes: s.maxFileBytes}); err != nil {
		return
	}
	go func() {
		defer cancel()
		ping(ctx, connection)
	}()
	for {
		message, err := relaylink.Receive(ctx, connection)
		if err != nil {
			return
		}
		if message.Kind != relaylink.KindRoom {
			continue // From a newer computer.
		}
		answer := relaylink.Message{Kind: relaylink.KindRoom, Room: message.Room}
		if !s.openRoom(current, message.Room) {
			answer.Error = "the room is not available"
		}
		if err := relaylink.Send(ctx, connection, answer); err != nil {
			return
		}
	}
}

// ping returns once the other side no longer answers.
func ping(ctx context.Context, connection *websocket.Conn) {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		answer, cancel := context.WithTimeout(ctx, pingInterval)
		err := connection.Ping(answer)
		cancel()
		if err != nil {
			return
		}
	}
}

// openRoom replaces the open room of a computer. Without a name it only closes it.
func (s *relay) openRoom(owner *host, name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeRoom(owner)
	if name == "" {
		return true
	}
	if !roomName.MatchString(name) || s.rooms[name] != nil {
		return false
	}
	owner.room = name
	s.rooms[name] = owner
	owner.roomTimer = time.AfterFunc(roomLimit, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if owner.room == name {
			s.closeRoom(owner)
		}
	})
	return true
}

// closeRoom forgets the open room of a computer. The caller holds mu.
func (s *relay) closeRoom(owner *host) {
	if owner.room != "" {
		delete(s.rooms, owner.room)
		owner.room = ""
		owner.roomTimer.Stop()
	}
}

func (s *relay) serveComputer(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	online := s.hosts[r.PathValue("address")] != nil
	s.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	if !online {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// serveConnect connects a device to the computer at an address. The computer
// itself refuses devices that it does not know.
func (s *relay) serveConnect(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	host := s.hosts[r.PathValue("address")]
	s.mu.Unlock()
	s.join(w, r, host, false)
}

// servePair connects a device to the computer that opened a room, which ends
// the room: each pairing code works once.
func (s *relay) servePair(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	host := s.rooms[r.PathValue("room")]
	if host != nil {
		s.closeRoom(host)
	}
	s.mu.Unlock()
	s.join(w, r, host, true)
}

// join tells the computer about a device and carries what they say until one
// of them leaves.
func (s *relay) join(w http.ResponseWriter, r *http.Request, host *host, pairing bool) {
	if host == nil {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	full := host.devices >= maxPerHost
	if !full {
		host.devices++
	}
	s.mu.Unlock()
	if full {
		http.Error(w, "too many devices", http.StatusServiceUnavailable)
		return
	}
	defer func() { s.mu.Lock(); host.devices--; s.mu.Unlock() }()
	connection, ok := accept(w, r)
	if !ok {
		return
	}
	defer func() { _ = connection.CloseNow() }()
	var random [16]byte
	_, _ = rand.Read(random[:]) // It never fails.
	id := hex.EncodeToString(random[:])
	entry := &device{taken: make(chan *websocket.Conn), gone: make(chan struct{})}
	defer close(entry.gone)
	s.mu.Lock()
	s.waiting[id] = entry
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.waiting, id); s.mu.Unlock() }()
	wait, cancel := context.WithTimeout(r.Context(), acceptLimit)
	defer cancel()
	if err := relaylink.Send(wait, host.connection, relaylink.Message{Kind: relaylink.KindConnection, ID: id, Pairing: pairing}); err != nil {
		_ = connection.Close(websocket.StatusTryAgainLater, "the computer does not answer")
		return
	}
	select {
	case <-wait.Done():
		_ = connection.Close(websocket.StatusTryAgainLater, "the computer does not answer")
	case other := <-entry.taken:
		cancel()
		s.carry(r.Context(), connection, other)
	}
}

// serveAccept is the computer taking a device. The ID, which only it was told,
// is what allows it to.
func (s *relay) serveAccept(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	entry := s.waiting[id]
	delete(s.waiting, id)
	s.mu.Unlock()
	if entry == nil {
		http.NotFound(w, r)
		return
	}
	connection, ok := accept(w, r)
	if !ok {
		return
	}
	select {
	case entry.taken <- connection: // join owns it from here.
	case <-entry.gone:
		_ = connection.CloseNow()
	}
}

// carry passes messages both ways until one side ends.
func (s *relay) carry(ctx context.Context, a, b *websocket.Conn) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	idle := time.AfterFunc(idleLimit, cancel)
	defer idle.Stop()
	var directions sync.WaitGroup
	for _, pair := range [][2]*websocket.Conn{{a, b}, {b, a}} {
		directions.Go(func() {
			defer cancel()
			pass(ctx, pair[0], pair[1], &pace{perSecond: s.bytesPerSecond}, func() { idle.Reset(idleLimit) })
		})
	}
	directions.Wait()
	_ = a.CloseNow()
	_ = b.CloseNow()
}

// pass copies messages in one direction. Reading waits for writing, so neither
// side can fill the memory of the relay.
func pass(ctx context.Context, from, to *websocket.Conn, pace *pace, used func()) {
	for {
		kind, data, err := from.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				_ = to.Close(websocket.StatusNormalClosure, "")
			}
			return
		}
		used()
		if err := pace.wait(ctx, len(data), time.Now()); err != nil {
			return
		}
		if err := to.Write(ctx, kind, data); err != nil {
			return
		}
	}
}

// pace slows a connection down to a number of bytes a second. After a quiet
// time, what one second allows goes through at once.
type pace struct {
	perSecond int64
	next      time.Time // When all bytes so far would have gone through.
}

func (p *pace) wait(ctx context.Context, bytes int, now time.Time) error {
	if p.perSecond == 0 {
		return nil
	}
	if p.next.Before(now) {
		p.next = now
	}
	p.next = p.next.Add(time.Duration(bytes) * time.Second / time.Duration(p.perSecond))
	delay := p.next.Sub(now) - time.Second
	if delay <= 0 {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(delay):
		return nil
	}
}

// counter counts what each sender does within a minute.
type counter struct {
	limit  int
	mu     sync.Mutex
	minute time.Time
	seen   map[string]int
}

func newCounter(limit int) *counter { return &counter{limit: limit, seen: map[string]int{}} }

func (c *counter) allow(sender string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if minute := now.Truncate(time.Minute); !minute.Equal(c.minute) {
		c.minute = minute
		clear(c.seen)
	}
	c.seen[sender]++
	if c.seen[sender] == c.limit+1 {
		slog.Warn("a sender asks too often") // Its address is nobody's business.
	}
	return c.seen[sender] <= c.limit
}
