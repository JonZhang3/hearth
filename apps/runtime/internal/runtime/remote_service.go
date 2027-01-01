package runtime

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// maxRemoteConnections bounds the computers and channels one Runtime serves.
const maxRemoteConnections = 64

// RemoteAccess lets other computers of the user work with this Runtime. SSH has
// signed the user in there, so a connection may do all that the server offers.
type RemoteAccess struct {
	server      *RemoteRelayServer
	agent       *forwardedSSHAgent
	mu          sync.Mutex
	closed      bool
	connections map[io.Closer]bool
	workers     sync.WaitGroup
}

// NewRemoteAccess keeps the address of the forwarded SSH agent in directory.
func NewRemoteAccess(directory string, server *RemoteRelayServer) *RemoteAccess {
	return &RemoteAccess{server: server, agent: newForwardedSSHAgent(directory), connections: map[io.Closer]bool{}}
}

// Serve answers one computer until it disconnects. agent is the socket of the
// SSH agent it offers, if any.
func (a *RemoteAccess) Serve(connection net.Conn, agent string) error {
	return a.serve(connection, func() error {
		defer a.agent.attach(agent)()
		return a.server.Serve(connection)
	})
}

// serve runs answer, which ends with connection, as one of the connections.
func (a *RemoteAccess) serve(connection io.Closer, answer func() error) error {
	a.mu.Lock()
	if a.closed || len(a.connections) >= maxRemoteConnections {
		a.mu.Unlock()
		return connection.Close()
	}
	a.connections[connection] = true
	a.workers.Add(1)
	a.mu.Unlock()
	defer a.workers.Done()
	defer func() { a.mu.Lock(); delete(a.connections, connection); a.mu.Unlock() }()
	return answer()
}

// Connected counts the connections from other computers.
func (a *RemoteAccess) Connected() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.connections)
}

// Close ends every connection and waits for the requests they sent.
func (a *RemoteAccess) Close() {
	a.mu.Lock()
	a.closed = true
	for connection := range a.connections {
		_ = connection.Close()
	}
	a.mu.Unlock()
	a.workers.Wait()
	a.server.waitRequests()
}

// PruneRelayBuilds removes the builds earlier desktops installed, which nothing
// else ever would. It keeps the running one and the latest other, so a desktop
// that has yet to update still finds its own.
func PruneRelayBuilds(bin, running string) {
	type build struct {
		name      string
		installed time.Time
	}
	entries, _ := os.ReadDir(bin)
	var others []build
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && entry.IsDir() && entry.Name() != running && relayDigest.MatchString(entry.Name()) {
			others = append(others, build{entry.Name(), info.ModTime()})
		}
	}
	slices.SortFunc(others, func(a, b build) int { return b.installed.Compare(a.installed) })
	for i, old := range others {
		if i > 0 {
			_ = os.RemoveAll(filepath.Join(bin, old.name))
		}
	}
}
