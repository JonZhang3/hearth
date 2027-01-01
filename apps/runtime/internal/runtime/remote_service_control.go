package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// relayControl manages a host's service from outside, over its own commands. It
// works on a service of any build, and on one that no longer answers.
type relayControl struct {
	transport SSHTransport
	platform  string
}

// posixRelayProcesses lists the Runtimes that desktops started on the host over
// SSH, and services of the hearth-relay before them, which ran without
// arguments. Attachments and Terminals run the same files with other arguments.
const posixRelayProcesses = `root="$HOME/.hearth"; service() { case "$1 " in "$root"/bin/*/"hearth-runtime serve "*|"$root"/remote/bin/*/"hearth-relay ") :;; *) false;; esac; }; services() { if [ -r /proc/self/cmdline ]; then grep -lF "$root/" /proc/[0-9]*/cmdline 2>/dev/null | while IFS= read -r f; do args=$(tr '\000' ' ' <"$f" 2>/dev/null); if service "${args% }"; then f=${f%/cmdline}; echo "${f#/proc/}"; fi; done; else ps -axww -o pid=,args= | while read -r pid args; do if service "$args"; then echo "$pid"; fi; done; fi; }; `

const windowsRelayProcesses = `$root=(Join-Path $HOME '.hearth').Replace('/','\');$bin=Join-Path $root 'bin';function services{@(Get-CimInstance Win32_Process -Filter "Name='hearth-runtime.exe' OR Name='hearth-relay.exe'"|Where-Object{$_.ExecutablePath -and (($_.ExecutablePath.StartsWith($bin,[StringComparison]::OrdinalIgnoreCase) -and $_.CommandLine -match ' serve ') -or ($_.ExecutablePath.StartsWith((Join-Path $root 'remote\bin'),[StringComparison]::OrdinalIgnoreCase) -and $_.CommandLine -match '--data-root'))})};`

const (
	relayRunning = "HEARTH_RELAY_RUNNING"
	relayStopped = "HEARTH_RELAY_STOPPED"
)

func (r relayControl) run(ctx context.Context, timeout time.Duration, posix, windows string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := "/bin/sh -c " + posixQuote(posixRelayProcesses+posix)
	if r.platform == "win32" {
		command = powershellCommand(windowsRelayProcesses + windows)
	}
	return relayCommand(ctx, r.transport, command, nil)
}

func (r relayControl) running(ctx context.Context) (bool, error) {
	output, err := r.run(ctx, 10*time.Second,
		`if [ -n "$(services)" ]; then echo `+relayRunning+`; else echo `+relayStopped+`; fi`,
		`if(services){'`+relayRunning+`'}else{'`+relayStopped+`'}`)
	return lastRemoteLines(output, 1)[0] == relayRunning, err
}

// log returns the end of what the current service wrote.
func (r relayControl) log(ctx context.Context) (string, error) {
	output, err := r.run(ctx, 10*time.Second,
		`printf '%s' '`+relayStreamStart+`'; tail -n 100 "$root/logs/runtime.log" 2>/dev/null; exit 0`,
		`[Console]::Out.Write('`+relayStreamStart+`');Get-Content -Tail 100 (Join-Path $root 'logs\runtime.log') -ErrorAction SilentlyContinue`)
	_, text, _ := strings.Cut(string(output), relayStreamStart)
	return sshUTF16Tail(strings.TrimSpace(strings.ToValidUTF8(text, "\uFFFD")), 16*1024), err
}

// stop ends the service, which closes its Terminals and Agents. One that does
// not end by itself is killed: its data survives a crash.
func (r relayControl) stop(ctx context.Context) error {
	output, err := r.run(ctx, 40*time.Second,
		`pids=$(services); [ -z "$pids" ] || kill -TERM $pids; n=0; while [ $n -lt 100 ] && [ -n "$(services)" ]; do sleep 0.1; n=$((n+1)); done; pids=$(services); [ -z "$pids" ] || { kill -KILL $pids; sleep 0.5; }; if [ -z "$(services)" ]; then echo `+relayStopped+`; fi`,
		`services|ForEach-Object{Stop-Process -Force -Id $_.ProcessId};for($n=0;$n -lt 50 -and (services);$n++){Start-Sleep -Milliseconds 100};if(-not(services)){'`+relayStopped+`'}`)
	if lastRemoteLines(output, 1)[0] == relayStopped {
		return nil
	}
	if err != nil {
		return err
	}
	return sshPromptError("REMOTE_SERVICE_STOP_FAILED", "The SSH service did not stop.")
}

// uninstall removes the installed builds. Chats, Worktrees and Agent accounts
// stay on the host, as the user's own. Windows keeps the file of a program that
// still runs, such as the one serving this connection, but lets it be moved.
func (r relayControl) uninstall(ctx context.Context) error {
	output, err := r.run(ctx, 40*time.Second,
		`rm -rf "$root/bin" "$root/remote/bin" && echo `+relayStopped,
		`foreach($b in $bin,(Join-Path $root 'remote\bin')){if(Test-Path $b){foreach($f in Get-ChildItem -Recurse -File $b){try{Remove-Item -Force $f.FullName}catch{Move-Item -Force $f.FullName (Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid().ToString()))}};Remove-Item -Recurse -Force $b}};'`+relayStopped+`'`)
	if lastRemoteLines(output, 1)[0] == relayStopped {
		return nil
	}
	if err != nil {
		return err
	}
	return sshPromptError("REMOTE_SERVICE_STOP_FAILED", "The SSH service could not be removed.")
}

// HandleService serves the desktop's requests about a host's service.
func (h *RemoteHosts) HandleService(ctx context.Context, request c.Request) (any, error) {
	input, err := c.ParseSSHServiceChange(request.Params)
	if err != nil {
		return nil, err
	}
	switch request.Method {
	case "sshService.status":
		return h.serviceStatus(ctx, input.ID)
	case "sshService.restart":
		return nil, h.restartService(ctx, input.ID, input.EndsWork)
	case "sshService.stop":
		return nil, h.stopService(input.ID, false, input.EndsWork)
	case "sshService.uninstall":
		return nil, h.stopService(input.ID, true, input.EndsWork)
	}
	return nil, &c.RuntimeError{Code: "METHOD_NOT_FOUND", Message: "Unsupported SSH service method."}
}

func (h *RemoteHosts) serviceStatus(ctx context.Context, id string) (*c.SSHServiceStatus, error) {
	status := &c.SSHServiceStatus{Blockers: []string{}}
	client, err := h.Relay(ctx, id)
	if err != nil {
		// The host may still say why its service does not answer.
		control, controlErr := h.serviceControl(ctx, id)
		var failure *c.RuntimeError
		if controlErr != nil || !errors.As(err, &failure) {
			return nil, err
		}
		status.Error = &c.SSHError{Code: failure.Code, Message: failure.Message}
		status.Log, _ = control.log(ctx)
		return status, nil
	}
	status.Managed = relaySupports(client, RemoteStandaloneCapability)
	status.Outdated = !status.Managed && !client.BuildCompatible()
	if relaySupports(client, "relay-lifecycle") {
		value, err := client.Request(ctx, "sshRelay.status", json.RawMessage(`{}`), RemoteRPCOptions{})
		if err != nil {
			return nil, err
		}
		status.Blockers = value.(*c.RemoteRelayStatus).Blockers
	}
	if status.Managed {
		return status, nil // The log here is that of a service from another computer.
	}
	transport, err := h.connections.RequireTransport(id)
	if err != nil {
		return nil, err
	}
	status.Log, err = relayControl{transport, client.Hello().Platform}.log(ctx)
	return status, err
}

// holdService keeps anyone from attaching to a host while its service changes:
// they wait for the attachment this returns. It ends the current attachment.
func (h *RemoteHosts) holdService(id string) (*hostAttachment, error) {
	for {
		h.mu.Lock()
		if h.closed {
			h.mu.Unlock()
			return nil, sshPromptError("RUNTIME_CLOSED", "SSH Worktree routing is closed.")
		}
		current := h.attachments[id]
		if current != nil {
			select {
			case <-current.done:
			default:
				h.mu.Unlock()
				<-current.done
				continue
			}
		}
		held := &hostAttachment{done: make(chan struct{}), refresh: make(chan struct{}, 1)}
		h.attachments[id] = held
		h.workers.Add(1) // Released by releaseService or attach.
		h.mu.Unlock()
		if current != nil && current.client != nil {
			current.client.Close()
		}
		h.agentMu.Lock()
		h.unconfirmHostAgents(id)
		h.agentMu.Unlock()
		return held, nil
	}
}

// releaseService gives up a held host; those waiting get the error.
func (h *RemoteHosts) releaseService(id string, held *hostAttachment, err error) {
	h.mu.Lock()
	if h.attachments[id] == held {
		delete(h.attachments, id)
	}
	held.err = err
	close(held.done)
	h.mu.Unlock()
	h.workers.Done()
}

func (h *RemoteHosts) serviceControl(ctx context.Context, id string) (relayControl, error) {
	transport, err := h.connections.RequireTransport(id)
	if err != nil {
		return relayControl{}, err
	}
	platform, _, err := relayPlatform(ctx, transport)
	return relayControl{transport, platform}, err
}

const sshServiceBusy = "SSH_SERVICE_BUSY"

// checkManaged refuses to change a Runtime that belongs to the host.
func checkManaged(client *RemoteRPCClient) error {
	if client != nil && relaySupports(client, RemoteStandaloneCapability) {
		return sshPromptError("REMOTE_SERVICE_MANAGED", "Hearth on the SSH host was started there and can only be changed there.")
	}
	return nil
}

// endIdleService ends a service that runs nothing. The host decides, so work
// that anyone started since the person looked is not lost.
func endIdleService(ctx context.Context, client *RemoteRPCClient) error {
	busy := sshPromptError(sshServiceBusy, "The SSH service runs work that would end.")
	if !relaySupports(client, "relay-lifecycle") {
		return busy // It cannot tell.
	}
	for deadline := time.Now().Add(5 * time.Second); ; {
		stopped, err := retireRelayIfIdle(ctx, client)
		if err != nil || stopped {
			return err
		}
		value, err := client.Request(ctx, "sshRelay.status", json.RawMessage(`{}`), RemoteRPCOptions{})
		if err != nil {
			return err
		}
		// Without blockers only a request held it up, which ends by itself.
		if len(value.(*c.RemoteRelayStatus).Blockers) > 0 || time.Now().After(deadline) {
			return busy
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// restartService replaces a host's service with this build's. With endsWork it
// ends the work the service runs, and also repairs one that no longer answers.
func (h *RemoteHosts) restartService(ctx context.Context, id string, endsWork bool) error {
	client, err := h.Relay(ctx, id)
	if isSSHCode(err, "REMOTE_SERVICE_NEWER") {
		return err
	}
	if err := checkManaged(client); err != nil {
		return err
	}
	if !endsWork {
		if err != nil {
			return err
		}
		if err := endIdleService(ctx, client); err != nil {
			return err
		}
		return h.ConnectHost(ctx, id)
	}
	control, err := h.serviceControl(ctx, id)
	if err != nil {
		return err
	}
	held, err := h.holdService(id)
	if err != nil {
		return err
	}
	// Once begun, a caller that leaves must not keep the host without a service.
	if err := control.stop(h.ctx); err != nil {
		h.releaseService(id, held, err)
		return err
	}
	go h.attach(id, held, control.transport)
	return h.ConnectHost(ctx, id)
}

// stopService ends a host's service and its connection: the next request to a
// connected host would start the service again.
func (h *RemoteHosts) stopService(id string, uninstall, endsWork bool) error {
	if _, err := h.connections.Connect(h.ctx, id); err != nil {
		return err
	}
	client, err := h.Relay(h.ctx, id)
	if err := checkManaged(client); err != nil {
		return err
	}
	if !endsWork {
		if err != nil {
			return err
		}
		if err := endIdleService(h.ctx, client); err != nil {
			return err
		}
	}
	control, err := h.serviceControl(h.ctx, id)
	if err != nil {
		return err
	}
	held, err := h.holdService(id)
	if err != nil {
		return err
	}
	if err = control.stop(h.ctx); err == nil && uninstall {
		err = control.uninstall(h.ctx)
	}
	if err != nil {
		h.releaseService(id, held, err)
		return err
	}
	h.connections.Disconnect(id)
	h.releaseService(id, held, sshPromptError("SSH_CONNECTION_REQUIRED", "The SSH host was disconnected."))
	return nil
}

// Ports lists what a host listens on.
func (h *RemoteHosts) Ports(ctx context.Context, id string) (any, error) {
	client, err := h.Relay(ctx, id)
	if err != nil {
		return nil, err
	}
	return client.Request(ctx, c.SSHHostPortsMethod, json.RawMessage(`{}`), RemoteRPCOptions{})
}
