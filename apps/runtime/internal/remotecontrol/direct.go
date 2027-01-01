package remotecontrol

import (
	"context"
	"crypto/subtle"
	"errors"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/devicelink"
	"github.com/JonZhang3/hearth/internal/relaylink"
	"github.com/coder/websocket"
)

// Devices in the same network connect without a relay. This computer then offers
// the same addresses as a relay does, for itself alone.

const (
	// nearbyLimit bounds looking for a computer in this network before the relay
	// gets its turn, and aloneLimit without a relay.
	nearbyLimit = 1500 * time.Millisecond
	aloneLimit  = 4 * time.Second
	// maxGreetings bounds the connections that have not proved who they are.
	maxGreetings = 32
	// maxWrongCodes ends a pairing code, so that nobody can try codes out.
	maxWrongCodes = 10
)

// nearListener takes connections from this network alone.
type nearListener struct{ net.Listener }

func (l nearListener) Accept() (net.Conn, error) {
	for {
		connection, err := l.Listener.Accept()
		if err != nil || nearAddress(connection.RemoteAddr()) {
			return connection, err
		}
		_ = connection.Close()
	}
}

// waitNearby takes devices of this network until ctx ends.
func (s *Service) waitNearby(ctx context.Context) {
	port := s.options.Port()
	if port == 0 {
		return
	}
	var config net.ListenConfig
	listener, err := config.Listen(ctx, "tcp", ":"+strconv.Itoa(port))
	if err != nil {
		// Another user of this computer may have it. The search tells the port.
		if listener, err = config.Listen(ctx, "tcp", ":0"); err != nil {
			log.Printf("Remote control: devices in this network cannot connect: %v", err)
			return
		}
	}
	own := uint16(listener.Addr().(*net.TCPAddr).Port)
	s.mu.Lock()
	s.port = own
	s.mu.Unlock()
	// Once closing is set, no device starts to be handled, so that the wait below
	// covers all of them.
	var closing bool
	var closingMu sync.Mutex
	greetings := make(chan struct{}, maxGreetings)
	mux := http.NewServeMux()
	// handle lets a device in that knows the right name, and hands it to take.
	handle := func(path string, known func(string) bool, take func(*websocket.Conn, func())) {
		mux.HandleFunc("GET "+path+"{name}", func(w http.ResponseWriter, r *http.Request) {
			if !known(r.PathValue("name")) {
				http.NotFound(w, r)
				return
			}
			select {
			case greetings <- struct{}{}:
			default:
				http.Error(w, "too many connections", http.StatusServiceUnavailable)
				return
			}
			greeted := sync.OnceFunc(func() { <-greetings })
			link, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
			if err != nil {
				greeted()
				return
			}
			link.SetReadLimit(relaylink.MaxMessage)
			closingMu.Lock()
			defer closingMu.Unlock()
			if closing {
				_ = link.CloseNow()
				return
			}
			s.workers.Go(func() {
				defer greeted()
				defer context.AfterFunc(ctx, func() { _ = link.CloseNow() })()
				take(link, greeted)
			})
		})
	}
	address := relaylink.Address(s.token)
	mine := func(name string) bool { return subtle.ConstantTimeCompare([]byte(name), []byte(address)) == 1 }
	handle(relaylink.ConnectPath, mine, func(link *websocket.Conn, greeted func()) { s.admit(link, 0, greeted) })
	handle(relaylink.PairPath, s.opensRoom, func(link *websocket.Conn, _ func()) { s.pair(link) })
	mux.HandleFunc("GET "+relaylink.ComputerPath+"{name}", func(w http.ResponseWriter, r *http.Request) {
		if mine(r.PathValue("name")) {
			w.WriteHeader(http.StatusNoContent)
		} else {
			http.NotFound(w, r)
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: handshakeLimit, IdleTimeout: handshakeLimit, MaxHeaderBytes: 16 << 10, ErrorLog: log.New(quiet{}, "", 0)}
	var searches sync.WaitGroup
	searches.Go(func() {
		answerSearches(ctx, s.searchPort, own, func(find string) bool {
			if find == searchPairing {
				return s.showsCode()
			}
			return find == searchName(address)
		})
	})
	defer context.AfterFunc(ctx, func() { _ = server.Close() })()
	_ = server.Serve(nearListener{listener})
	_ = server.Close()
	searches.Wait()
	closingMu.Lock()
	closing = true
	closingMu.Unlock()
	s.mu.Lock()
	s.port = 0
	s.mu.Unlock()
}

// quiet drops what strangers in the network could otherwise write into the log.
type quiet struct{}

func (quiet) Write(p []byte) (int, error) { return len(p), nil }

// showsCode tells whether a pairing code waits for a device.
func (s *Service) showsCode() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pairing != nil && s.pairing.link == nil && !s.pairing.state.Ended
}

// opensRoom tells whether room is that of the code that waits for a device.
func (s *Service) opensRoom(room string) bool {
	s.mu.Lock()
	current := s.pairing
	if current == nil || current.link != nil || current.state.Ended {
		s.mu.Unlock()
		return false
	}
	if subtle.ConstantTimeCompare([]byte(room), []byte(devicelink.Room(current.state.Code))) == 1 {
		s.mu.Unlock()
		return true
	}
	current.wrong++
	tooMany := current.wrong >= maxWrongCodes
	s.mu.Unlock()
	if tooMany {
		log.Print("Remote control: the pairing code ended after too many wrong ones")
		s.expirePairing(current)
	}
	return false
}

// nearbyClient connects to computers of this network, and never through a proxy.
var nearbyClient = &http.Client{
	Transport: &http.Transport{DisableKeepAlives: true, DialContext: (&net.Dialer{
		Timeout: dialNearbyLimit,
		Control: func(_, address string, _ syscall.RawConn) error {
			if parsed, err := netip.ParseAddrPort(address); err != nil || !near(parsed.Addr()) {
				return errors.New("the address is not in this network")
			}
			return nil
		},
	}).DialContext},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

const dialNearbyLimit = 3 * time.Second

// dialNearby opens a WebSocket at path of the computer at address.
func dialNearby(ctx context.Context, address, path string) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, handshakeLimit)
	defer cancel()
	link, response, err := websocket.Dial(ctx, "http://"+address+path, &websocket.DialOptions{HTTPClient: nearbyClient, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		if response != nil && response.StatusCode == http.StatusNotFound {
			return nil, relaylink.ErrOffline
		}
		return nil, err
	}
	link.SetReadLimit(relaylink.MaxMessage)
	return link, nil
}

// nearbyAddresses sends where a paired computer was before, and where it answers
// now, until ctx ends.
func (s *Service) nearbyAddresses(ctx context.Context, computer c.PairedComputer) <-chan string {
	s.mu.Lock()
	known := slices.Clone(s.saved.Addresses[computer.Key])
	s.mu.Unlock()
	all := make(chan string)
	go func() {
		defer close(all)
		found := findNearby(ctx, s.searchPort, searchName(computer.Address))
		for _, address := range known {
			select {
			case all <- address:
			case <-ctx.Done():
				return
			}
		}
		for address := range found {
			if slices.Contains(known, address) {
				continue
			}
			select {
			case all <- address:
			case <-ctx.Done():
				return
			}
		}
	}()
	return all
}

// connected is a connection with what the computer said, and where it was.
type connected struct {
	connection *devicelink.Conn
	greeting   devicelink.Greeting
	address    string
}

// dialAround connects to a paired computer in this network. It returns nil if
// there is none, and an error if the computer is there but refuses.
func (s *Service) dialAround(ctx context.Context, computer c.PairedComputer, key devicelink.PublicKey, limit time.Duration) (*connected, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	name := s.name()
	var mu sync.Mutex
	var first *connected
	var refusal error
	var attempts sync.WaitGroup
	for address := range s.nearbyAddresses(ctx, computer) {
		attempts.Go(func() {
			link, err := dialNearby(ctx, address, relaylink.ConnectPath+computer.Address)
			if err != nil {
				return
			}
			stop := context.AfterFunc(ctx, func() { _ = link.CloseNow() })
			connection, greeting, err := devicelink.Connect(messages{link}, s.identity, key, name)
			kept := stop()
			mu.Lock()
			defer mu.Unlock()
			var refused *devicelink.RefusedError
			switch {
			case errors.As(err, &refused):
				refusal = err
				cancel()
			case err != nil:
			case first != nil || !kept:
				_ = connection.Close()
			default:
				first = &connected{connection, greeting, address}
				cancel()
			}
		})
	}
	attempts.Wait()
	if first != nil {
		return first, nil
	}
	return nil, refusal
}

// rememberAddresses keeps where a computer was reached and where it says it is.
func (s *Service) rememberAddresses(key, used string, told []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var addresses []string
	add := func(address string) {
		if address != "" && len(addresses) < maxAddresses && !slices.Contains(addresses, address) {
			addresses = append(addresses, address)
		}
	}
	add(used)
	for _, address := range told {
		// It cannot send this computer anywhere else than into this network.
		if parsed, err := netip.ParseAddrPort(address); err == nil && near(parsed.Addr()) && !parsed.Addr().IsLoopback() {
			add(parsed.String())
		}
	}
	for _, address := range s.saved.Addresses[key] {
		add(address)
	}
	if slices.Equal(addresses, s.saved.Addresses[key]) {
		return
	}
	next := s.saved
	next.Addresses = map[string][]string{}
	for other, value := range s.saved.Addresses {
		next.Addresses[other] = value
	}
	next.Addresses[key] = addresses
	if err := s.saveLocked(next); err != nil {
		log.Printf("Remote control: %v", err)
	}
}

// Online tells whether a paired computer can be reached now.
func (s *Service) Online(ctx context.Context, computer c.PairedComputer) bool {
	ctx, cancel := context.WithTimeout(ctx, aloneLimit)
	defer cancel()
	var online sync.Once
	yes := make(chan struct{})
	found := func() { online.Do(func() { close(yes) }); cancel() }
	var asked sync.WaitGroup
	if relay := s.relayOf(computer); relay != "" {
		asked.Go(func() {
			if there, err := relaylink.Online(ctx, relay, computer.Address); err == nil && there {
				found()
			}
		})
	}
	for address := range s.nearbyAddresses(ctx, computer) {
		asked.Go(func() {
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+relaylink.ComputerPath+computer.Address, nil)
			if err != nil {
				return
			}
			response, err := nearbyClient.Do(request)
			if err != nil {
				return
			}
			_ = response.Body.Close()
			if response.StatusCode == http.StatusNoContent {
				found()
			}
		})
	}
	asked.Wait()
	select {
	case <-yes:
		return true
	default:
		return false
	}
}

// relayOf is the relay of a paired computer. One that was paired without a relay
// uses that of this computer, if there is one by now.
func (s *Service) relayOf(computer c.PairedComputer) string {
	if computer.Relay != "" {
		return computer.Relay
	}
	return strings.TrimSuffix(s.options.Relay(), "/")
}
