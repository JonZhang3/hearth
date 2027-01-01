package devicelink

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/flynn/noise"
)

// Pairing makes two devices know each other's keys. A short code brings them
// together at the relay. It is no secret from the relay, which could therefore
// put itself between them, so both devices then show a number that a person
// compares. Each device commits to its part of the number before it sees the
// part of the other one: somebody in between has a single chance in a million,
// and cannot try numbers out.

// codeLetters leaves out letters and digits that look alike.
const codeLetters = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

// CodeLength is the number of characters of a pairing code.
const CodeLength = 8

// NewCode makes a pairing code.
func NewCode() string {
	random := make([]byte, CodeLength)
	_, _ = rand.Read(random) // It never fails.
	for i, value := range random {
		random[i] = codeLetters[int(value)%len(codeLetters)]
	}
	return string(random)
}

// ParseCode reads a code as a person types or pastes it.
func ParseCode(text string) (string, error) {
	code := strings.ToUpper(strings.NewReplacer("-", "", " ", "", "\t", "", "\n", "", "\r", "").Replace(text))
	if len(code) != CodeLength || strings.Trim(code, codeLetters) != "" {
		return "", errors.New("a pairing code has eight letters and digits")
	}
	return code, nil
}

// Room names the room of the relay in which the devices with code meet.
func Room(code string) string {
	sum := sha256.Sum256([]byte("hearth-room:" + code))
	return hex.EncodeToString(sum[:16])
}

// Computer is what a device needs to connect to a computer it was paired with.
type Computer struct {
	Relay   string `json:"relay"`
	Address string `json:"address"`
	// Addresses are where it is in its own network, with the port.
	Addresses []string `json:"addresses,omitempty"`
}

// Pairing is a pairing in progress. Number is to be the same on both devices.
type Pairing struct {
	Key    PublicKey
	Name   string
	Kind   string // See Greeting.Kind.
	Number string

	connection *Conn
}

// verdict is what the controlled computer answers after its user decided.
type verdict struct {
	Allowed  bool     `json:"allowed"`
	Computer Computer `json:"computer"`
}

// Pair starts a pairing on either device. own is its name and kind. controlled
// tells whether this is the computer that the other one is to control. It closes
// messages if that fails.
func Pair(messages Messages, identity *Identity, code string, own Greeting, controlled bool) (*Pairing, error) {
	pairing, err := pair(messages, identity, code, own, controlled)
	if err != nil {
		_ = messages.Close()
	}
	return pairing, err
}

func pair(messages Messages, identity *Identity, code string, own Greeting, controlled bool) (*Pairing, error) {
	state, err := noise.NewHandshakeState(noise.Config{
		CipherSuite: suite, Pattern: noise.HandshakeXX, Initiator: !controlled, Prologue: []byte("hearth-pair:" + code), StaticKeypair: identity.pair,
	})
	if err != nil {
		return nil, err
	}
	var send, receive *noise.CipherState
	// XX has three messages, the first from the controlling device.
	for step := range 3 {
		if (step%2 == 0) == controlled {
			raw, err := messages.ReadMessage()
			if err != nil {
				return nil, err
			}
			_, first, second, err := state.ReadMessage(nil, raw)
			if err != nil {
				return nil, err
			}
			send, receive = second, first
		} else {
			raw, first, second, err := state.WriteMessage(nil, nil)
			if err != nil {
				return nil, err
			}
			if err := messages.WriteMessage(raw); err != nil {
				return nil, err
			}
			send, receive = first, second
		}
	}
	connection := newConn(messages, send, receive)
	number, err := compareNumber(connection, state.ChannelBinding(), controlled)
	if err != nil {
		return nil, err
	}
	if err := sendJSON(connection, Greeting{Protocol: Protocol, Name: own.Name, Kind: own.Kind}); err != nil {
		return nil, err
	}
	var greeting Greeting
	if err := receiveJSON(connection, &greeting); err != nil {
		return nil, err
	}
	if greeting.Protocol != Protocol {
		return nil, &RefusedError{RefusedVersion, greeting.Protocol}
	}
	return &Pairing{Key: PublicKey(state.PeerStatic()), Name: CleanName(greeting.Name), Kind: greeting.Kind, Number: number, connection: connection}, nil
}

// compareNumber agrees on the number that both devices show.
func compareNumber(connection *Conn, binding []byte, controlled bool) (string, error) {
	own := make([]byte, 32)
	_, _ = rand.Read(own) // It never fails.
	var first, second []byte
	if controlled {
		commitment, err := receiveBlock(connection)
		if err != nil {
			return "", err
		}
		if _, err := connection.Write(own); err != nil {
			return "", err
		}
		other, err := receiveBlock(connection)
		if err != nil {
			return "", err
		}
		if sum := sha256.Sum256(other); subtle.ConstantTimeCompare(sum[:], commitment) != 1 {
			return "", errors.New("the other device changed its part of the number")
		}
		first, second = other, own
	} else {
		commitment := sha256.Sum256(own)
		if _, err := connection.Write(commitment[:]); err != nil {
			return "", err
		}
		other, err := receiveBlock(connection)
		if err != nil {
			return "", err
		}
		if _, err := connection.Write(own); err != nil {
			return "", err
		}
		first, second = own, other
	}
	hash := sha256.New()
	for _, part := range [][]byte{[]byte("hearth-number"), binding, first, second} {
		_, _ = hash.Write(part)
	}
	return fmt.Sprintf("%06d", binary.BigEndian.Uint64(hash.Sum(nil))%1_000_000), nil
}

// receiveBlock reads one value of the comparison.
func receiveBlock(connection *Conn) ([]byte, error) {
	block := make([]byte, 32)
	for read := 0; read < len(block); {
		n, err := connection.Read(block[read:])
		if err != nil {
			return nil, err
		}
		read += n
	}
	return block, nil
}

func sendJSON(connection *Conn, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = connection.Write(raw)
	return err
}

// receiveJSON reads one value that sendJSON sent, which fits in one message.
func receiveJSON(connection *Conn, value any) error {
	buffer := make([]byte, 16<<10)
	n, err := connection.Read(buffer)
	if err != nil {
		return err
	}
	return json.Unmarshal(buffer[:n], value)
}

// Answer tells the other device what the user of the controlled computer
// decided, and where it finds this computer from now on. Save the device before
// allowing it.
func (p *Pairing) Answer(allowed bool, computer Computer) error {
	if !allowed {
		computer = Computer{}
	}
	return sendJSON(p.connection, verdict{allowed, computer})
}

// Wait returns what Answer sent.
func (p *Pairing) Wait() (Computer, bool, error) {
	var answer verdict
	err := receiveJSON(p.connection, &answer)
	return answer.Computer, answer.Allowed, err
}

// Close ends the pairing.
func (p *Pairing) Close() { _ = p.connection.Close() }
