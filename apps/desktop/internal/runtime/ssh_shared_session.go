package runtime

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
)

// A shared session signs in once where OpenSSH cannot share a sign-in, as on
// Windows. It starts as a shell on the host that puts this build's relay there,
// and then becomes that relay, which carries every channel.

const (
	posixSessionReady   = "HEARTH_POSIX"
	windowsSessionReady = "HEARTH_WINDOWS"
)

var errUnsharedHost = errors.New("the SSH host cannot take the relay")

// windowsSession is the shell of a Windows host. Each line it reads names a
// reply, the size of the input that follows and the command to give it to.
const windowsSession = `$i=[Console]::OpenStandardInput();$o=[Console]::OpenStandardOutput();` +
	`function say($t){$b=[Text.Encoding]::UTF8.GetBytes($t);$o.Write($b,0,$b.Length);$o.Flush()};` +
	`say("` + "`n" + windowsSessionReady + ` "+[System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()+"` + "`n" + `");` +
	`while($true){$l='';while(($c=$i.ReadByte()) -ge 0 -and $c -ne 10){$l+=[char]$c};if($c -lt 0){break};` +
	`$n,$size,$cmd=$l.Trim().Split(' ');` +
	`$s=New-Object Diagnostics.ProcessStartInfo 'cmd.exe',('/c '+[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($cmd)));$s.UseShellExecute=$false;` +
	`if($size -eq 'exec'){[Diagnostics.Process]::Start($s).WaitForExit();break};` +
	`say($n+":begin` + "`n" + `");$s.RedirectStandardInput=$true;$p=[Diagnostics.Process]::Start($s);` +
	`$left=[long]$size;$b=New-Object byte[] 65536;` +
	`while($left -gt 0){$r=$i.Read($b,0,[Math]::Min($b.Length,$left));if($r -le 0){exit 1};$left-=$r;try{$p.StandardInput.BaseStream.Write($b,0,$r)}catch{}};` +
	`try{$p.StandardInput.Close()}catch{};$p.WaitForExit();say("` + "`n" + `"+$n+":end "+$p.ExitCode+"` + "`n" + `")}`

// sharedSessionCommands start the shell of any host. A POSIX shell and cmd.exe
// both read the first; the second is for a host whose shell is PowerShell.
func sharedSessionCommands() []string {
	windows := powershellCommand(windowsSession)
	return []string{"uname -sm && echo " + posixSessionReady + " && exec /bin/sh || " + windows, windows}
}

// sharedShell runs one command after another in a session.
type sharedShell struct {
	channel        SSHChannel
	output         *bufio.Reader
	platform, arch string
}

// Read continues where the shell's own replies end.
func (s *sharedShell) Read(p []byte) (int, error) { return s.output.Read(p) }

// openSharedShell waits for the sign-in and for the host to name its system.
func openSharedShell(ctx context.Context, channel SSHChannel) (*sharedShell, error) {
	stop := context.AfterFunc(ctx, func() { _ = channel.Close() })
	defer stop()
	shell := &sharedShell{channel: channel, output: bufio.NewReaderSize(channel, 64<<10)}
	system := ""
	for read := 0; read < 1<<20; {
		line, err := shell.output.ReadString('\n')
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, err
		}
		read += len(line)
		line = strings.TrimSpace(line)
		// Git for Windows brings a uname, but no shell takes over there.
		if line == posixSessionReady && !strings.Contains(system, "_NT") {
			platform, arch, known := posixRelayPlatform(system)
			if !known {
				return nil, errUnsharedHost
			}
			shell.platform, shell.arch = platform, arch
			return shell, nil
		}
		system = line
		if arch, found := strings.CutPrefix(line, windowsSessionReady+" "); found {
			shell.platform, shell.arch = "win32", arch
			return shell, nil
		}
	}
	return nil, errors.New("The SSH host's shell printed too much.")
}

// line is what the shell reads to run a command. The shell itself reads the
// same input, so a command that ends early must not leave it the rest.
func (s *sharedShell) line(reply, command string, size int) string {
	if s.platform == "win32" {
		return fmt.Sprintf("%s %d %s\n", reply, size, base64.StdEncoding.EncodeToString([]byte(command)))
	}
	run := "{ " + command + "; } </dev/null"
	if size > 0 {
		run = fmt.Sprintf("head -c %d | { %s; code=$?; cat >/dev/null; exit $code; }", size, command)
	}
	return fmt.Sprintf("printf '%%s\\n' '%s:begin'; %s; printf '\\n%%s %%s\\n' '%s:end' \"$?\"\n", reply, run, reply)
}

func (s *sharedShell) run(ctx context.Context, command string, input []byte) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stalled := time.AfterFunc(relayUploadStall, cancel)
	defer stalled.Stop()
	// Only ending the session ends what runs in it.
	stop := context.AfterFunc(ctx, func() { _ = s.channel.Close() })
	defer stop()
	reply := uuid.NewString()
	if _, err := io.WriteString(s.channel, s.line(reply, command, len(input))); err != nil {
		return nil, err
	}
	for {
		line, err := s.output.ReadString('\n')
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(line) == reply+":begin" {
			break
		}
	}
	// The shell has read nothing past its line, so all of this is the command's.
	for rest := input; len(rest) > 0; {
		n, err := s.channel.Write(rest[:min(len(rest), 64<<10)])
		if err != nil {
			return nil, err
		}
		rest = rest[n:]
		stalled.Reset(relayUploadStall)
	}
	var output strings.Builder
	for output.Len() <= 1<<20 {
		line, err := s.output.ReadString('\n')
		if err != nil {
			return nil, err
		}
		if code, ended := strings.CutPrefix(strings.TrimSpace(line), reply+":end "); ended {
			if code != "0" {
				err = errors.New("remote command ended with code " + code)
			}
			return []byte(strings.TrimSuffix(output.String(), "\n")), err
		}
		output.WriteString(line)
	}
	return nil, errors.New("remote command output exceeded its limit")
}

// become ends the shell and gives its session to a command that prints
// relayStreamStart. A shell may read past the line it runs, so nothing else is
// sent until the command has the input to itself.
func (s *sharedShell) become(command string) (SSHChannel, error) {
	line := "exec " + command + "\n"
	if s.platform == "win32" {
		line = "- exec " + base64.StdEncoding.EncodeToString([]byte(command)) + "\n"
	}
	if _, err := io.WriteString(s.channel, line); err != nil {
		return nil, err
	}
	stream := &relayStream{SSHChannel: struct {
		io.Reader
		sshChannelInput
	}{s, s.channel}}
	if err := stream.begin(); err != nil {
		return nil, err
	}
	return stream, nil
}

type sshChannelInput interface {
	io.WriteCloser
	CloseWrite() error
	Wait() error
}

// startShared signs in and moves every later channel into that session. A host
// that cannot take the relay keeps one sign-in per channel, and says why once
// its service is needed.
func (t *OpenSSHTransport) startShared(ctx context.Context, relays *RelayInstaller) error {
	signIn, signedIn := context.WithTimeout(ctx, sshSignInLimit)
	defer signedIn()
	for _, command := range sharedSessionCommands() {
		channel, err := t.launch(command, nil)
		if err != nil {
			return err
		}
		shell, err := openSharedShell(signIn, channel)
		if err != nil {
			_ = channel.Close()
			if signIn.Err() != nil {
				return signIn.Err()
			}
			if errors.Is(err, errUnsharedHost) {
				return nil
			}
			if <-channel.done; channel.refused {
				return channel.err
			}
			continue // The host's shell does not know this command.
		}
		if err = t.share(ctx, relays, shell, channel); err == nil {
			return nil
		}
		ended := false
		select {
		case <-channel.done:
			ended = channel.refused
		default:
		}
		_ = channel.Close()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if ended {
			return channel.err
		}
		return nil
	}
	return nil
}

func (t *OpenSSHTransport) share(ctx context.Context, relays *RelayInstaller, shell *sharedShell, session *OpenSSHChannel) error {
	if shell.platform != "win32" {
		// Without this the shell would run what it uploads.
		if output, err := shell.run(ctx, "printf ab | head -c 1", nil); err != nil || strings.TrimSpace(string(output)) != "a" {
			return errors.New("the SSH host has no usable head")
		}
	}
	relay, err := relays.packageFor(shell.platform, shell.arch)
	if err != nil {
		return err
	}
	if err = relays.deploy(ctx, relay, shell.run); err != nil {
		return err
	}
	// The relay answers before any other channel depends on it.
	stop := context.AfterFunc(ctx, func() { _ = session.Close() })
	defer stop()
	stalled := time.AfterFunc(30*time.Second, func() { _ = session.Close() })
	defer stalled.Stop()
	stream, err := shell.become(relay.channels())
	if err != nil {
		return err
	}
	channels, err := newRemoteChannels(ctx, stream)
	if err != nil {
		return err
	}
	probe, err := channels.exec("exit 0")
	if err != nil {
		return err
	}
	if err = probe.Wait(); err != nil {
		return err
	}
	_ = probe.Close()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return sshPromptError("SSH_CONNECTION_LOST", "SSH is disconnected.")
	}
	t.channels = channels
	go func() {
		// The session carries every channel; its loss ends the connection.
		<-session.done
		t.Close()
	}()
	return nil
}
