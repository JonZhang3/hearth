package runtime

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
)

const sshAgentVariable = "SSH_AUTH_SOCK"

// forwardedSSHAgent gives the Runtime's Terminals, Agents and Git the SSH agent
// of an attached desktop. Each connection brings another socket, while the
// programs outlive connections, so they get one address that leads to the latest.
type forwardedSSHAgent struct {
	mu     sync.Mutex
	path   string
	own    string // The host's own agent, for when no desktop offers one.
	hasOwn bool
	offers []*string
	plain  int // Attached desktops that offer no agent.
}

func newForwardedSSHAgent(directory string) *forwardedSSHAgent {
	agent := &forwardedSSHAgent{path: filepath.Join(directory, "agent.sock")}
	_ = os.Remove(agent.path)
	return agent
}

// attach takes the agent of a desktop, if it offers one, until the returned
// function ends it.
func (a *forwardedSSHAgent) attach(socket string) (detach func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	// A desktop on this computer may have brought another one since.
	if own, exists := os.LookupEnv(sshAgentVariable); !exists || own != a.path {
		a.own, a.hasOwn = own, exists
	}
	info, err := os.Stat(socket)
	offer := &socket
	if filepath.IsAbs(socket) && err == nil && info.Mode()&os.ModeSocket != 0 {
		a.offers = append(a.offers, offer)
	} else {
		a.plain++
		offer = nil
	}
	a.publishLocked()
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if offer == nil {
			a.plain--
		} else {
			a.offers = slices.DeleteFunc(a.offers, func(other *string) bool { return other == offer })
		}
		a.publishLocked()
	}
}

// publishLocked decides what new programs get. The address stays theirs while
// every desktop is away, but not once only desktops without an agent are left.
func (a *forwardedSSHAgent) publishLocked() {
	if len(a.offers) > 0 {
		next := a.path + ".next"
		_ = os.Remove(next)
		if os.Symlink(*a.offers[len(a.offers)-1], next) == nil && os.Rename(next, a.path) == nil {
			_ = os.Setenv(sshAgentVariable, a.path)
		}
		return
	}
	_ = os.Remove(a.path)
	if a.plain == 0 {
		return
	}
	if a.hasOwn {
		_ = os.Setenv(sshAgentVariable, a.own)
	} else {
		_ = os.Unsetenv(sshAgentVariable)
	}
}
