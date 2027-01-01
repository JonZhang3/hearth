package runtimeclient

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/mcphost"
	"github.com/JonZhang3/hearth/internal/runtimesocket"
	"github.com/google/uuid"
)

const (
	// connectionTimeout bounds how long a Runtime may take to listen. It opens
	// its database first, and may wait for another one that is just ending.
	connectionTimeout = time.Minute
	connectionRetry   = 20 * time.Millisecond
	hostRetry         = 200 * time.Millisecond
	// serviceReturn is how long the system may take to start its service again
	// before this program starts a Runtime of its own.
	serviceReturn = 15 * time.Second
)

// Options tell how to reach the Runtime of a data directory.
type Options struct {
	Executable string
	DataRoot   string
	// Arguments start the Runtime, besides its data directory.
	Arguments []string
	// Version is the version of this program. A Runtime of another one that has
	// nothing to do is replaced.
	Version string
	// Vault and Browser are what a desktop does for the Runtime.
	Vault   func(operation, value string) (string, error)
	Browser c.BrowserAgentHost
}

// Connect uses the Runtime of the data directory for the desktop and starts one
// if none is running. It reconnects until the client is closed or detached.
func Connect(options Options) (*Client, error) {
	var patience time.Duration
	return startSupervisedClient(func() (*Client, error) {
		client, err := options.open(runtimesocket.RoleDesktop, true, patience)
		if err == nil {
			patience = 0
			if client.service == runtimesocket.ServiceSystem {
				patience = serviceReturn
			}
		}
		return client, err
	}, productionSupervisorTiming)
}

// Watch connects without presenting Chats, to show that the Runtime runs. It
// starts one only if launch is set, and does not reconnect.
func Watch(options Options, launch bool) (*Client, error) {
	return options.open(runtimesocket.RoleStatus, launch, 0)
}

// Command connects to the running Runtime for a short command. The connection
// keeps nothing running and does not reconnect.
func Command(options Options) (*Client, error) {
	return options.open(runtimesocket.RoleCommand, false, 0)
}

// open connects to the running Runtime, or launches one and connects to that.
// It gives something else patience to start one first.
func (o Options) open(role string, launch bool, patience time.Duration) (*Client, error) {
	begun := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), connectionTimeout)
	defer cancel()
	hello := runtimesocket.Hello{
		Channel: runtimesocket.ChannelRequests, Role: role, Desktop: uuid.NewString(), PID: os.Getpid(),
		Environment: runtimesocket.SessionEnvironment(),
	}
	// Windows needs the name with its extension to read the file.
	if found, err := exec.LookPath(o.Executable); err == nil {
		o.Executable = found
	}
	build := runtimesocket.Build(o.Executable, o.Version)
	var launched *runtimeProcess
	for {
		connection, welcome, err := runtimesocket.Dial(ctx, o.DataRoot, hello)
		if err == nil {
			process := launched
			if process == nil || process.pid != welcome.PID {
				process = findProcess(welcome.PID)
			}
			client := newClient(connection, connection, process)
			client.requestStop = func() error { return client.sendStop() }
			client.service, client.build = welcome.Service, welcome.Build
			if launch && welcome.Build != build && client.replaceable(ctx) {
				client.service = ""
				client.Close()
				launched = nil
				continue
			}
			o.serveHost(client, hello.Desktop)
			return client, nil
		}
		if !runtimesocket.NotRunning(err) {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, &c.RuntimeError{Code: "RUNTIME_STARTUP_TIMEOUT", Message: "The local Runtime did not start in time. Launch Hearth again to retry.", Retryable: true}
		}
		if launched == nil {
			if !launch {
				return nil, err
			}
			if time.Since(begun) < patience {
				time.Sleep(hostRetry)
				continue
			}
			if launched, err = o.launch(); err != nil {
				return nil, err
			}
		}
		select {
		case <-launched.exited:
			code := launched.exitCode()
			if code != c.RuntimeExitInUse {
				if failure := c.RuntimeStorageStartupError(code); failure != nil {
					return nil, failure
				}
				return nil, errors.New("the Runtime ended while it started; see " + runtimesocket.LogPath(o.DataRoot))
			}
			// Another Runtime is starting or ending.
			launched = nil
			time.Sleep(5 * connectionRetry)
		case <-time.After(connectionRetry):
		}
	}
}

// launch starts a Runtime that outlives this program. Its log is a file, as an
// output shared with this program would close with it.
func (o Options) launch() (*runtimeProcess, error) {
	if err := os.MkdirAll(o.DataRoot, 0700); err != nil {
		return nil, err
	}
	path := runtimesocket.LogPath(o.DataRoot)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	output, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	defer func() { _ = output.Close() }()
	arguments := append([]string{"--data-root", o.DataRoot}, o.Arguments...)
	if o.Version != "" {
		arguments = append(arguments, "--app-version", o.Version)
	}
	cmd := exec.Command(o.Executable, arguments...)
	leaveTerminal(cmd)
	// The folder this program was started in may be removed meanwhile.
	cmd.Dir = o.DataRoot
	cmd.Stdout, cmd.Stderr = output, output
	return startProcess(cmd)
}

// replaceable reports whether a Runtime started from another version has
// nothing to do, so the current version can take its place. A system service is
// never replaced: the system would start it again.
func (client *Client) replaceable(ctx context.Context) bool {
	var activity c.RuntimeActivity
	return client.service != runtimesocket.ServiceSystem &&
		client.Request(ctx, "runtime.activity", struct{}{}, &activity) == nil && activity.Chats == 0 && activity.Computers == 0
}

// serveHost opens the channels on which the Runtime asks this desktop.
func (o Options) serveHost(client *Client, desktop string) {
	if o.Vault != nil {
		go o.keepChannel(client, desktop, runtimesocket.ChannelHost, func(connection net.Conn) { mcphost.Serve(connection, o.Vault) })
	}
	if o.Browser != nil {
		go o.keepChannel(client, desktop, runtimesocket.ChannelBrowser, func(connection net.Conn) { mcphost.ServeBrowser(connection, o.Browser) })
	}
}

// keepChannel serves a channel until client ends, and opens it again if it
// breaks before.
func (o Options) keepChannel(client *Client, desktop, channel string, serve func(net.Conn)) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-client.stopped:
			cancel()
		case <-ctx.Done():
		}
	}()
	for {
		connection, _, err := runtimesocket.Dial(ctx, o.DataRoot, runtimesocket.Hello{Channel: channel, Desktop: desktop, PID: os.Getpid()})
		if err == nil {
			release := context.AfterFunc(ctx, func() { _ = connection.Close() })
			serve(connection)
			release()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(hostRetry):
		}
	}
}
