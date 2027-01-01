// Package runtimesocket is the private channel between a Runtime and the
// programs of the same user on the same computer. It is a Unix socket on every
// system, so nothing listens on the network and web pages cannot reach it.
package runtimesocket

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Protocol changes when programs of different versions can no longer talk to
// each other over the socket.
const Protocol = 1

// Channels of one connection. A desktop opens one of each.
const (
	ChannelRequests = "requests" // Requests, responses and events.
	ChannelHost     = "host"     // The Runtime asks for the secret key and to open the browser.
	ChannelBrowser  = "browser"  // The Runtime uses the built-in browser.
	ChannelRemote   = "remote"   // Another computer uses this Runtime, through SSH.
)

// Services tell how a Runtime without a desktop of its own was started.
const (
	// ServiceSSH was started by another computer over SSH, which may replace it
	// with its own version while it has nothing to do.
	ServiceSSH = "ssh"
	// ServiceSystem was started by the system or the user, who alone end it.
	ServiceSystem = "system"
)

// Roles of a requests channel.
const (
	// RoleDesktop presents Chats and answers questions. A Runtime has one.
	RoleDesktop = "desktop"
	// RoleStatus shows that the Runtime runs while no desktop does. The
	// Runtime closes it once a desktop shows its window.
	RoleStatus = "status"
	// RoleCommand is a short-lived command that keeps nothing running.
	RoleCommand = "command"
)

const (
	// maxPath is the longest socket path all systems accept, without the
	// terminating zero. macOS has the lowest limit.
	maxPath          = 103
	maxGreeting      = 1 << 20
	handshakeTimeout = 10 * time.Second
)

// Hello opens a connection.
type Hello struct {
	Protocol int    `json:"protocol"`
	Channel  string `json:"channel"`
	Role     string `json:"role,omitempty"`
	// Desktop ties the channels of one desktop together.
	Desktop string `json:"desktop,omitempty"`
	PID     int    `json:"pid,omitempty"`
	// Agent is the socket of the SSH agent that a remote channel offers.
	Agent string `json:"agent,omitempty"`
	// Environment holds the variables that go out of date in a Runtime that
	// runs for days. See SessionEnvironment.
	Environment map[string]string `json:"environment,omitempty"`
}

// Welcome answers a Hello, with an Error if the Runtime refuses it.
type Welcome struct {
	Protocol int             `json:"protocol"`
	PID      int             `json:"pid"`
	Build    string          `json:"build"`
	Service  string          `json:"service,omitempty"`
	Error    *c.RuntimeError `json:"error,omitempty"`
}

// Path returns where the Runtime of a data directory listens. A directory with
// a path too long for a socket gets one in the user's home instead.
func Path(root string) (string, error) {
	if !filepath.IsAbs(root) {
		return "", errors.New("data root must be absolute")
	}
	// The same directory reached by a link has the same socket.
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	if path := filepath.Join(root, "run", "runtime.sock"); len(path) <= maxPath {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(root))
	path := filepath.Join(home, ".hearth", "run", hex.EncodeToString(hash[:8])+".sock")
	if len(path) > maxPath {
		return "", fmt.Errorf("the path of the data directory is too long for a socket: %s", root)
	}
	return path, nil
}

// Listen opens the socket of root. The caller must hold the ownership lock of
// root: a socket file found there is then left over from a Runtime that ended.
func Listen(root string) (net.Listener, error) {
	path, err := Path(root)
	if err != nil {
		return nil, err
	}
	// Only this user may enter the directory, which holds nothing else. That
	// protects the socket also before its own permissions are set.
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	if err := os.Chmod(directory, 0700); err != nil {
		return nil, err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		_ = listener.Close()
		return nil, err
	}
	return listener, nil
}

// Accept reads the greeting of a new connection. The caller answers it with
// Answer.
func Accept(connection net.Conn) (net.Conn, Hello, error) {
	var hello Hello
	reader, err := readGreeting(connection, &hello)
	return &bufferedConn{connection, reader}, hello, err
}

// Answer completes the greeting. It closes a refused connection.
func Answer(connection net.Conn, welcome Welcome) error {
	welcome.Protocol = Protocol
	_ = connection.SetWriteDeadline(time.Now().Add(handshakeTimeout))
	err := json.NewEncoder(connection).Encode(welcome)
	_ = connection.SetWriteDeadline(time.Time{})
	if err != nil || welcome.Error != nil {
		_ = connection.Close()
	}
	return err
}

// Dial connects to the Runtime of root. NotRunning tells whether an error
// means that there is none.
func Dial(ctx context.Context, root string, hello Hello) (net.Conn, Welcome, error) {
	path, err := Path(root)
	if err != nil {
		return nil, Welcome{}, err
	}
	var dialer net.Dialer
	connection, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, Welcome{}, &notRunningError{err}
	}
	stop := context.AfterFunc(ctx, func() { _ = connection.Close() })
	defer stop()
	hello.Protocol = Protocol
	_ = connection.SetWriteDeadline(time.Now().Add(handshakeTimeout))
	if err := json.NewEncoder(connection).Encode(hello); err != nil {
		_ = connection.Close()
		return nil, Welcome{}, &notRunningError{err}
	}
	_ = connection.SetWriteDeadline(time.Time{})
	var welcome Welcome
	reader, err := readGreeting(connection, &welcome)
	if errors.Is(err, io.EOF) {
		// The Runtime ended between accepting and answering.
		err = &notRunningError{err}
	}
	if err == nil && welcome.Error != nil {
		err = welcome.Error
	}
	if err != nil {
		_ = connection.Close()
		return nil, welcome, err
	}
	return &bufferedConn{connection, reader}, welcome, nil
}

type notRunningError struct{ cause error }

func (e *notRunningError) Error() string { return "no Runtime is listening: " + e.cause.Error() }
func (e *notRunningError) Unwrap() error { return e.cause }

// NotRunning reports whether Dial failed because no Runtime listens.
func NotRunning(err error) bool {
	var target *notRunningError
	return errors.As(err, &target)
}

// readGreeting decodes the first line and returns a reader of what follows it.
func readGreeting(connection net.Conn, value any) (*bufio.Reader, error) {
	_ = connection.SetReadDeadline(time.Now().Add(handshakeTimeout))
	defer func() { _ = connection.SetReadDeadline(time.Time{}) }()
	reader := bufio.NewReader(connection)
	var line []byte
	for {
		part, err := reader.ReadSlice('\n')
		line = append(line, part...)
		if len(line) > maxGreeting {
			return reader, errors.New("the greeting is too long")
		}
		if err == nil {
			return reader, json.Unmarshal(line, value)
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return reader, err
		}
	}
}

// bufferedConn keeps bytes that arrived together with the greeting.
type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) { return b.reader.Read(p) }

// CloseWrite ends the output and still reads what the other side sends.
func (b *bufferedConn) CloseWrite() error {
	if half, ok := b.Conn.(interface{ CloseWrite() error }); ok {
		return half.CloseWrite()
	}
	return b.Close()
}

// Build identifies the program at path, so a desktop notices that the Runtime
// it finds was started from an older one.
func Build(path, version string) string {
	info, err := os.Stat(path)
	if err != nil {
		return version
	}
	return fmt.Sprintf("%s %d %d", version, info.Size(), info.ModTime().UnixNano())
}

// LogLimit is the size at which the Runtime's log starts anew.
const LogLimit = 5 << 20

// LogPath returns the file the Runtime of root writes its log to.
func LogPath(root string) string { return filepath.Join(root, "logs", "runtime.log") }
