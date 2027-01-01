// Package devicelink connects two devices of a person over a network or a relay
// that they do not have to trust. It proves which device is at the other end and encrypts
// what they say, with the Noise protocol framework (https://noiseprotocol.org).
package devicelink

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/flynn/noise"
)

// Protocol changes when devices of different versions can no longer talk to
// each other.
const Protocol = 1

const (
	keySize = 32
	// maxMessage is the largest message of Noise.
	maxMessage = 65535
	// tagSize is what encryption adds to a message.
	tagSize = 16
	maxName = 64
)

var suite = noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256)

// Messages carries whole messages of up to 64 KiB, in order.
type Messages interface {
	ReadMessage() ([]byte, error)
	WriteMessage([]byte) error
	Close() error
}

// PublicKey names a device for good. Only the device itself has the private key.
type PublicKey [keySize]byte

func (k PublicKey) String() string { return hex.EncodeToString(k[:]) }

// ParsePublicKey reads what String wrote.
func ParsePublicKey(text string) (PublicKey, error) {
	var key PublicKey
	raw, err := hex.DecodeString(text)
	if err != nil || len(raw) != keySize {
		return key, errors.New("invalid device key")
	}
	copy(key[:], raw)
	return key, nil
}

// Identity is the key pair of this device.
type Identity struct{ pair noise.DHKey }

// NewIdentity makes a key pair.
func NewIdentity() (*Identity, error) {
	pair, err := noise.DH25519.GenerateKeypair(rand.Reader)
	return &Identity{pair}, err
}

// ParseIdentity restores the identity whose Private returned text.
func ParseIdentity(text string) (*Identity, error) {
	raw, err := hex.DecodeString(text)
	if err != nil || len(raw) != keySize {
		return nil, errors.New("invalid private device key")
	}
	// Noise derives the public key from the random bytes it is given.
	pair, err := noise.DH25519.GenerateKeypair(strings.NewReader(string(raw)))
	return &Identity{pair}, err
}

// Private is the secret half, for the file that keeps it.
func (i *Identity) Private() string { return hex.EncodeToString(i.pair.Private) }

// Public is the half that other devices know.
func (i *Identity) Public() PublicKey { return PublicKey(i.pair.Public) }

// Greeting is what the devices tell each other while they connect. It is
// encrypted, but only the key of the other device is proven by then.
type Greeting struct {
	Protocol int    `json:"protocol"`
	Name     string `json:"name"`
	// Kind is what the connecting device says it is, see KindPhone. It is only
	// kept from pairing, where a person allows the device.
	Kind string `json:"kind,omitempty"`
	// Addresses are where the controlled computer is in its own network.
	Addresses []string `json:"addresses,omitempty"`
	// Refused is why the controlled computer ends the connection.
	Refused string `json:"refused,omitempty"`
}

// KindPhone is the Greeting.Kind of a phone or tablet. A computer has none.
const KindPhone = "phone"

// Reasons of Greeting.Refused.
const (
	RefusedUnknown = "unknown" // The device is not paired, or no longer.
	RefusedVersion = "version" // The versions of Hearth do not fit together.
)

// RefusedError tells that the controlled computer did not let this device in.
type RefusedError struct {
	Reason string
	// Protocol is that of the other computer.
	Protocol int
}

func (e *RefusedError) Error() string { return "the computer refused the connection: " + e.Reason }

// CleanName makes the name another device gives itself safe to show.
func CleanName(name string) string {
	name = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError || unicode.Is(unicode.Cf, r) {
			return ' ' // Also marks that turn the direction of the text around.
		}
		return r
	}, name)), " ")
	if letters := []rune(name); len(letters) > maxName {
		name = string(letters[:maxName])
	}
	return name
}

func encodeGreeting(greeting Greeting) []byte {
	raw, _ := json.Marshal(greeting) // It cannot fail.
	return raw
}

func decodeGreeting(raw []byte) (Greeting, error) {
	var greeting Greeting
	err := json.Unmarshal(raw, &greeting)
	greeting.Name = CleanName(greeting.Name)
	return greeting, err
}

// Connect opens a connection to the paired computer with the key other. It
// closes messages if that fails.
func Connect(messages Messages, identity *Identity, other PublicKey, name string) (*Conn, Greeting, error) {
	connection, greeting, err := connect(messages, identity, other, name)
	if err != nil {
		_ = messages.Close()
	}
	return connection, greeting, err
}

func connect(messages Messages, identity *Identity, other PublicKey, name string) (*Conn, Greeting, error) {
	state, err := noise.NewHandshakeState(noise.Config{
		CipherSuite: suite, Pattern: noise.HandshakeIK, Initiator: true, Prologue: []byte("hearth-control"),
		StaticKeypair: identity.pair, PeerStatic: other[:],
	})
	if err != nil {
		return nil, Greeting{}, err
	}
	hello, _, _, err := state.WriteMessage(nil, encodeGreeting(Greeting{Protocol: Protocol, Name: name}))
	if err != nil {
		return nil, Greeting{}, err
	}
	if err := messages.WriteMessage(hello); err != nil {
		return nil, Greeting{}, err
	}
	answer, err := messages.ReadMessage()
	if err != nil {
		return nil, Greeting{}, err
	}
	payload, send, receive, err := state.ReadMessage(nil, answer)
	if err != nil {
		return nil, Greeting{}, fmt.Errorf("the answer is not from the paired computer: %w", err)
	}
	greeting, err := decodeGreeting(payload)
	if err != nil {
		return nil, Greeting{}, err
	}
	if greeting.Refused != "" {
		return nil, greeting, &RefusedError{greeting.Refused, greeting.Protocol}
	}
	return newConn(messages, send, receive), greeting, nil
}

// Accept answers a device that connects. own is what it learns of this computer
// if it is let in. known tells whether the device with a
// key may control this computer. It closes messages if the device is refused.
func Accept(messages Messages, identity *Identity, own Greeting, known func(PublicKey) bool) (*Conn, PublicKey, Greeting, error) {
	connection, key, greeting, err := acceptDevice(messages, identity, own, known)
	if err != nil {
		_ = messages.Close()
	}
	return connection, key, greeting, err
}

func acceptDevice(messages Messages, identity *Identity, allowed Greeting, known func(PublicKey) bool) (*Conn, PublicKey, Greeting, error) {
	state, err := noise.NewHandshakeState(noise.Config{
		CipherSuite: suite, Pattern: noise.HandshakeIK, Prologue: []byte("hearth-control"), StaticKeypair: identity.pair,
	})
	if err != nil {
		return nil, PublicKey{}, Greeting{}, err
	}
	hello, err := messages.ReadMessage()
	if err != nil {
		return nil, PublicKey{}, Greeting{}, err
	}
	payload, _, _, err := state.ReadMessage(nil, hello)
	if err != nil {
		return nil, PublicKey{}, Greeting{}, err
	}
	key := PublicKey(state.PeerStatic())
	greeting, err := decodeGreeting(payload)
	if err != nil {
		return nil, key, greeting, err
	}
	own := Greeting{Protocol: Protocol}
	switch {
	case !known(key):
		own.Refused = RefusedUnknown // A stranger need not know more.
	case greeting.Protocol != Protocol:
		own.Refused = RefusedVersion
	default:
		own.Name, own.Addresses = allowed.Name, allowed.Addresses
	}
	answer, receive, send, err := state.WriteMessage(nil, encodeGreeting(own))
	if err != nil {
		return nil, key, greeting, err
	}
	if err := messages.WriteMessage(answer); err != nil {
		return nil, key, greeting, err
	}
	if own.Refused != "" {
		return nil, key, greeting, &RefusedError{own.Refused, greeting.Protocol}
	}
	return newConn(messages, send, receive), key, greeting, nil
}

// Conn is the encrypted stream between two devices. Somebody in between can end
// it, but not read, change, repeat or reorder what goes over it.
type Conn struct {
	messages Messages

	writeMu sync.Mutex
	send    *noise.CipherState

	readMu  sync.Mutex
	receive *noise.CipherState
	rest    []byte
}

func newConn(messages Messages, send, receive *noise.CipherState) *Conn {
	return &Conn{messages: messages, send: send, receive: receive}
}

// Write sends p in as many messages as it needs.
func (c *Conn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	written := 0
	for len(p) > 0 {
		part := p[:min(len(p), maxMessage-tagSize)]
		sealed, err := c.send.Encrypt(make([]byte, 0, len(part)+tagSize), nil, part)
		if err != nil {
			return written, err
		}
		if err := c.messages.WriteMessage(sealed); err != nil {
			return written, err
		}
		written += len(part)
		p = p[len(part):]
	}
	return written, nil
}

func (c *Conn) Read(p []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	for len(c.rest) == 0 {
		sealed, err := c.messages.ReadMessage()
		if err != nil {
			return 0, err
		}
		if c.rest, err = c.receive.Decrypt(sealed[:0], nil, sealed); err != nil {
			_ = c.messages.Close()
			return 0, fmt.Errorf("the connection was tampered with: %w", err)
		}
	}
	n := copy(p, c.rest)
	c.rest = c.rest[n:]
	return n, nil
}

// Close ends the connection for both sides.
func (c *Conn) Close() error { return c.messages.Close() }

var _ io.ReadWriteCloser = (*Conn)(nil)
