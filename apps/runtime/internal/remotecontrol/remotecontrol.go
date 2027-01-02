// Package remotecontrol connects this computer, in its own network or through a
// relay, to the devices that may control it and to the computers that it controls. It decides who
// gets in. What a device may do then is up to Options.Serve.
package remotecontrol

import (
	"context"
	"errors"
	"io"
	"log"
	"slices"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/shared/devicelink"
	"github.com/JonZhang3/hearth/shared/relaylink"
	"github.com/coder/websocket"
)

const (
	// codeLimit is how long a pairing code is valid.
	codeLimit = 5 * time.Minute
	// answerLimit is how long a device waits for the user of the other computer.
	answerLimit = 3 * time.Minute
	// handshakeLimit bounds proving who is at the other end.
	handshakeLimit = 20 * time.Second
	// relayCheck is how often a computer without a relay looks for one in its
	// settings.
	relayCheck = time.Minute
	// pingInterval finds out that the relay is gone.
	pingInterval = 30 * time.Second
	timeFormat   = "2006-01-02T15:04:05.000Z"
)

// retryDelays space the attempts to reach the relay. The last one repeats.
var retryDelays = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second, time.Minute}

// Options are what a Service needs of the Runtime.
type Options struct {
	// File keeps the identity and the devices.
	File string
	// Name is that of this computer until the user chooses another one.
	Name string
	// Relay returns the address of the relay, or nothing without one.
	Relay func() string
	// Port returns where devices in this network connect, or zero to take none.
	Port func() int
	// Serve does what a paired device of a kind, see devicelink.Greeting, asks for
	// until connection ends. No
	// transfer of files may be larger than maxFileBytes, unless that is zero.
	Serve func(device, kind string, connection io.ReadWriteCloser, maxFileBytes int64)
	// Removed runs after a device lost its access and its connections.
	Removed func(device string)
	// Changed tells that State returns something else.
	Changed func()
}

// Service is remote control on this computer.
type Service struct {
	options  Options
	identity *devicelink.Identity
	token    string // Of the address at the relay.
	// searchPort is what the variable was when the Service was opened.
	searchPort int

	// roomMu keeps the messages about rooms in the order of what they tell.
	roomMu sync.Mutex

	mu    sync.Mutex
	saved saved
	// stop ends waiting at the relay, and stopped closes after that.
	stop        context.CancelFunc
	stopped     chan struct{}
	relay       *websocket.Conn                      // While it is connected.
	relayFailed bool                                 // The last attempt to reach it failed.
	port        uint16                               // For devices in this network, while there is one.
	connections map[string]map[*devicelink.Conn]bool // By device.
	pairing     *pairing
	joining     *joining
	closed      bool
	workers     sync.WaitGroup
}

// pairing lets another device control this computer.
type pairing struct {
	state  c.RemoteControlPairing
	code   string // What the device has to know: the typed code, or the secret of a QR code.
	scan   bool   // It is shown as a QR code.
	expire *time.Timer
	room   chan error // The relay's answer about the room.
	device chan bool  // The user's answer about the device.
	link   io.Closer  // The connection of the device.
	wrong  int        // How often a device in this network tried another code.
}

// joining lets this computer control another one.
type joining struct {
	state  c.RemoteControlJoining
	cancel context.CancelFunc
}

// failure is an error that the desktop has a text for.
func failure(code, message string) error { return &c.RuntimeError{Code: code, Message: message} }

// Open reads what earlier runs saved, and waits for devices if they may connect.
func Open(options Options) (*Service, error) {
	value, identity, err := load(options.File, devicelink.CleanName(options.Name))
	if err != nil {
		return nil, err
	}
	s := &Service{options: options, identity: identity, token: value.RelayToken, searchPort: searchPort, saved: value, connections: map[string]map[*devicelink.Conn]bool{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	if value.Enabled {
		s.startLocked()
	}
	return s, nil
}

// Close ends all connections.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	if s.joining != nil {
		s.joining.cancel()
	}
	s.mu.Unlock()
	s.disconnect()
	s.workers.Wait()
}

// State returns what the settings show.
func (s *Service) State() c.RemoteControlState {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := c.RemoteControlState{
		Enabled: s.saved.Enabled, RelayFailed: s.saved.Enabled && s.relayFailed, Name: s.saved.Name, Devices: []c.RemoteControlDevice{},
	}
	for _, device := range s.saved.Devices {
		state.Devices = append(state.Devices, c.RemoteControlDevice{
			ID: device.Key, Name: device.Name, Kind: device.Kind, PairedAt: device.PairedAt, LastSeenAt: device.LastSeenAt, Connected: len(s.connections[device.Key]) > 0,
		})
	}
	if s.pairing != nil {
		value := s.pairing.state
		if s.pairing.scan {
			value.QR = s.invitationLocked()
		} else if addresses := ownAddresses(s.port); len(addresses) > 0 {
			value.Address = shownAddress(addresses[0])
		}
		state.Pairing = &value
	}
	if s.joining != nil {
		value := s.joining.state
		state.Joining = &value
	}
	return state
}

// invitationLocked is the text of the QR code that is shown. It names the relay
// only while this computer is connected to it, as no device gets in there otherwise.
func (s *Service) invitationLocked() string {
	invitation := devicelink.Invitation{Secret: s.pairing.code, Fingerprint: s.identity.Public().Fingerprint(), Addresses: ownAddresses(s.port)}
	if s.relay != nil {
		invitation.Relay = s.options.Relay()
	}
	text, err := invitation.Text()
	if err != nil {
		log.Printf("Remote control: %v", err) // The secret and the key are our own.
	}
	return text
}

// Update changes the switch or the name.
func (s *Service) Update(update c.RemoteControlUpdate) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return context.Canceled
	}
	next := s.saved
	if update.Name != nil {
		if next.Name = devicelink.CleanName(*update.Name); next.Name == "" {
			next.Name = devicelink.CleanName(s.options.Name)
		}
	}
	if update.Enabled != nil {
		next.Enabled = *update.Enabled
	}
	if err := s.saveLocked(next); err != nil {
		s.mu.Unlock()
		return err
	}
	if next.Enabled && s.stop == nil {
		s.startLocked()
	}
	s.mu.Unlock()
	if !next.Enabled {
		s.disconnect()
	}
	s.options.Changed()
	return nil
}

// saveLocked writes next and then uses it.
func (s *Service) saveLocked(next saved) error {
	if err := store(s.options.File, next); err != nil {
		return err
	}
	s.saved = next
	return nil
}

// disconnect ends waiting for devices and every connection of one.
func (s *Service) disconnect() {
	s.mu.Lock()
	stop, stopped := s.stop, s.stopped
	s.stop = nil
	s.endPairingLocked()
	for _, connections := range s.connections {
		for connection := range connections {
			_ = connection.Close()
		}
	}
	s.mu.Unlock()
	if stop != nil {
		stop()
		<-stopped
	}
}

// startLocked waits for devices until stop is called.
func (s *Service) startLocked() {
	ctx, cancel := context.WithCancel(context.Background())
	s.stop, s.stopped = cancel, make(chan struct{})
	stopped := s.stopped
	s.workers.Go(func() {
		defer close(stopped)
		var nearby sync.WaitGroup
		defer nearby.Wait()
		nearby.Go(func() { s.waitNearby(ctx) })
		reported := false
		for attempt := 0; ctx.Err() == nil; attempt++ {
			if s.options.Relay() == "" {
				s.setRelayFailed(false)
				select {
				case <-ctx.Done():
				case <-time.After(relayCheck):
				}
				attempt = -1
				continue
			}
			began := time.Now()
			err := s.wait(ctx)
			if ctx.Err() != nil {
				return
			}
			s.setRelayFailed(true)
			if time.Since(began) > time.Minute {
				attempt, reported = 0, false
			}
			if !reported {
				log.Printf("Remote control: the relay cannot be reached and is tried again: %v", err)
				reported = true
			}
			select {
			case <-ctx.Done():
			case <-time.After(retryDelays[min(attempt, len(retryDelays)-1)]):
			}
		}
	})
}

// setRelayFailed tells the settings whether the relay can be reached.
func (s *Service) setRelayFailed(failed bool) {
	s.mu.Lock()
	changed := s.relayFailed != failed
	s.relayFailed = failed
	s.mu.Unlock()
	if changed {
		s.options.Changed()
	}
}

// wait stays connected to the relay and takes the devices it announces.
func (s *Service) wait(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	address := s.options.Relay()
	relay, err := relaylink.Dial(ctx, address, relaylink.HostPath, s.token)
	if err != nil {
		return err
	}
	defer func() { _ = relay.CloseNow() }()
	greeting, stop := context.WithTimeout(ctx, handshakeLimit)
	ready, err := relaylink.Receive(greeting, relay)
	stop()
	if err != nil {
		return err
	}
	if ready.Kind != relaylink.KindReady {
		return errors.New("this is not a relay of Hearth")
	}
	s.mu.Lock()
	s.relay = relay
	s.mu.Unlock()
	s.setRelayFailed(false)
	s.closeRoom() // Or open that of a code that is shown already.
	defer func() {
		s.mu.Lock()
		s.relay = nil
		s.mu.Unlock()
	}()
	go func() {
		defer cancel()
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(pingInterval):
			}
			if answers(ctx, relay, pingInterval) != nil {
				return
			}
		}
	}()
	for {
		message, err := relaylink.Receive(ctx, relay)
		if err != nil {
			return err
		}
		switch message.Kind {
		case relaylink.KindConnection:
			// The wait for stop covers it, as Close and disconnect end its connection.
			s.workers.Go(func() { s.take(ctx, address, message, ready.MaxFileBytes) })
		case relaylink.KindRoom:
			s.mu.Lock()
			if s.pairing != nil && devicelink.Room(s.pairing.code) == message.Room {
				var refused error
				if message.Error != "" {
					refused = errors.New(message.Error)
				}
				select {
				case s.pairing.room <- refused:
				default:
				}
			}
			s.mu.Unlock()
		}
	}
}

func answers(ctx context.Context, relay *websocket.Conn, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return relay.Ping(ctx)
}

// Wake checks the connection to the relay after this computer slept.
func (s *Service) Wake() {
	s.mu.Lock()
	relay := s.relay
	s.mu.Unlock()
	if relay != nil {
		go func() {
			if answers(context.Background(), relay, 5*time.Second) != nil {
				_ = relay.CloseNow()
			}
		}()
	}
}

// messages carries the encrypted messages of a device over the relay.
type messages struct{ connection *websocket.Conn }

func (m messages) ReadMessage() ([]byte, error) {
	_, raw, err := m.connection.Read(context.Background())
	return raw, err
}

func (m messages) WriteMessage(raw []byte) error {
	return m.connection.Write(context.Background(), websocket.MessageBinary, raw)
}

func (m messages) Close() error { return m.connection.CloseNow() }

// take lets a device in that the relay announced, or refuses it.
func (s *Service) take(ctx context.Context, relay string, message relaylink.Message, maxFileBytes int64) {
	link, err := relaylink.Dial(ctx, relay, relaylink.AcceptPath+message.ID, "")
	if err != nil {
		log.Printf("Remote control: a device left before it was connected: %v", err)
		return
	}
	if message.Pairing {
		s.pair(link)
		return
	}
	s.admit(link, maxFileBytes, func() {})
}

// admit lets a paired device in, or refuses it. greeted runs once that is decided.
func (s *Service) admit(link *websocket.Conn, maxFileBytes int64, greeted func()) {
	late := time.AfterFunc(handshakeLimit, func() { _ = link.CloseNow() })
	connection, key, _, err := devicelink.Accept(messages{link}, s.identity, s.greeting(), s.knows)
	if err != nil {
		late.Stop()
		log.Printf("Remote control: a device was refused: %v", err)
		return
	}
	device := key.String()
	kind := s.kindOf(device)
	// The device may have been removed, or the switch turned off, since it was
	// looked up.
	if !late.Stop() || !s.enter(device, connection) {
		_ = connection.Close()
		return
	}
	greeted()
	s.options.Changed()
	defer func() {
		_ = connection.Close()
		s.leave(device, connection)
		s.options.Changed()
	}()
	s.options.Serve(device, kind, connection, maxFileBytes)
}

// greeting is what a paired device learns of this computer.
func (s *Service) greeting() devicelink.Greeting {
	s.mu.Lock()
	defer s.mu.Unlock()
	return devicelink.Greeting{Name: s.saved.Name, Addresses: ownAddresses(s.port)}
}

func (s *Service) name() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saved.Name
}

func (s *Service) knows(key devicelink.PublicKey) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deviceLocked(key.String()) >= 0
}

// kindOf returns what a device said it is when it was paired. What it says while
// it connects does not count, as that could give it more than the user allowed.
func (s *Service) kindOf(device string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if index := s.deviceLocked(device); index >= 0 {
		return s.saved.Devices[index].Kind
	}
	return ""
}

func (s *Service) deviceLocked(key string) int {
	return slices.IndexFunc(s.saved.Devices, func(device savedDevice) bool { return device.Key == key })
}

// enter records a connection, unless the device may not connect any more.
func (s *Service) enter(device string, connection *devicelink.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.saved.Enabled || s.stop == nil || !s.seenLocked(device) {
		return false
	}
	if s.connections[device] == nil {
		s.connections[device] = map[*devicelink.Conn]bool{}
	}
	s.connections[device][connection] = true
	return true
}

func (s *Service) leave(device string, connection *devicelink.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.connections[device], connection)
	s.seenLocked(device)
}

// seenLocked notes that a device was here, and tells whether it is paired.
func (s *Service) seenLocked(device string) bool {
	index := s.deviceLocked(device)
	if index < 0 {
		return false
	}
	next := s.saved
	next.Devices = slices.Clone(next.Devices)
	next.Devices[index].LastSeenAt = time.Now().UTC().Format(timeFormat)
	if err := s.saveLocked(next); err != nil {
		log.Printf("Remote control: %v", err)
	}
	return true
}

// Remove takes the access from a device at once.
func (s *Service) Remove(device string) error {
	s.mu.Lock()
	index := s.deviceLocked(device)
	if index < 0 {
		s.mu.Unlock()
		return nil
	}
	next := s.saved
	next.Devices = slices.Delete(slices.Clone(next.Devices), index, index+1)
	if err := s.saveLocked(next); err != nil {
		s.mu.Unlock()
		return err
	}
	for connection := range s.connections[device] {
		_ = connection.Close()
	}
	s.mu.Unlock()
	s.options.Removed(device)
	s.options.Changed()
	return nil
}
