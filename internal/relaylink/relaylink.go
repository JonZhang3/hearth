// Package relaylink is what a relay and the computers that use it say to each
// other. The relay only joins connections: what goes over them is encrypted
// between the computers, see internal/devicelink, which a relay never imports.
package relaylink

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// The addresses of a relay. All but ComputerPath open a WebSocket.
const (
	// HostPath is where a computer that others may control waits for them. It
	// proves who it is with a token, see Address.
	HostPath = "/v1/host"
	// AcceptPath, with the ID of a Connection, is where it takes one of them.
	AcceptPath = "/v1/accept/"
	// ConnectPath, with the address of a computer, connects to it.
	ConnectPath = "/v1/connect/"
	// PairPath, with a room, connects to the computer that opened the room.
	PairPath = "/v1/pair/"
	// ComputerPath, with the address of a computer, tells whether it is online:
	// 204 if it is, otherwise 404.
	ComputerPath = "/v1/computers/"
)

// MaxMessage bounds one message on a joined connection.
const MaxMessage = 64 << 10

// Kinds of a Message.
const (
	// KindReady is the first message of a relay to a waiting computer.
	KindReady = "ready"
	// KindConnection tells it that another device wants to connect.
	KindConnection = "connection"
	// KindRoom asks the relay to open Room for one device that knows its name, or
	// with an empty Room to close the open one. The relay answers with the same.
	KindRoom = "room"
)

// Message goes between a relay and a computer that waits at HostPath.
type Message struct {
	Kind string `json:"kind"`
	// MaxFileBytes is the largest transfer of files that the relay allows. Zero
	// sets no limit. The computers keep to it, as the relay cannot look inside.
	MaxFileBytes int64 `json:"maxFileBytes,omitempty"`
	// ID names a connection to take at AcceptPath.
	ID string `json:"id,omitempty"`
	// Pairing tells that the device came through the open room.
	Pairing bool   `json:"pairing,omitempty"`
	Room    string `json:"room,omitempty"`
	// Error tells why a room was not opened.
	Error string `json:"error,omitempty"`
}

// Address is how other devices reach the computer that holds token. Knowing it
// is not enough to answer in the place of that computer.
func Address(token string) string {
	sum := sha256.Sum256([]byte("hearth-address:" + token))
	return hex.EncodeToString(sum[:])
}

// ErrOffline tells that nobody waits at an address or in a room.
var ErrOffline = errors.New("the computer is not connected to the relay")

// dialTimeout bounds opening a connection to a relay.
const dialTimeout = 20 * time.Second

// ParseRelay checks the address of a relay, such as https://relay.example.com.
// Without encryption it accepts only this computer.
func ParseRelay(address string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSuffix(address, "/"))
	if err != nil {
		return nil, err
	}
	local := parsed.Hostname() == "127.0.0.1" || parsed.Hostname() == "localhost" || parsed.Hostname() == "::1"
	secure := parsed.Scheme == "https" || parsed.Scheme == "http" && local
	if !secure || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, fmt.Errorf("%q is not the address of a relay, such as https://relay.example.com", address)
	}
	return parsed, nil
}

// Dial opens a WebSocket at path of a relay. token is only for HostPath.
func Dial(ctx context.Context, relay, path, token string) (*websocket.Conn, error) {
	base, err := ParseRelay(relay)
	if err != nil {
		return nil, err
	}
	header := http.Header{}
	if token != "" {
		header.Set("Authorization", "Bearer "+token)
	}
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	connection, response, err := websocket.Dial(ctx, base.String()+path, &websocket.DialOptions{HTTPHeader: header, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		if response != nil && response.StatusCode == http.StatusNotFound {
			return nil, ErrOffline
		}
		return nil, err
	}
	connection.SetReadLimit(MaxMessage)
	return connection, nil
}

// Online asks a relay whether the computer at address waits there.
func Online(ctx context.Context, relay, address string) (bool, error) {
	base, err := ParseRelay(relay)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String()+ComputerPath+address, nil)
	if err != nil {
		return false, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return false, err
	}
	_ = response.Body.Close()
	switch response.StatusCode {
	case http.StatusNoContent:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	}
	return false, fmt.Errorf("the relay answered %s", response.Status)
}

// Send and Receive carry the messages of a waiting computer.
func Send(ctx context.Context, connection *websocket.Conn, message Message) error {
	return wsjson.Write(ctx, connection, message)
}

// Receive reads the next message.
func Receive(ctx context.Context, connection *websocket.Conn) (Message, error) {
	var message Message
	err := wsjson.Read(ctx, connection, &message)
	return message, err
}
