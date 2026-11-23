package runtime

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// OpenSSHLaunchArgs applies the same trust policy to exec and direct-tcpip
// channels. A non-nil override, including an empty slice, replaces target args.
func OpenSSHLaunchArgs(target SSHExecutionTarget, config c.SSHResolvedConfig, trustPath, command string, forwarding, override []string) []string {
	return openSSHArgs([]string{"-o", "ControlMaster=no", "-o", "ControlPath=none"}, target, config, trustPath, command, forwarding, override)
}

// OpenSSHMasterArgs starts the private ControlMaster that authenticates once for
// every later channel. It keeps the exec trust policy and target arguments.
func OpenSSHMasterArgs(target SSHExecutionTarget, config c.SSHResolvedConfig, trustPath, socket string) []string {
	control := []string{"-o", "ControlMaster=yes", "-o", "ControlPath=" + quoteSSHOptionPath(socket), "-o", "ControlPersist=no"}
	return openSSHArgs(control, target, config, trustPath, "", []string{"-N"}, nil)
}

// OpenSSHMuxArgs opens a channel through an authenticated master only. `-F none`
// keeps user configuration out, BatchMode forbids prompts, and ProxyCommand=false
// fails closed instead of dialing the host when the master has gone away.
func OpenSSHMuxArgs(socket, command string, forwarding []string) []string {
	args := []string{"-T", "-F", "none", "-o", "ControlMaster=no", "-o", "ControlPath=" + quoteSSHOptionPath(socket), "-o", "BatchMode=yes", "-o", "ProxyCommand=false"}
	args = append(args, forwarding...)
	args = append(args, "--", "hearth-mux")
	if command != "" {
		args = append(args, command)
	}
	return args
}

// OpenSSH expands % tokens in ControlPath and UserKnownHostsFile and splits
// unquoted whitespace, so file paths are quoted with % escaped.
func quoteSSHOptionPath(path string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%").Replace(path) + `"`
}

func openSSHArgs(control []string, target SSHExecutionTarget, config c.SSHResolvedConfig, trustPath, command string, forwarding, override []string) []string {
	paths := []string{}
	seen := map[string]bool{}
	for i, path := range append([]string{trustPath}, config.UserKnownHostsFiles...) {
		if (i > 0 && path == "none") || seen[path] {
			continue
		}
		seen[path] = true
		paths = append(paths, quoteSSHOptionPath(path))
	}
	strict := "ask"
	if value := strings.ToLower(config.StrictHostKeyChecking); value == "yes" || value == "true" {
		strict = "yes"
	}
	args := append([]string{"-T"}, control...)
	args = append(args, "-o", "ServerAliveInterval=10", "-o", "ServerAliveCountMax=3", "-o", "StrictHostKeyChecking="+strict, "-o", "UserKnownHostsFile="+strings.Join(paths, " "))
	args = append(args, forwarding...)
	if override != nil {
		args = append(args, override...)
	} else {
		args = append(args, BuildSystemSSHArgs(target)[1:]...)
	}
	if command != "" {
		args = append(args, command)
	}
	return args
}

// OpenSSHForwardArgs validates the destination before a child or prompt exists.
func OpenSSHForwardArgs(host string, port int) ([]string, error) {
	if host == "" || strings.ContainsAny(host, "\r\n\x00") || port < 1 || port > 65535 {
		return nil, errors.New("Invalid SSH forwarding destination.")
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return []string{"-W", host + ":" + strconv.Itoa(port)}, nil
}

// openSSHSecrets belongs to one transport, never to a persisted target. Keep
// prompts outside the lock; an answer arriving after Close must not revive it.
type openSSHSecrets struct {
	mu     sync.Mutex
	closed bool
	values map[string]string
}

// A repeated prompt from the same OpenSSH process means its previous answer
// was rejected. Other channels may still reuse a successful answer.
func (s *openSSHSecrets) childPrompt(ask func(context.Context, SSHQuestion) (string, error)) func(context.Context, SSHQuestion) (string, error) {
	var mu sync.Mutex
	seen := map[string]bool{}
	var declined error
	return func(ctx context.Context, q SSHQuestion) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if declined != nil {
			return "", declined
		}
		if q.Kind == "password" || q.Kind == "passphrase" {
			if seen[q.Message] {
				s.mu.Lock()
				delete(s.values, q.Message)
				s.mu.Unlock()
			}
			seen[q.Message] = true
		}
		value, err := s.ask(ctx, q, ask)
		if err != nil {
			declined = err
		}
		return value, err
	}
}

func (s *openSSHSecrets) ask(ctx context.Context, question SSHQuestion, ask func(context.Context, SSHQuestion) (string, error)) (string, error) {
	if question.Kind != "password" && question.Kind != "passphrase" {
		return ask(ctx, question)
	}
	s.mu.Lock()
	value, found := s.values[question.Message]
	s.mu.Unlock()
	if found {
		return value, nil
	}
	value, err := ask(ctx, question)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	if !s.closed {
		if s.values == nil {
			s.values = map[string]string{}
		}
		s.values[question.Message] = value
	}
	s.mu.Unlock()
	return value, nil
}

// Failed remote commands also invalidate cached authentication, matching the
// original child-exit rule. Successful commands retain it for later channels.
func (s *openSSHSecrets) childExited(success bool) {
	if success {
		return
	}
	s.mu.Lock()
	clear(s.values)
	s.mu.Unlock()
}

func (s *openSSHSecrets) close() {
	s.mu.Lock()
	s.closed = true
	clear(s.values)
	s.mu.Unlock()
}
