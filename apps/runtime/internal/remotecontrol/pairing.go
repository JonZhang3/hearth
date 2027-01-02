package remotecontrol

import (
	"context"
	"crypto/subtle"
	"errors"
	"log"
	"slices"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/shared/devicelink"
	"github.com/JonZhang3/hearth/shared/nearby"
	"github.com/JonZhang3/hearth/shared/relaylink"
	"github.com/coder/websocket"
)

// StartPairing makes a code with which one device can ask to control this
// computer: a QR code if scan is set, and otherwise one to type. It replaces an
// earlier code, so that only the one that is shown works.
func (s *Service) StartPairing(ctx context.Context, scan bool) error {
	s.mu.Lock()
	if !s.saved.Enabled || s.stop == nil {
		s.mu.Unlock()
		return failure("REMOTE_CONTROL_OFF", "Allow other devices to control this computer first.")
	}
	current := &pairing{
		scan: scan, state: c.RemoteControlPairing{ExpiresAt: time.Now().Add(codeLimit).UTC().Format(timeFormat)},
		room: make(chan error, 1), device: make(chan bool, 1),
	}
	if scan {
		current.code = devicelink.NewSecret()
	} else {
		current.code = devicelink.NewCode()
		current.state.Code = current.code
	}
	s.endPairingLocked()
	s.pairing = current
	current.expire = time.AfterFunc(codeLimit, func() { s.expirePairing(current) })
	relay := s.relay
	s.mu.Unlock()
	if relay != nil {
		// The code works in this network without the relay, so that its failure
		// does not matter here. The settings show it.
		ctx, cancel := context.WithTimeout(ctx, roomLimit)
		defer cancel()
		err := s.syncRoom(ctx)
		if err == nil {
			select {
			case err = <-current.room:
			case <-ctx.Done():
				err = ctx.Err()
			}
		}
		if err != nil {
			log.Printf("Remote control: open a room at the relay: %v", err)
		}
	}
	s.options.Changed()
	return nil
}

// roomLimit bounds waiting for the relay before a code is shown.
const roomLimit = 5 * time.Second

// expirePairing ends a code that no device used in time.
func (s *Service) expirePairing(current *pairing) {
	s.mu.Lock()
	unused := s.pairing == current && current.link == nil
	if unused {
		current.state.Ended = true
	}
	s.mu.Unlock()
	if unused {
		s.closeRoom()
		s.options.Changed()
	}
}

// syncRoom has the relay open the room of a code that waits for a device, or
// close the room if there is none.
func (s *Service) syncRoom(ctx context.Context) error {
	s.roomMu.Lock()
	defer s.roomMu.Unlock()
	s.mu.Lock()
	relay, room := s.relay, ""
	if s.pairing != nil && s.pairing.link == nil && !s.pairing.state.Ended {
		room = devicelink.Room(s.pairing.code)
	}
	s.mu.Unlock()
	if relay == nil {
		return errors.New("the relay is not connected")
	}
	return relaylink.Send(ctx, relay, relaylink.Message{Kind: relaylink.KindRoom, Room: room})
}

// closeRoom tells the relay that a code no longer counts. This computer refuses
// it in any case.
func (s *Service) closeRoom() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), handshakeLimit)
		defer cancel()
		_ = s.syncRoom(ctx)
	}()
}

// endPairingLocked refuses the device that waits, if there is one.
func (s *Service) endPairingLocked() {
	current := s.pairing
	if current == nil {
		return
	}
	s.pairing = nil
	current.expire.Stop()
	select {
	case current.device <- false:
	default:
	}
	s.closeRoom()
}

// CancelPairing ends the pairing that StartPairing began.
func (s *Service) CancelPairing() {
	s.mu.Lock()
	s.endPairingLocked()
	s.mu.Unlock()
	s.options.Changed()
}

// Answer decides about the device that shows a number. The number names it, so
// an answer cannot reach another device than the one the user saw.
func (s *Service) Answer(answer c.RemoteControlAnswer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.pairing
	if current == nil || current.state.Number == "" || subtle.ConstantTimeCompare([]byte(current.state.Number), []byte(answer.Number)) != 1 {
		return failure("REMOTE_CONTROL_PAIRING_ENDED", "The other device no longer waits.")
	}
	select {
	case current.device <- answer.Allow:
	default:
	}
	return nil
}

// pair takes the device that used the code, and lets it in if the user agrees.
func (s *Service) pair(link *websocket.Conn) {
	defer func() { _ = link.CloseNow() }()
	s.mu.Lock()
	current := s.pairing
	if current == nil || current.state.Ended || current.link != nil {
		s.mu.Unlock()
		return
	}
	current.link = messages{link}
	current.expire.Stop()
	code, name := current.code, s.saved.Name
	addresses := ownAddresses(s.port)
	s.mu.Unlock()
	allowed := false
	defer func() {
		s.mu.Lock()
		if s.pairing == current {
			if current.state.Number == "" {
				// The device never got as far as asking. Its code is used up.
				current.state.Ended = true
			} else {
				s.pairing = nil
			}
		}
		s.mu.Unlock()
		s.options.Changed()
	}()
	late := time.AfterFunc(handshakeLimit, func() { _ = link.CloseNow() })
	device, err := devicelink.Pair(messages{link}, s.identity, code, devicelink.Greeting{Name: name}, true)
	if err != nil || !late.Stop() {
		log.Printf("Remote control: a pairing failed: %v", err)
		return
	}
	s.mu.Lock()
	current.state.Device, current.state.Kind, current.state.Number = device.Name, device.Kind, device.Number
	s.mu.Unlock()
	s.options.Changed()
	// The device says nothing while it waits, so an end of reading means that it left.
	left := make(chan struct{})
	go func() {
		defer close(left)
		_, _, _ = device.Wait()
	}()
	select {
	case allowed = <-current.device:
	case <-left:
		return
	case <-time.After(answerLimit):
	}
	if allowed {
		if err := s.add(device); err != nil {
			log.Printf("Remote control: %v", err)
			allowed = false
		}
	}
	if err := device.Answer(allowed, devicelink.Computer{Relay: s.options.Relay(), Address: relaylink.Address(s.token), Addresses: addresses}); err != nil {
		return
	}
	// The device closes the connection once it has the answer.
	select {
	case <-left:
	case <-time.After(handshakeLimit):
	}
}

// add saves a device that the user allowed. One that was paired before keeps
// its place.
func (s *Service) add(device *devicelink.Pairing) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.saved.Enabled {
		return errors.New("remote control was turned off")
	}
	next := s.saved
	next.Devices = slices.Clone(next.Devices)
	value := savedDevice{Key: device.Key.String(), Name: device.Name, Kind: device.Kind, PairedAt: time.Now().UTC().Format(timeFormat)}
	if value.Name == "" {
		value.Name = value.Key[:8]
	}
	if index := s.deviceLocked(value.Key); index >= 0 {
		next.Devices[index] = value
	} else {
		next.Devices = append(next.Devices, value)
	}
	return s.saveLocked(next)
}

// Joined is a computer that allowed this one to control it.
type Joined struct {
	c.PairedComputer
	Name string
}

var errInvalidCode = failure("REMOTE_CONTROL_CODE_INVALID", "The pairing code is wrong or has expired.")

// findRoom connects to the computer that shows a code: at address if the user
// typed one, and otherwise in this network or through the relay. It also returns
// the address at which it was. Only a computer that shows another code can tell
// that this one is wrong; else none is found.
func (s *Service) findRoom(ctx context.Context, code, address string) (*websocket.Conn, string, error) {
	path := relaylink.PairPath + devicelink.Room(code)
	notFound := failure("REMOTE_CONTROL_NOT_FOUND", "No computer with this pairing code was found.")
	if address != "" {
		address, err := nearby.TypedAddress(address)
		if err != nil {
			return nil, "", notFound
		}
		link, err := nearby.Dial(ctx, address, path)
		switch {
		case errors.Is(err, relaylink.ErrOffline):
			return nil, "", errInvalidCode
		case err != nil:
			return nil, "", notFound
		}
		return link, address, nil
	}
	relay, limit := s.options.Relay(), aloneLimit
	if relay != "" {
		limit = nearbyLimit
	}
	searching, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	wrong := false
	for address := range nearby.Find(searching, s.searchPort, nearby.Pairing, searchTargets) {
		link, err := nearby.Dial(ctx, address, path)
		if err == nil {
			return link, address, nil
		}
		wrong = wrong || errors.Is(err, relaylink.ErrOffline)
	}
	if relay != "" && ctx.Err() == nil {
		link, err := relaylink.Dial(ctx, relay, path, "")
		switch {
		case err == nil:
			return link, "", nil
		case errors.Is(err, relaylink.ErrOffline):
			// The code can be right, and the computer that shows it not be at this
			// relay. The user then gets to type its address.
		case !wrong:
			return nil, "", failure("REMOTE_CONTROL_RELAY_UNREACHABLE", "The relay cannot be reached.")
		}
	}
	if wrong {
		return nil, "", errInvalidCode
	}
	return nil, "", notFound
}

// Join asks the computer that shows a code to be controlled by this one. address
// is only needed if the computer is not found by itself. Join returns once the
// user there has decided.
func (s *Service) Join(ctx context.Context, text, address string) (*Joined, error) {
	code, err := devicelink.ParseCode(text)
	if err != nil {
		return nil, errInvalidCode
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	current := &joining{cancel: cancel}
	s.mu.Lock()
	if s.closed || s.joining != nil {
		s.mu.Unlock()
		return nil, failure("REMOTE_CONTROL_BUSY", "Another computer is being added.")
	}
	s.joining = current
	name := s.saved.Name
	// The other computer remembers this one, so its identity has to last.
	err = s.saveLocked(s.saved)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.joining = nil
		s.mu.Unlock()
		s.options.Changed()
	}()
	if err != nil {
		return nil, err
	}
	link, used, err := s.findRoom(ctx, code, address)
	if ctx.Err() != nil {
		if link != nil {
			_ = link.CloseNow()
		}
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = link.CloseNow() }()
	stop := context.AfterFunc(ctx, func() { _ = link.CloseNow() })
	defer stop()
	late := time.AfterFunc(handshakeLimit, func() { _ = link.CloseNow() })
	device, err := devicelink.Pair(messages{link}, s.identity, code, devicelink.Greeting{Name: name}, false)
	late.Stop()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, joinFailure(err)
	}
	if device.Key == s.identity.Public() {
		return nil, failure("REMOTE_CONTROL_SAME_COMPUTER", "This is the pairing code of this computer.")
	}
	s.mu.Lock()
	current.state = c.RemoteControlJoining{Computer: device.Name, Number: device.Number}
	s.mu.Unlock()
	s.options.Changed()
	waiting := time.AfterFunc(answerLimit+handshakeLimit, func() { _ = link.CloseNow() })
	defer waiting.Stop()
	computer, allowed, err := device.Wait()
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, failure("REMOTE_CONTROL_PAIRING_ENDED", "The other computer ended the pairing.")
	case !allowed:
		return nil, failure("REMOTE_CONTROL_REFUSED", "The other computer refused the connection.")
	}
	if computer.Relay != "" {
		if _, err := relaylink.ParseRelay(computer.Relay); err != nil {
			return nil, err
		}
	}
	s.rememberAddresses(device.Key.String(), used, computer.Addresses)
	joined := &Joined{c.PairedComputer{Key: device.Key.String(), Relay: computer.Relay, Address: computer.Address}, device.Name}
	if joined.Name == "" {
		joined.Name = joined.Key[:8]
	}
	return joined, nil
}

// CancelJoin ends Join.
func (s *Service) CancelJoin() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.joining != nil {
		s.joining.cancel()
	}
}

// joinFailure explains why a pairing or connection did not come about.
func joinFailure(err error) error {
	var refused *devicelink.RefusedError
	switch {
	case !errors.As(err, &refused):
		return failure("REMOTE_CONTROL_PAIRING_ENDED", "The other computer ended the pairing.")
	case refused.Reason == devicelink.RefusedUnknown:
		return failure("REMOTE_CONTROL_NOT_PAIRED", "The computer no longer allows this one to control it.")
	case refused.Protocol > devicelink.Protocol:
		return failure("REMOTE_CONTROL_UPDATE_HERE", "The other computer runs a newer Hearth. Update this one.")
	}
	return failure("REMOTE_CONTROL_UPDATE_THERE", "The other computer runs an older Hearth. Update it.")
}

// Dial connects to a computer that this one was paired with, in this network if
// it is there, and otherwise through the relay.
func (s *Service) Dial(ctx context.Context, computer c.PairedComputer) (*devicelink.Conn, error) {
	key, err := devicelink.ParsePublicKey(computer.Key)
	if err != nil {
		return nil, err
	}
	relay, limit := s.relayOf(computer), aloneLimit
	if relay != "" {
		limit = nearbyLimit
	}
	around, err := s.dialAround(ctx, computer, key, limit)
	switch {
	case ctx.Err() != nil:
		if around != nil {
			_ = around.connection.Close()
		}
		return nil, ctx.Err()
	case err != nil:
		return nil, joinFailure(err)
	case around != nil:
		s.rememberAddresses(computer.Key, around.address, around.greeting.Addresses)
		s.Reached(computer.Key)
		return around.connection, nil
	case relay == "":
		return nil, failure("REMOTE_COMPUTER_OFFLINE", "The computer is offline.")
	}
	link, err := relaylink.Dial(ctx, relay, relaylink.ConnectPath+computer.Address, "")
	switch {
	case errors.Is(err, relaylink.ErrOffline):
		return nil, failure("REMOTE_COMPUTER_OFFLINE", "The computer is offline.")
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, failure("REMOTE_CONTROL_RELAY_UNREACHABLE", "The relay cannot be reached.")
	}
	stop := context.AfterFunc(ctx, func() { _ = link.CloseNow() })
	defer stop()
	late := time.AfterFunc(handshakeLimit, func() { _ = link.CloseNow() })
	defer late.Stop()
	connection, greeting, err := devicelink.Connect(messages{link}, s.identity, key, s.name())
	if err == nil {
		s.rememberAddresses(computer.Key, "", greeting.Addresses)
		s.Reached(computer.Key)
		return connection, nil
	}
	var refused *devicelink.RefusedError
	if errors.As(err, &refused) {
		return nil, joinFailure(err)
	}
	return nil, failure("REMOTE_COMPUTER_OFFLINE", "The computer did not answer.")
}

// Reached notes that a computer was connected just now.
func (s *Service) Reached(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.saved
	next.Computers = map[string]string{key: time.Now().UTC().Format(timeFormat)}
	for other, at := range s.saved.Computers {
		if other != key {
			next.Computers[other] = at
		}
	}
	if err := s.saveLocked(next); err != nil {
		log.Printf("Remote control: %v", err)
	}
}

// LastReached returns when a computer was last connected.
func (s *Service) LastReached(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saved.Computers[key]
}
