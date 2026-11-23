package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// OpenSSHTransport owns all channels and transient credentials of one connection.
// helper must identify the packaged native hearth-ssh-askpass executable.
type OpenSSHTransport struct {
	mu                sync.Mutex
	target            SSHExecutionTarget
	config            c.SSHResolvedConfig
	trustPath, helper string
	override          []string
	ask               func(context.Context, SSHQuestion) (string, error)
	secrets           openSSHSecrets
	closed            bool
	children          map[*OpenSSHChannel]bool
	listeners         map[uint64]func()
	nextListener      uint64
}

func NewOpenSSHTransport(target SSHExecutionTarget, config c.SSHResolvedConfig, trustPath, helper string, ask func(context.Context, SSHQuestion) (string, error), override []string) (*OpenSSHTransport, error) {
	if helper == "" || ask == nil {
		return nil, errors.New("OpenSSH requires a native askpass executable and authentication owner")
	}
	config.UserKnownHostsFiles = append([]string(nil), config.UserKnownHostsFiles...)
	if override != nil {
		override = append([]string{}, override...)
	}
	return &OpenSSHTransport{target: target, config: config, trustPath: trustPath, helper: helper, ask: ask, override: override, children: map[*OpenSSHChannel]bool{}, listeners: map[uint64]func(){}}, nil
}
func (t *OpenSSHTransport) Kind() string { return "openssh" }

// Update only the matching destination. An imported alias can change while a channel is live.
func (t *OpenSSHTransport) updateManagedIdentity(resolve func(c.SSHTarget, c.SSHResolvedConfig) string) {
	t.mu.Lock()
	t.target.ManagedIdentityFile = resolve(t.target.Target, t.config)
	t.mu.Unlock()
}
func (t *OpenSSHTransport) Exec(command string) (SSHChannel, error) {
	return t.launch(command, nil)
}
func (t *OpenSSHTransport) Forward(host string, port int) (SSHChannel, error) {
	args, err := OpenSSHForwardArgs(host, port)
	if err != nil {
		return nil, err
	}
	return t.launch("", args)
}
func (t *OpenSSHTransport) OnClose(listener func()) func() {
	t.mu.Lock()
	t.nextListener++
	id := t.nextListener
	t.listeners[id] = listener
	t.mu.Unlock()
	return func() { t.mu.Lock(); delete(t.listeners, id); t.mu.Unlock() }
}
func (t *OpenSSHTransport) Close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	channels := make([]*OpenSSHChannel, 0, len(t.children))
	for ch := range t.children {
		channels = append(channels, ch)
	}
	listeners := t.listeners
	t.listeners = map[uint64]func(){}
	t.mu.Unlock()
	t.secrets.close()
	for _, ch := range channels {
		_ = ch.Close()
	}
	for _, listener := range listeners {
		listener()
	}
}

type sshDiagnosticTail struct {
	mu   sync.Mutex
	text string
}

func sshUTF16Tail(text string, limit int) string {
	units := utf16.Encode([]rune(text))
	if len(units) > limit {
		units = units[len(units)-limit:]
	}
	return string(utf16.Decode(units))
}
func (s *sshDiagnosticTail) Write(data []byte) (int, error) {
	s.mu.Lock()
	s.text = sshUTF16Tail(s.text+strings.ToValidUTF8(string(data), "�"), 16*1024)
	s.mu.Unlock()
	return len(data), nil
}
func (s *sshDiagnosticTail) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.text }

var sshDiagnosticANSI = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

// OpenSSHChannel preserves the distinction between stdout EOF and successful
// process exit. CloseWrite sends stdin EOF while allowing remaining output.
type OpenSSHChannel struct {
	command   *exec.Cmd
	stdin     io.WriteCloser
	stdout    *os.File
	server    *SSHAskpassServer
	done      chan struct{}
	err       error // Published by closing done.
	closeOnce sync.Once
}

func (ch *OpenSSHChannel) Read(p []byte) (int, error) {
	n, err := ch.stdout.Read(p)
	if err == io.EOF {
		_ = ch.stdout.Close()
		<-ch.done
		if ch.err != nil {
			return n, ch.err
		}
	}
	if err != nil {
		select {
		case <-ch.done:
			if ch.err != nil {
				return n, ch.err
			}
		default:
		}
	}
	return n, err
}
func (ch *OpenSSHChannel) Write(p []byte) (int, error) {
	n, err := ch.stdin.Write(p)
	if err != nil {
		_ = ch.Close()
	}
	return n, err
}
func (ch *OpenSSHChannel) CloseWrite() error { return ch.stdin.Close() }
func (ch *OpenSSHChannel) Wait() error       { <-ch.done; return ch.err }
func (ch *OpenSSHChannel) Close() error {
	ch.closeOnce.Do(func() {
		_ = ch.stdin.Close()
		_ = ch.stdout.Close()
		ch.server.Close()
		if runtime.GOOS == "windows" {
			_ = ch.command.Process.Kill()
		} else {
			_ = ch.command.Process.Signal(syscall.SIGTERM)
		}
	})
	return nil
}
func (t *OpenSSHTransport) launch(remote string, forwarding []string) (*OpenSSHChannel, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, sshPromptError("SSH_CONNECTION_LOST", "SSH is disconnected.")
	}
	executable := FindSystemSSH()
	if executable == "" {
		return nil, sshPromptError("SSH_CLIENT_UNAVAILABLE", "System OpenSSH client is unavailable.")
	}
	diagnostic := &sshDiagnosticTail{}
	server, err := StartSSHAskpassServer(t.secrets.childPrompt(t.ask), diagnostic.String)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(executable, OpenSSHLaunchArgs(t.target, t.config, t.trustPath, remote, forwarding, t.override)...)
	configureSSHCommand(cmd)
	display := os.Getenv("DISPLAY")
	if display == "" {
		display = ":0"
	}
	cmd.Env = append(os.Environ(), "SSH_ASKPASS="+t.helper, "SSH_ASKPASS_REQUIRE=force", "DISPLAY="+display, "HEARTH_ASKPASS_PORT="+server.Port(), "HEARTH_ASKPASS_TOKEN="+server.Token())
	stdin, err := cmd.StdinPipe()
	if err != nil {
		server.Close()
		return nil, err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		server.Close()
		return nil, err
	}
	cmd.Stdout = writer
	cmd.Stderr = diagnostic
	if err = cmd.Start(); err != nil {
		_ = reader.Close()
		_ = writer.Close()
		_ = stdin.Close()
		server.Close()
		return nil, err
	}
	_ = writer.Close()
	ch := &OpenSSHChannel{command: cmd, stdin: stdin, stdout: reader, server: server, done: make(chan struct{})}
	t.children[ch] = true
	go func() {
		exitErr := cmd.Wait()
		authErr := server.AuthenticationError()
		server.Close()
		_ = stdin.Close()
		t.secrets.childExited(exitErr == nil)
		if exitErr != nil {
			if authErr != nil {
				ch.err = authErr
			} else {
				message := "OpenSSH connection failed."
				if t.override != nil {
					detail := strings.TrimSpace(sshUTF16Tail(sshDiagnosticANSI.ReplaceAllString(diagnostic.String(), ""), 2048))
					if detail == "" {
						detail = "Connection or remote command failed."
					}
					code := "null"
					if cmd.ProcessState.ExitCode() >= 0 {
						code = fmt.Sprint(cmd.ProcessState.ExitCode())
					}
					message = "OpenSSH exited with code " + code + ": " + detail
				}
				ch.err = sshPromptError("SSH_CONNECTION_FAILED", message)
			}
		}
		t.mu.Lock()
		delete(t.children, ch)
		t.mu.Unlock()
		close(ch.done)
		if ch.err != nil {
			_ = ch.stdout.Close()
		}
	}()
	return ch, nil
}
