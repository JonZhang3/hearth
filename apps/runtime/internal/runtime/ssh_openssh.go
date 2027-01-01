package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// OpenSSHTransport owns all channels and transient credentials of one connection.
// helper must identify the packaged native hearth-ssh-askpass executable.
//
// After Start, channels reuse one private ControlMaster, so a connection asks
// for credentials or one-time codes once. Losing the master closes the transport;
// channels never log in again on their own. Windows OpenSSH has no multiplexing,
// so there a session on the host carries the channels instead. Override
// transports must prove their own authentication and log in for each channel.
type OpenSSHTransport struct {
	mu                sync.Mutex
	target            SSHExecutionTarget
	config            c.SSHResolvedConfig
	trustPath, helper string
	override          []string
	ask               func(context.Context, SSHQuestion) (string, error)
	secrets           openSSHSecrets
	closed            bool
	master            *openSSHMaster
	unshared          bool            // This OpenSSH cannot share a sign-in by itself.
	channels          *remoteChannels // Carries every channel when unshared.
	forwarding        sync.Mutex      // Held while the master takes a new forward.
	forwards          map[string]string
	children          map[*OpenSSHChannel]bool
	listeners         map[uint64]func()
	nextListener      uint64
}

// openSSHMaster is the authenticated ControlMaster process and its private
// socket directory. Its askpass bridge lives as long as the process.
type openSSHMaster struct {
	dir, socket string
	command     *exec.Cmd
	server      *SSHAskpassServer
	release     func() // Ends the watch endWithRuntime keeps on the process.
	done        chan struct{}
	err         error // Published by closing done.
}

func NewOpenSSHTransport(target SSHExecutionTarget, config c.SSHResolvedConfig, trustPath, helper string, ask func(context.Context, SSHQuestion) (string, error), override []string) (*OpenSSHTransport, error) {
	if helper == "" || ask == nil {
		return nil, errors.New("OpenSSH requires a native askpass executable and authentication owner")
	}
	config.UserKnownHostsFiles = append([]string(nil), config.UserKnownHostsFiles...)
	if override != nil {
		override = append([]string{}, override...)
	}
	return &OpenSSHTransport{target: target, config: config, trustPath: trustPath, helper: helper, ask: ask, override: override, unshared: runtime.GOOS == "windows", forwards: map[string]string{}, children: map[*OpenSSHChannel]bool{}, listeners: map[uint64]func(){}}, nil
}
func (t *OpenSSHTransport) Kind() string { return "openssh" }

// Update only the matching destination. An imported alias can change while a channel is live.
func (t *OpenSSHTransport) updateManagedIdentity(resolve func(c.SSHTarget, c.SSHResolvedConfig) string) {
	t.mu.Lock()
	t.target.ManagedIdentityFile = resolve(t.target.Target, t.config)
	t.mu.Unlock()
}

// ForwardsAgent reports whether commands on the host may use this computer's
// SSH agent.
func (t *OpenSSHTransport) ForwardsAgent() bool {
	return t.override == nil && sshForwardsAgent(t.config)
}
func (t *OpenSSHTransport) Exec(command string) (SSHChannel, error) {
	if channels, err := t.sharedChannels(); err != nil {
		return nil, err
	} else if channels != nil {
		return channels.exec(command)
	}
	return t.launch(command, nil)
}

// sharedChannels returns the session that carries the channels, if one does.
func (t *OpenSSHTransport) sharedChannels() (*remoteChannels, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, sshPromptError("SSH_CONNECTION_LOST", "SSH is disconnected.")
	}
	return t.channels, nil
}
func (t *OpenSSHTransport) Forward(host string, port int) (SSHChannel, error) {
	args, err := OpenSSHForwardArgs(host, port)
	if err != nil {
		return nil, err
	}
	if channels, err := t.sharedChannels(); err != nil {
		return nil, err
	} else if channels != nil {
		return channels.forward(args[1])
	}
	if socket := t.forwardSocket(args[1]); socket != "" {
		conn, err := net.Dial("unix", socket)
		if err != nil {
			return nil, sshPromptError("SSH_CONNECTION_LOST", "SSH is disconnected.")
		}
		return forwardChannel{conn.(*net.UnixConn)}, nil
	}
	return t.launch("", args)
}

// The master keeps each socket until the connection ends, so a browser that
// tries many ports gets a process per connection beyond this.
const openSSHForwardSockets = 64

// forwardSocket has the master itself carry every connection to an address,
// through a socket only this user can open. It is empty when the master cannot.
func (t *OpenSSHTransport) forwardSocket(address string) string {
	t.mu.Lock()
	master := t.master
	t.mu.Unlock()
	executable := FindSystemSSH()
	if master == nil || executable == "" {
		return ""
	}
	t.forwarding.Lock()
	defer t.forwarding.Unlock()
	if socket := t.forwards[address]; socket != "" || len(t.forwards) >= openSSHForwardSockets {
		return socket
	}
	socket := filepath.Join(master.dir, "f"+strconv.Itoa(len(t.forwards)))
	cmd := exec.Command(executable, OpenSSHMuxArgs(master.socket, "", []string{"-O", "forward", "-L", socket + ":" + address})...)
	configureSSHCommand(cmd)
	if cmd.Run() != nil {
		return ""
	}
	t.forwards[address] = socket
	return socket
}

// forwardChannel is a connection the master carries to the host.
type forwardChannel struct{ *net.UnixConn }

func (forwardChannel) Wait() error { return nil }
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
	master := t.master
	t.mu.Unlock()
	t.secrets.close()
	for _, ch := range channels {
		_ = ch.Close()
	}
	if master != nil {
		master.stop()
	}
	for _, listener := range listeners {
		listener()
	}
}

// sharesSignIn reports whether one connection carries every channel.
func (t *OpenSSHTransport) sharesSignIn() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.master != nil || t.channels != nil
}

// Start signs in once for every later channel. A host that shares no sign-in
// keeps one for each channel.
func (t *OpenSSHTransport) Start(ctx context.Context, relays *RelayInstaller) error {
	switch {
	case t.override != nil:
		return nil
	case t.unshared:
		return t.startShared(ctx, relays)
	}
	ctx, cancel := context.WithTimeout(ctx, sshSignInLimit)
	defer cancel()
	return t.startMaster(ctx)
}

// sshSignInLimit leaves a person time to answer what the host asks.
const sshSignInLimit = 180 * time.Second

// startMaster authenticates the private ControlMaster and returns once its control
// socket exists; OpenSSH creates it only after a successful login. Canceling
// ctx while authentication is pending closes the transport.
func (t *OpenSSHTransport) startMaster(ctx context.Context) error {
	executable := FindSystemSSH()
	if executable == "" {
		return sshPromptError("SSH_CLIENT_UNAVAILABLE", "System OpenSSH client is unavailable.")
	}
	dir, err := openSSHControlDirectory()
	if err != nil {
		return err
	}
	master := &openSSHMaster{dir: dir, socket: filepath.Join(dir, "c"), done: make(chan struct{})}
	diagnostic := &sshDiagnosticTail{}
	server, err := StartSSHAskpassServer(t.secrets.childPrompt(t.ask), diagnostic.String)
	if err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	master.server = server
	if err := t.launchMaster(executable, master, diagnostic); err != nil {
		server.Close()
		_ = os.RemoveAll(dir)
		return err
	}
	cmd := master.command
	go func() {
		// A master never exits successfully while it is still wanted.
		_ = cmd.Wait()
		master.release()
		master.err = server.AuthenticationError()
		server.Close()
		_ = os.RemoveAll(dir)
		if master.err == nil {
			master.err = openSSHFailure(diagnostic.String())
		}
		close(master.done)
		// The master carries every channel; its loss ends the connection.
		t.Close()
	}()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if info, err := os.Lstat(master.socket); err == nil && info.Mode()&os.ModeSocket != 0 {
			return nil
		}
		select {
		case <-master.done:
			return master.err
		case <-ctx.Done():
			t.Close()
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// openSSHFailure tells a host that refuses this sign-in or changed its identity
// from one that cannot be reached. Only the latter can recover by itself.
func openSSHFailure(diagnostic string) error {
	switch {
	case strings.Contains(diagnostic, "REMOTE HOST IDENTIFICATION HAS CHANGED"):
		return changedSSHHostKey(diagnostic)
	case strings.Contains(diagnostic, "Host key verification failed"):
		return sshPromptError("SSH_HOST_KEY_REJECTED", "The SSH host key was not accepted.")
	case strings.Contains(diagnostic, "Permission denied (") || strings.Contains(diagnostic, "Too many authentication failures"):
		if sshUnusedKey.MatchString(diagnostic) {
			return unprotectedSSHKey(diagnostic)
		}
		return sshPromptError("SSH_AUTHENTICATION_FAILED", "The SSH host refused the sign-in.")
	case strings.Contains(diagnostic, "Could not resolve hostname"):
		return sshPromptError("SSH_HOST_UNRESOLVED", "The SSH host name could not be resolved.")
	case strings.Contains(diagnostic, "Connection refused"):
		return sshPromptError("SSH_CONNECTION_REFUSED", "The SSH host refused the connection.")
	case strings.Contains(diagnostic, "timed out") || strings.Contains(diagnostic, "No route to host") || strings.Contains(diagnostic, "Network is unreachable") || strings.Contains(diagnostic, "Host is down"):
		return sshPromptError("SSH_HOST_UNREACHABLE", "The SSH host did not answer.")
	}
	return sshPromptError("SSH_CONNECTION_FAILED", "OpenSSH connection failed.")
}

var (
	sshUnusedKey  = regexp.MustCompile(`(?m)^Load key "(.+)": bad permissions\r?$`)
	sshKeyAccount = regexp.MustCompile(`(?m)^Bad permissions\. Try removing permissions for user: (.+) \(S-[0-9-]+\) on file `)
)

// unprotectedSSHKey reports a refused sign-in for which OpenSSH left out a private
// key that others can access. The key need not be why it failed: OpenSSH can read
// one the host does not know, and the person may have mistyped a password.
func unprotectedSSHKey(diagnostic string) error {
	match := sshUnusedKey.FindStringSubmatchIndex(diagnostic)
	details := map[string]any{"file": sshLogText(diagnostic[match[2]:match[3]])}
	// Windows names an account that has to lose its access, if it can.
	if account := sshKeyAccount.FindStringSubmatch(diagnostic[:match[0]]); account != nil {
		details["account"] = sshLogText(account[1])
	}
	return &c.RuntimeError{Code: c.SSHKeyUnprotected, Message: "The SSH host refused the sign-in. Others can access a private key, so OpenSSH did not use it.", Details: details}
}

// sshLogBytes undoes how OpenSSH escapes backslashes and non-ASCII bytes. A
// text that OpenSSH shortened can end within a character.
func sshLogBytes(text string) string {
	if plain, err := strconv.Unquote(`"` + strings.ReplaceAll(text, `"`, `\"`) + `"`); err == nil {
		return plain
	}
	return text
}

// sshLogText is sshLogBytes for a person to read.
func sshLogText(text string) string {
	return strings.ToValidUTF8(sshLogBytes(text), "\uFFFD")
}

// launchMaster starts the master process and publishes it on the transport.
func (t *OpenSSHTransport) launchMaster(executable string, master *openSSHMaster, diagnostic *sshDiagnosticTail) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.master != nil {
		return sshPromptError("SSH_CONNECTION_LOST", "SSH is disconnected.")
	}
	cmd := exec.Command(executable, OpenSSHMasterArgs(t.target, t.config, t.trustPath, master.socket)...)
	configureSSHCommand(cmd)
	cmd.Env = t.askpassEnvironment(master.server)
	cmd.Stderr = diagnostic
	if err := cmd.Start(); err != nil {
		return err
	}
	release, err := endWithRuntime(cmd.Process.Pid)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	master.command, master.release = cmd, release
	t.master = master
	return nil
}

// endWithRuntime ends a process once this one is gone, however it ended. A
// master reads no input, so otherwise a crash would leave it signed in to the
// host for good. release stops the watch after the process has exited.
func endWithRuntime(pid int) (release func(), err error) {
	watch := exec.Command("/bin/sh", "-c", `read -r _; kill -TERM "$0"`, strconv.Itoa(pid))
	configureSSHCommand(watch)
	// Only this process holds the other end, so it closes when this one ends.
	input, err := watch.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := watch.Start(); err != nil {
		return nil, err
	}
	return func() {
		_ = watch.Process.Kill()
		_ = watch.Wait()
		_ = input.Close()
	}, nil
}

// Unix socket paths are limited to about 104 bytes, and OpenSSH first binds a
// longer temporary name. Prefer the private user temporary directory and fall
// back to /tmp when that path is too long.
func openSSHControlDirectory() (string, error) {
	dir, err := os.MkdirTemp("", "hearth-ssh-")
	if err != nil {
		return "", err
	}
	if len(filepath.Join(dir, "c")) <= 86 {
		return dir, nil
	}
	_ = os.RemoveAll(dir)
	return os.MkdirTemp("/tmp", "hearth-ssh-")
}

func (m *openSSHMaster) stop() {
	select {
	case <-m.done:
	default:
		_ = m.command.Process.Signal(syscall.SIGTERM)
	}
}

func (t *OpenSSHTransport) askpassEnvironment(server *SSHAskpassServer) []string {
	display := os.Getenv("DISPLAY")
	if display == "" {
		display = ":0"
	}
	return append(os.Environ(), "SSH_ASKPASS="+t.helper, "SSH_ASKPASS_REQUIRE=force", "DISPLAY="+display, "HEARTH_ASKPASS_PORT="+server.Port(), "HEARTH_ASKPASS_TOKEN="+server.Token())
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
	refused   bool  // SSH itself failed, not the remote command. Published with err.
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
	var server *SSHAskpassServer
	var cmd *exec.Cmd
	if t.master != nil {
		// Mux clients carry no credentials and never prompt.
		cmd = exec.Command(executable, OpenSSHMuxArgs(t.master.socket, remote, append(openSSHAgentArgs(t.config), forwarding...))...)
		cmd.Env = os.Environ()
	} else {
		var err error
		server, err = StartSSHAskpassServer(t.secrets.childPrompt(t.ask), diagnostic.String)
		if err != nil {
			return nil, err
		}
		cmd = exec.Command(executable, OpenSSHLaunchArgs(t.target, t.config, t.trustPath, remote, forwarding, t.override)...)
		cmd.Env = t.askpassEnvironment(server)
	}
	configureSSHCommand(cmd)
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
		// ssh exits with 255 for its own failures; any other code is the remote
		// command's, which says nothing about the credentials.
		ch.refused = exitErr != nil && (authErr != nil || cmd.ProcessState.ExitCode() == 255)
		t.secrets.childExited(!ch.refused)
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
				// This process signed in by itself.
				if server != nil && t.override == nil && ch.refused {
					ch.err = openSSHFailure(diagnostic.String())
				}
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
