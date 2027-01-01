package runtime

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

type RelayEndpoint struct {
	Address string `json:"address"`
	Token   string `json:"token"`
}

// RemoteService permits only token-authenticated local attachments. The
// token never crosses application RPC; the native SSH attach process reads it.
type RemoteService struct {
	listener    net.Listener
	endpoint    RelayEndpoint
	root        string
	server      *RemoteRelayServer
	agent       *forwardedSSHAgent
	mu          sync.Mutex
	closed      bool
	connections map[net.Conn]bool
	workers     sync.WaitGroup
}

// LockRemoteService makes this process the only service of a root, waiting for
// one that is stopping. Hold it before opening the root's data and until that is
// closed: another build may migrate the data.
func LockRemoteService(ctx context.Context, root string) (func(), error) {
	if !filepath.IsAbs(root) {
		return nil, errors.New("remote service requires an absolute private root")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	if err := checkRemotePrivatePath(root, true); err != nil {
		return nil, err
	}
	for {
		unlock, err := lockRemoteService(filepath.Join(root, "service.lock"))
		if err == nil {
			return unlock, nil
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// StartRemoteService requires the root's lock.
func StartRemoteService(root string, server *RemoteRelayServer) (*RemoteService, error) {
	if !filepath.IsAbs(root) || server == nil {
		return nil, errors.New("remote service requires an absolute private root and a host")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		_ = listener.Close()
		return nil, err
	}
	service := &RemoteService{listener: listener, endpoint: RelayEndpoint{Address: listener.Addr().String(), Token: hex.EncodeToString(token)}, root: root, server: server, agent: newForwardedSSHAgent(root), connections: map[net.Conn]bool{}}
	raw, err := json.Marshal(service.endpoint)
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	temporary, err := os.CreateTemp(root, "endpoint-")
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	name := temporary.Name()
	defer func() { _ = os.Remove(name) }()
	if err = temporary.Chmod(0600); err == nil {
		_, err = temporary.Write(raw)
	}
	if err == nil {
		err = temporary.Sync()
	}
	closeErr := temporary.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(name, filepath.Join(root, "endpoint.json"))
	}
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	service.workers.Add(1)
	go service.accept()
	if executable, err := os.Executable(); err == nil {
		pruneRelayBuilds(filepath.Join(root, "bin"), filepath.Base(filepath.Dir(executable)))
	}
	return service, nil
}

// pruneRelayBuilds removes the builds earlier desktops installed, which nothing
// else ever would. It keeps the running one and the latest other, so a desktop
// that has yet to update still finds its own.
func pruneRelayBuilds(bin, running string) {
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
func (s *RemoteService) accept() {
	defer s.workers.Done()
	for {
		connection, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed || len(s.connections) >= 64 {
			s.mu.Unlock()
			_ = connection.Close()
			continue
		}
		s.connections[connection] = true
		s.workers.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.workers.Done()
			defer func() { _ = connection.Close() }()
			defer func() { s.mu.Lock(); delete(s.connections, connection); s.mu.Unlock() }()
			_ = connection.SetReadDeadline(time.Now().Add(10 * time.Second))
			header := make([]byte, 4)
			if _, err := io.ReadFull(connection, header); err != nil {
				return
			}
			length := binary.BigEndian.Uint32(header)
			if length == 0 || length > 1024 {
				return
			}
			raw := make([]byte, length)
			if _, err := io.ReadFull(connection, raw); err != nil {
				return
			}
			var attach struct {
				Kind  string `json:"kind"`
				Token string `json:"token"`
				Agent string `json:"agent"`
			}
			if json.Unmarshal(raw, &attach) != nil || attach.Kind != "relay.attach" || subtle.ConstantTimeCompare([]byte(attach.Token), []byte(s.endpoint.Token)) != 1 {
				return
			}
			_ = connection.SetReadDeadline(time.Time{})
			defer s.agent.attach(attach.Agent)()
			_ = s.server.Serve(connection)
		}()
	}
}
func (s *RemoteService) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	err := s.listener.Close()
	for connection := range s.connections {
		_ = connection.Close()
	}
	s.mu.Unlock()
	s.workers.Wait()
	s.server.waitRequests()
	// The root's lock prevents another incarnation replacing this endpoint yet.
	removeErr := os.Remove(filepath.Join(s.root, "endpoint.json"))
	if errors.Is(removeErr, os.ErrNotExist) {
		removeErr = nil
	}
	return errors.Join(err, removeErr)
}

// AttachRemoteService runs inside the SSH exec process and returns a raw
// authenticated channel. Only loopback addresses from the private endpoint are admitted.
// agent is the socket of an SSH agent the host may use until the channel ends.
func AttachRemoteService(ctx context.Context, root, agent string) (net.Conn, error) {
	if err := checkRemotePrivatePath(root, true); err != nil {
		return nil, err
	}
	path := filepath.Join(root, "endpoint.json")
	if err := checkRemotePrivatePath(path, false); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) > 4096 {
		return nil, errors.New("invalid remote endpoint")
	}
	var endpoint RelayEndpoint
	if err := json.Unmarshal(raw, &endpoint); err != nil {
		return nil, err
	}
	host, _, err := net.SplitHostPort(endpoint.Address)
	if err != nil || host != "127.0.0.1" || len(endpoint.Token) != 64 {
		return nil, errors.New("invalid remote endpoint")
	}
	if _, err := hex.DecodeString(endpoint.Token); err != nil {
		return nil, errors.New("invalid remote endpoint token")
	}
	connection, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp4", endpoint.Address)
	if err != nil {
		return nil, err
	}
	frame, err := EncodeRemoteFrame(map[string]string{"kind": "relay.attach", "token": endpoint.Token, "agent": agent})
	if err != nil {
		_ = connection.Close()
		return nil, err
	}
	_ = connection.SetWriteDeadline(time.Now().Add(10 * time.Second))
	for len(frame) > 0 {
		written, err := connection.Write(frame)
		if err != nil || written == 0 {
			_ = connection.Close()
			if err == nil {
				err = io.ErrShortWrite
			}
			return nil, err
		}
		frame = frame[written:]
	}
	_ = connection.SetWriteDeadline(time.Time{})
	return connection, nil
}
