package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/remotecontrol"
	r "github.com/JonZhang3/hearth/apps/runtime/internal/runtime"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/deployment"
	"github.com/JonZhang3/hearth/internal/hearthconfig"
	"github.com/JonZhang3/hearth/shared/nearby"
	"github.com/JonZhang3/hearth/shared/relaylink"
	"github.com/pelletier/go-toml/v2"
)

// remoteControl connects the devices that control this computer and the
// computers that it controls to the rest of the Runtime.
type remoteControl struct {
	targets *r.SSHTargetManager
	service *remotecontrol.Service // Nil if its file cannot be read.
	failure error
}

// open starts remote control. remote answers the devices.
func (m *remoteControl) open(root string, storage *r.SQLiteStorage, remote *r.RemoteAccess, terminals *r.TerminalService, events *r.RuntimeEventBus) error {
	ownsFolder := func(folder string) bool {
		projects, err := storage.ListProjects()
		if err != nil {
			return false
		}
		for _, project := range projects {
			for _, worktree := range project.Worktrees {
				if worktree.Path == folder && r.AssertLocalWorktree(storage, worktree.ID) == nil {
					return true
				}
			}
		}
		return false
	}
	m.service, m.failure = remotecontrol.Open(remotecontrol.Options{
		File: filepath.Join(root, "remote-control.json"), Name: computerName(),
		Relay: func() string { return relayAddress(root) },
		Port:  func() int { return directPort(root) },
		Serve: func(device, kind string, connection io.ReadWriteCloser, maxFileBytes int64) {
			if kind == "" {
				remote.ServeComputer(device, connection, maxFileBytes, ownsFolder)
			} else {
				remote.ServePhone(device, connection, maxFileBytes)
			}
		},
		Removed: func(device string) {
			if err := terminals.CloseDeviceTerminals(device); err != nil {
				log.Printf("Terminals of a removed device: %v", err)
			}
		},
		Changed: func() { _, _ = events.Publish(c.RuntimeEvent{Type: c.RemoteControlChanged}) },
	})
	return m.failure
}

func (m *remoteControl) close() {
	if m.service != nil {
		m.service.Close()
	}
}

// enabled reports whether other devices may connect to this computer.
func (m *remoteControl) enabled() bool {
	return m.service != nil && m.service.State().Enabled
}

func (m *remoteControl) wake() {
	if m.service != nil {
		m.service.Wake()
	}
}

// dial connects to a computer that this one controls.
func (m *remoteControl) dial(ctx context.Context, computer c.PairedComputer) (io.ReadWriteCloser, error) {
	if m.service == nil {
		return nil, m.unavailable()
	}
	connection, err := m.service.Dial(ctx, computer)
	if err != nil {
		return nil, err
	}
	return &seenConnection{connection, func() { m.service.Reached(computer.Key) }}, nil
}

// seenConnection notes at its end that the computer was there until now. Its
// owner closes it once.
type seenConnection struct {
	io.ReadWriteCloser
	seen func()
}

func (s *seenConnection) Close() error {
	s.seen()
	return s.ReadWriteCloser.Close()
}

func (m *remoteControl) unavailable() error {
	message := "Remote control is not available."
	if m.failure != nil {
		message = m.failure.Error()
	}
	return &c.RuntimeError{Code: "REMOTE_CONTROL_UNAVAILABLE", Message: message}
}

func (m *remoteControl) handle(ctx context.Context, request c.Request) (any, error) {
	if m.service == nil {
		if request.Method == c.RemoteControlGetMethod {
			return c.RemoteControlState{Devices: []c.RemoteControlDevice{}}, nil
		}
		return nil, m.unavailable()
	}
	decode := func(input any) error { return json.Unmarshal(request.Params, input) }
	switch request.Method {
	case c.RemoteControlGetMethod:
		return m.service.State(), nil
	case c.RemoteControlUpdateMethod:
		var input c.RemoteControlUpdate
		if err := decode(&input); err != nil {
			return nil, err
		}
		if err := m.service.Update(input); err != nil {
			return nil, err
		}
		return m.service.State(), nil
	case c.RemoteControlPairMethod:
		var input c.RemoteControlStartPairing
		if err := decode(&input); err != nil {
			return nil, err
		}
		if err := m.service.StartPairing(ctx, input.Scan); err != nil {
			return nil, err
		}
		return m.service.State(), nil
	case c.RemoteControlAnswerMethod:
		var input c.RemoteControlAnswer
		if err := decode(&input); err != nil {
			return nil, err
		}
		return nil, m.service.Answer(input)
	case c.RemoteControlCancelMethod:
		m.service.CancelPairing()
		return nil, nil
	case c.RemoteControlRemoveMethod:
		id, err := c.ParseSSHConnectionID(request.Params)
		if err != nil {
			return nil, err
		}
		return nil, m.service.Remove(id)
	case c.RemoteControlJoinMethod:
		var input c.RemoteControlCode
		if err := decode(&input); err != nil {
			return nil, err
		}
		joined, err := m.service.Join(ctx, input.Code, input.Address)
		if err != nil {
			return nil, err
		}
		return m.targets.AddComputer(joined.Name, joined.PairedComputer)
	case c.RemoteControlCancelJoinMethod:
		m.service.CancelJoin()
		return nil, nil
	case c.RemoteControlComputersMethod:
		return m.computers(ctx)
	}
	return nil, &c.RuntimeError{Code: "METHOD_NOT_FOUND", Message: "Unsupported remote control method."}
}

// onlineLimit bounds asking for the computers, so that an unreachable one does
// not hold up the list.
const onlineLimit = 8 * time.Second

// computers lists those that this computer controls, and which are online.
func (m *remoteControl) computers(ctx context.Context) ([]c.PairedComputerStatus, error) {
	targets, err := m.targets.List()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, onlineLimit)
	defer cancel()
	result := []c.PairedComputerStatus{}
	var known []c.PairedComputer
	for _, target := range targets {
		if target.Computer != nil {
			result = append(result, c.PairedComputerStatus{ID: target.ID, Name: target.Label, LastSeenAt: m.service.LastReached(target.Computer.Key)})
			known = append(known, *target.Computer)
		}
	}
	var asked sync.WaitGroup
	for i, computer := range known {
		asked.Go(func() { result[i].Online = m.service.Online(ctx, computer) })
	}
	asked.Wait()
	return result, nil
}

// remoteControlConfig is what a user may set in config.toml. The port is where
// devices in the same network connect, and zero takes none:
//
//	[remote_control]
//	relay = "https://relay.example.com"
//	port = 7483
type remoteControlConfig struct {
	Relay string `toml:"relay"`
	Port  *int   `toml:"port"`
}

func readRemoteControlConfig(root string) remoteControlConfig {
	var config struct {
		RemoteControl remoteControlConfig `toml:"remote_control"`
	}
	if raw, err := hearthconfig.Read(filepath.Join(root, "config.toml")); err != nil || toml.Unmarshal(raw, &config) != nil {
		return remoteControlConfig{}
	}
	return config.RemoteControl
}

// relayAddress returns the relay that the user names, or else that of this build.
func relayAddress(root string) string {
	relay := readRemoteControlConfig(root).Relay
	if relay == "" {
		return deployment.RelayURL
	}
	if _, err := relaylink.ParseRelay(relay); err != nil {
		log.Printf("config.toml: %v", err)
		return "" // Not the other relay, which the user did not want.
	}
	return strings.TrimSuffix(relay, "/")
}

// directPort returns where devices in the same network connect.
func directPort(root string) int {
	port := readRemoteControlConfig(root).Port
	switch {
	case port == nil:
		return nearby.Port
	case *port < 0 || *port > 65535:
		log.Printf("config.toml: %d is not a port", *port)
		return 0
	}
	return *port
}

// computerName is what the system calls this computer.
func computerName() string {
	if goruntime.GOOS == "darwin" {
		// The network name has no spaces and may change with the network.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if name, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--get", "ComputerName").Output(); err == nil && len(strings.TrimSpace(string(name))) > 0 {
			return strings.TrimSpace(string(name))
		}
	}
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "Hearth"
	}
	return strings.TrimSuffix(name, ".local")
}
