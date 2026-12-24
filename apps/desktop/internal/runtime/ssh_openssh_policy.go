package runtime

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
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

// openSSHTrustArgs keeps confirmed host keys in Hearth's own file and asks
// about unknown ones.
func openSSHTrustArgs(config c.SSHResolvedConfig, trustPath string) []string {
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
	return []string{"-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=3", "-o", "StrictHostKeyChecking=" + strict, "-o", "UserKnownHostsFile=" + strings.Join(paths, " ")}
}

// openSSHConnectTimeout bounds how long ssh waits for a host to answer. Behind a
// jump host or proxy command that includes the time a person takes to sign in
// there, which has limits of its own; this one only ends a proxy that hangs.
func openSSHConnectTimeout(proxied bool) []string {
	seconds := "15"
	if proxied {
		seconds = "900"
	}
	return []string{"-o", "ConnectTimeout=" + seconds}
}

// sshForwardsAgent follows the choice made for a host in Hearth. Without one, an
// imported host keeps what the person's own configuration says.
func sshForwardsAgent(target c.SSHTarget, config c.SSHResolvedConfig) bool {
	if target.ForwardAgent != nil {
		return *target.ForwardAgent
	}
	return target.Source == "ssh-config" && config.ForwardAgent
}

func openSSHAgentArgs(forwards bool) []string {
	return []string{"-o", "ForwardAgent=" + sshYesNo(forwards)}
}

func sshProxied(target c.SSHTarget, config c.SSHResolvedConfig) bool {
	return slices.ContainsFunc([]*string{target.ProxyJump, target.ProxyCommand, config.ProxyJump, config.ProxyCommand}, func(proxy *string) bool {
		return proxy != nil && *proxy != "" && *proxy != "none"
	})
}

func openSSHArgs(control []string, target SSHExecutionTarget, config c.SSHResolvedConfig, trustPath, command string, forwarding, override []string) []string {
	args := append([]string{"-T"}, control...)
	// The person's configuration may have these for their own sessions. Its
	// forwards would fail while such a session holds the ports, and its command
	// would run in place of Hearth's or conflict with it.
	args = append(args, "-o", "ClearAllForwardings=yes", "-o", "RemoteCommand=none")
	args = append(args, openSSHTrustArgs(config, trustPath)...)
	if config.ConnectTimeout == nil { // Otherwise ssh applies the person's own.
		args = append(args, openSSHConnectTimeout(sshProxied(target.Target, config))...)
	}
	args = append(args, forwarding...)
	if override != nil {
		args = append(args, override...)
	} else {
		if forwards := sshForwardsAgent(target.Target, config); !forwards || !config.ForwardAgent {
			args = append(args, openSSHAgentArgs(forwards)...) // Otherwise the person's own names the agent.
		}
		args = append(args, BuildSystemSSHArgs(target)[1:]...)
	}
	if jump := target.Target.ProxyJump; jump != nil && *jump != "" && *jump != "none" {
		if options := sshJumpOptions(target, config, trustPath); options != nil {
			if command, err := sshJumpCommand(*jump, options); err == nil {
				if i := slices.Index(args, "-J"); i >= 0 {
					args = slices.Replace(args, i, i+2, "-o", "ProxyCommand="+command)
				}
			}
		}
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
				q.Rejected = true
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

// A sign-in that failed invalidates cached authentication. Others retain it for
// later channels.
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

// sshJumpOptions gives the jump hosts of a manual profile that profile's own
// key and trust: OpenSSH hands its jump processes nothing but a configuration
// file, so they would use the person's own and record trust there. An imported
// profile returns nothing, as its jump hosts belong to that configuration.
func sshJumpOptions(target SSHExecutionTarget, config c.SSHResolvedConfig, trustPath string) []string {
	value := target.Target
	if value.Source == "ssh-config" {
		return nil
	}
	options := append([]string{"-T", "-F", "none"}, openSSHTrustArgs(config, trustPath)...)
	if value.IdentityFile != nil && *value.IdentityFile != "" {
		options = append(options, "-i", *value.IdentityFile)
	}
	if value.IdentityAgent != nil && *value.IdentityAgent != "" {
		options = append(options, "-o", "IdentityAgent="+*value.IdentityAgent)
	}
	return options
}

var sshJumpAddress = regexp.MustCompile(`^(?:([a-zA-Z0-9._-]+)@)?(\[[0-9a-fA-F:]+\]|[A-Za-z0-9._-]+)(?::([0-9]+))?$`)

// sshJumpCommand is the ProxyCommand that reaches a host through route. OpenSSH
// applies -F to its own jump processes, which this replaces. options go to
// every hop; without them the hops keep the person's configuration.
func sshJumpCommand(route string, options []string) (string, error) {
	hops := strings.Split(route, ",")
	last := len(hops) - 1
	m := sshJumpAddress.FindStringSubmatch(hops[last])
	if m == nil {
		return "", errors.New("invalid SSH jump host")
	}
	args := slices.Clone(options)
	if options != nil {
		args = append(args, openSSHConnectTimeout(last > 0)...)
	}
	if last > 0 {
		earlier := strings.Join(hops[:last], ",")
		inner, err := sshJumpCommand(earlier, options)
		if err != nil {
			return "", err
		}
		if options == nil {
			args = append(args, "-J", earlier)
		} else {
			args = append(args, "-o", "ProxyCommand="+inner)
		}
	}
	// The process this command starts expands these; the one that runs the
	// command expands only the forwarding destination.
	for i := range args {
		args[i] = strings.ReplaceAll(args[i], "%", "%%")
	}
	args = append([]string{FindSystemSSH(), "-W", "[%h]:%p"}, args...)
	if m[1] != "" {
		args = append(args, "-l", m[1])
	}
	if m[3] != "" {
		args = append(args, "-p", m[3])
	}
	args = append(args, "--", strings.Trim(m[2], "[]"))
	for i, arg := range args {
		if runtime.GOOS == "windows" {
			args[i] = strconv.Quote(filepath.ToSlash(arg))
		} else {
			args[i] = posixQuote(arg)
		}
	}
	return strings.Join(args, " "), nil
}
