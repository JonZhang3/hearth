package runtime

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
)

var sshAskpassHostQuestion = regexp.MustCompile(`(?i)continue connecting[^\r\n\x{2028}\x{2029}]*yes/no`)
var sshAskpassFingerprint = regexp.MustCompile(`SHA256:[A-Za-z0-9+/]+`)

var sshFingerprintLine = regexp.MustCompile(`(?m)^([A-Za-z0-9@._+-]+) key fingerprint is:? (SHA256:[A-Za-z0-9+/]+)\.?\r?$`)

func ParseSSHAskpassRequest(input []byte, token, stderr string) (SSHQuestion, error) {
	end := bytes.IndexByte(input, 0)
	if end < 0 || len(input) > 64*1024 {
		return SSHQuestion{}, errors.New("Invalid SSH authentication request.")
	}
	text := strings.ToValidUTF8(string(input[:end]), "�")
	first := strings.IndexByte(text, '\n')
	if first < 0 {
		return SSHQuestion{}, errors.New("Invalid SSH authentication request.")
	}
	second := strings.IndexByte(text[first+1:], '\n')
	if second < 0 {
		return SSHQuestion{}, errors.New("Invalid SSH authentication request.")
	}
	second += first + 1
	if text[:first] != token {
		return SSHQuestion{}, errors.New("Invalid SSH authentication request.")
	}
	hint, prompt := text[first+1:second], text[second+1:]
	if len(utf16.Encode([]rune(prompt))) > 8192 {
		return SSHQuestion{}, errors.New("Invalid SSH authentication request.")
	}
	question := SSHQuestion{Kind: "challenge", Message: prompt}
	if hint == "confirm" || sshAskpassHostQuestion.MatchString(prompt) {
		fingerprint := sshAskpassFingerprint.FindString(prompt + "\n" + stderr)
		if fingerprint == "" {
			return SSHQuestion{}, errors.New("OpenSSH did not provide a host fingerprint.")
		}
		question.Kind = "host-key"
		question.Fingerprint = &fingerprint
		if parts := sshFingerprintLine.FindStringSubmatch(prompt); len(parts) == 3 && parts[2] == fingerprint {
			question.Algorithm = &parts[1]
		}
	} else if strings.Contains(strings.ToLower(prompt), "passphrase") {
		question.Kind = "passphrase"
	} else if strings.Contains(strings.ToLower(prompt), "password") {
		question.Kind = "password"
	}
	return question, nil
}

// SSHAskpassServer is one OpenSSH child's loopback-only authentication bridge.
// The random token belongs only in that child's environment; credentials are
// passed over the socket and are never written to helper files or logs.
type SSHAskpassServer struct {
	listener  net.Listener
	ctx       context.Context
	cancel    context.CancelFunc
	token     string
	ask       func(context.Context, SSHQuestion) (string, error)
	stderr    func() string
	mu        sync.Mutex
	sockets   map[net.Conn]bool
	lastError error
	closed    bool
	done      chan struct{}
}

func StartSSHAskpassServer(ask func(context.Context, SSHQuestion) (string, error), stderr func() string) (*SSHAskpassServer, error) {
	if ask == nil || stderr == nil {
		return nil, errors.New("SSH askpass requires authentication and diagnostic owners")
	}
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	server := &SSHAskpassServer{listener: listener, ctx: ctx, cancel: cancel, token: hex.EncodeToString(token), ask: ask, stderr: stderr, sockets: map[net.Conn]bool{}, done: make(chan struct{})}
	go server.accept()
	return server, nil
}
func (s *SSHAskpassServer) Port() string  { return strconv.Itoa(s.listener.Addr().(*net.TCPAddr).Port) }
func (s *SSHAskpassServer) Token() string { return s.token }

// A nil server belongs to a multiplexed channel that never authenticates.
func (s *SSHAskpassServer) AuthenticationError() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastError
}
func (s *SSHAskpassServer) accept() {
	defer close(s.done)
	for {
		socket, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = socket.Close()
			return
		}
		s.sockets[socket] = true
		s.mu.Unlock()
		go s.handle(socket)
	}
}
func (s *SSHAskpassServer) handle(socket net.Conn) {
	defer func() { _ = socket.Close(); s.mu.Lock(); delete(s.sockets, socket); s.mu.Unlock() }()
	input := []byte{}
	buffer := make([]byte, 4096)
	for {
		if err := socket.SetDeadline(time.Now().Add(180 * time.Second)); err != nil {
			return
		}
		n, err := socket.Read(buffer)
		input = append(input, buffer[:n]...)
		if len(input) > 64*1024 {
			return
		}
		if bytes.IndexByte(input, 0) >= 0 {
			break
		}
		if err != nil {
			return
		}
	}
	question, err := ParseSSHAskpassRequest(input, s.token, s.stderr())
	var value string
	if err == nil {
		value, err = s.ask(s.ctx, question)
	}
	if err != nil {
		s.mu.Lock()
		s.lastError = err
		s.mu.Unlock()
		_, _ = io.WriteString(socket, "error\n")
		return
	}
	_, _ = io.WriteString(socket, "ok\n"+value+"\n")
}

// Close releases the listener and every accepted socket, including partial or
// stalled requests. The transport separately closes its authentication scope.
func (s *SSHAskpassServer) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.cancel()
	_ = s.listener.Close()
	for socket := range s.sockets {
		_ = socket.Close()
	}
	s.mu.Unlock()
	<-s.done
}

// RunSSHAskpassHelper implements the original helper's status/payload protocol
// in Go. The packaged helper invokes this directly, without Node or shell scripts.
func RunSSHAskpassHelper(ctx context.Context, port, token, hint, prompt string, output io.Writer) error {
	numeric, err := strconv.Atoi(port)
	if err != nil || numeric < 1 || numeric > 65535 {
		return errors.New("invalid askpass port")
	}
	connection, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp4", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		return err
	}
	defer func() { _ = connection.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = connection.Close() })
	defer stop()
	if err = connection.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	if _, err = fmt.Fprintf(connection, "%s\n%s\n%s\x00", token, hint, prompt); err != nil {
		return err
	}
	if err = connection.SetReadDeadline(time.Now().Add(180 * time.Second)); err != nil {
		return err
	}
	reader := bufio.NewReader(connection)
	status, err := reader.ReadString('\n')
	if err != nil {
		return err
	}
	if status != "ok\n" {
		return errors.New("SSH authentication failed")
	}
	_, err = io.Copy(output, reader)
	return err
}
