package runtime

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
	"time"
)

// RemoteChannelsMode runs the relay as the far end of remoteChannels.
const RemoteChannelsMode = "--channels"

// Remote channels carry the commands and port forwards of a connection over one
// SSH session, for a client that would sign in again for each: every channel is
// one HTTP/2 request on the session's input and output.
const (
	remoteCommandHeader = "Hearth-Command"
	remoteAddressHeader = "Hearth-Address"
	remoteExitTrailer   = "Hearth-Exit"
)

// A side that stops reading a channel holds up what is sent there, but no other
// channel: the connection has room for the unread data of all of them.
const (
	remoteChannelLimit  = 1024
	remoteChannelBuffer = 1 << 20
)

func remoteChannelFlow() *http.HTTP2Config {
	return &http.HTTP2Config{
		MaxConcurrentStreams: remoteChannelLimit, MaxReceiveBufferPerStream: remoteChannelBuffer,
		MaxReceiveBufferPerConnection: remoteChannelLimit * remoteChannelBuffer,
	}
}

func unencryptedHTTP2() *http.Protocols {
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	return protocols
}

// ServeRemoteChannels runs on the host until the session ends.
func ServeRemoteChannels(session io.ReadWriteCloser) error {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /exec", serveRemoteExec)
	mux.HandleFunc("POST /forward", serveRemoteForward)
	return serveChannels(session, mux, remoteChannelFlow())
}

// serveChannels answers the channels of one session until it ends.
func serveChannels(session io.ReadWriteCloser, handler http.Handler, flow *http.HTTP2Config) error {
	listener := &remoteSessionListener{conn: newSessionConn(session)}
	server := &http.Server{Handler: handler, Protocols: unencryptedHTTP2(), ErrorLog: log.New(io.Discard, "", 0), HTTP2: flow}
	err := server.Serve(listener)
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

// StandardStreams is the SSH session a process on the host was started for.
type StandardStreams struct{}

func (StandardStreams) Read(p []byte) (int, error)  { return os.Stdin.Read(p) }
func (StandardStreams) Write(p []byte) (int, error) { return os.Stdout.Write(p) }
func (StandardStreams) Close() error                { return errors.Join(os.Stdin.Close(), os.Stdout.Close()) }

// serveRemoteExec runs a command as the host's SSH service would. Its error
// output has no reader.
func serveRemoteExec(w http.ResponseWriter, r *http.Request) {
	command, err := base64.StdEncoding.DecodeString(r.Header.Get(remoteCommandHeader))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	cmd := hostShellCommand(string(command))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	stdout, output, err := os.Pipe()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	cmd.Stdout = output
	err = cmd.Start()
	_ = output.Close()
	if err != nil {
		_ = stdout.Close()
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	stop := context.AfterFunc(r.Context(), func() { _ = stdin.Close(); _ = stdout.Close() })
	defer stop()
	go func() { _, _ = io.Copy(stdin, r.Body); _ = stdin.Close() }()
	w.Header().Set("Trailer", remoteExitTrailer)
	sendRemoteStream(w, stdout)
	_ = stdout.Close()
	_ = cmd.Wait()
	w.Header().Set(remoteExitTrailer, strconv.Itoa(cmd.ProcessState.ExitCode()))
}

func hostShellCommand(command string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		cmd := exec.Command("cmd.exe", "/c", command)
		configureSSHCommand(cmd)
		return cmd
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	return exec.Command(shell, "-c", command)
}

func serveRemoteForward(w http.ResponseWriter, r *http.Request) {
	conn, err := (&net.Dialer{Timeout: 30 * time.Second}).DialContext(r.Context(), "tcp", r.Header.Get(remoteAddressHeader))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(r.Context(), func() { _ = conn.Close() })
	defer stop()
	go func() { _, _ = io.Copy(conn, r.Body); _ = conn.(*net.TCPConn).CloseWrite() }()
	sendRemoteStream(w, conn)
}

// sendRemoteStream passes on each piece as it comes.
func sendRemoteStream(w http.ResponseWriter, from io.Reader) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	control := http.NewResponseController(w)
	buffer := make([]byte, 32<<10)
	for err := control.Flush(); err == nil; {
		var n int
		if n, err = from.Read(buffer); n > 0 {
			if _, writeErr := w.Write(buffer[:n]); writeErr != nil {
				return
			}
			if flushErr := control.Flush(); flushErr != nil {
				return
			}
		}
	}
}

// remoteChannels opens channels over a session that ServeRemoteChannels serves.
// Nothing replaces the session: a new one would sign in again.
type remoteChannels struct{ session *http.ClientConn }

func newRemoteChannels(ctx context.Context, session io.ReadWriteCloser) (*remoteChannels, error) {
	return newRemoteChannelsWith(ctx, session, remoteChannelFlow())
}

func newRemoteChannelsWith(ctx context.Context, session io.ReadWriteCloser, flow *http.HTTP2Config) (*remoteChannels, error) {
	transport := &http.Transport{
		Protocols: unencryptedHTTP2(), HTTP2: flow, DisableCompression: true,
		DialContext: func(context.Context, string, string) (net.Conn, error) { return newSessionConn(session), nil },
	}
	conn, err := transport.NewClientConn(ctx, "http", "host:80")
	if err != nil {
		return nil, err
	}
	return &remoteChannels{conn}, nil
}

func (r *remoteChannels) exec(command string) (SSHChannel, error) {
	return r.open("exec", remoteCommandHeader, base64.StdEncoding.EncodeToString([]byte(command)))
}
func (r *remoteChannels) forward(address string) (SSHChannel, error) {
	return r.open("forward", remoteAddressHeader, address)
}

// open does not wait for the host, which may have gone away: like a process that
// connects, the channel reports a failure once it is read.
func (r *remoteChannels) open(kind, header, value string) (SSHChannel, error) {
	body, input := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://host/"+kind, body)
	if err != nil {
		cancel()
		return nil, err
	}
	if header != "" {
		request.Header.Set(header, value)
	}
	ch := &remoteChannel{input: input, cancel: cancel, command: kind == "exec", opened: make(chan struct{})}
	go func() {
		defer close(ch.opened)
		response, err := r.session.RoundTrip(request)
		if err != nil {
			ch.err = sshPromptError("SSH_CONNECTION_LOST", "SSH is disconnected.")
		} else if response.StatusCode != http.StatusOK {
			reason, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
			ch.err = sshPromptError("SSH_CONNECTION_FAILED", "The SSH host refused the channel: "+string(reason))
		} else {
			ch.response = response
			return
		}
		cancel()
		_ = input.CloseWithError(ch.err)
	}()
	return ch, nil
}

type remoteChannel struct {
	input    *io.PipeWriter
	cancel   context.CancelFunc
	command  bool
	opened   chan struct{}
	response *http.Response // Published by closing opened, as is err.
	err      error
}

// Read tells the end of the output from a command that failed, as an SSH
// client's exit does.
func (ch *remoteChannel) Read(p []byte) (int, error) {
	<-ch.opened
	if ch.err != nil {
		return 0, ch.err
	}
	n, err := ch.response.Body.Read(p)
	if err == io.EOF && ch.command && ch.response.Trailer.Get(remoteExitTrailer) != "0" {
		return n, sshPromptError("SSH_CONNECTION_FAILED", "The command on the SSH host failed.")
	}
	return n, err
}
func (ch *remoteChannel) Write(p []byte) (int, error) { return ch.input.Write(p) }
func (ch *remoteChannel) CloseWrite() error           { return ch.input.Close() }

// Wait passes over output that nobody read.
func (ch *remoteChannel) Wait() error {
	_, err := io.Copy(io.Discard, struct{ io.Reader }{ch})
	return err
}
func (ch *remoteChannel) Close() error {
	ch.cancel()
	return ch.input.Close()
}

// sessionConn presents a session's input and output as a connection. The session
// has no deadlines: it ends when SSH finds the host gone.
type sessionConn struct {
	io.ReadWriteCloser
	once sync.Once
	done chan struct{}
}

func newSessionConn(session io.ReadWriteCloser) *sessionConn {
	return &sessionConn{ReadWriteCloser: session, done: make(chan struct{})}
}
func (s *sessionConn) Close() error {
	err := net.ErrClosed
	s.once.Do(func() { err = s.ReadWriteCloser.Close(); close(s.done) })
	return err
}
func (s *sessionConn) LocalAddr() net.Addr              { return &net.UnixAddr{Name: "ssh", Net: "unix"} }
func (s *sessionConn) RemoteAddr() net.Addr             { return s.LocalAddr() }
func (s *sessionConn) SetDeadline(time.Time) error      { return nil }
func (s *sessionConn) SetReadDeadline(time.Time) error  { return nil }
func (s *sessionConn) SetWriteDeadline(time.Time) error { return nil }

// remoteSessionListener accepts its one connection and reports the end of it.
type remoteSessionListener struct {
	conn     *sessionConn
	accepted bool
}

func (l *remoteSessionListener) Accept() (net.Conn, error) {
	if !l.accepted {
		l.accepted = true
		return l.conn, nil
	}
	<-l.conn.done
	return nil, net.ErrClosed
}
func (l *remoteSessionListener) Close() error   { return l.conn.Close() }
func (l *remoteSessionListener) Addr() net.Addr { return l.conn.LocalAddr() }
