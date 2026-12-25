package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// SSHHostKeyRenewal has a person confirm the key that the host recorded as name
// now presents, and only then replaces the one Hearth trusted.
type SSHHostKeyRenewal func(ctx context.Context, target SSHExecutionTarget, config c.SSHResolvedConfig, trustPath, name string, ask func(context.Context, SSHQuestion) (string, error)) error

// sshHostKeyChange is a refused connection to a host whose key is not the one
// trusted before. It can be a jump host rather than the host being connected.
type sshHostKeyChange struct {
	error
	name string // As known_hosts records it.
	file string // Where OpenSSH would record the key now presented.
}

func (e *sshHostKeyChange) Unwrap() error { return e.error }

var (
	sshChangedHost = regexp.MustCompile(`(?m)^Host key for (\S+) has changed`)
	sshChangedFile = regexp.MustCompile(`(?m)^Add correct host key in (.+) to get rid of this message\.\r?$`)
)

func changedSSHHostKey(diagnostic string) error {
	change := &sshHostKeyChange{error: sshPromptError("SSH_HOST_KEY_CHANGED", "The SSH host key changed.")}
	if match := sshChangedHost.FindStringSubmatch(diagnostic); match != nil {
		change.name = match[1]
	}
	if match := sshChangedFile.FindStringSubmatch(diagnostic); match != nil {
		change.file = sshLogBytes(match[1])
	}
	return change
}

// renewable reports whether Hearth's own trust decides this connection. The
// jump hosts of an imported profile follow the person's files instead.
func (e *sshHostKeyChange) renewable(trustPath string) bool {
	// OpenSSH prints the first 100 bytes of the path.
	return e.name != "" && e.file != "" && (e.file == trustPath || len(e.file) == 100 && strings.HasPrefix(trustPath, e.file))
}

// OpenSSHHostKeyRenewal asks OpenSSH for the key in a connection of its own,
// which ends before any sign-in to the host. Its trust is a copy without the
// old key, so declining, or a failure, leaves the real one as it was.
func OpenSSHHostKeyRenewal(helper string) SSHHostKeyRenewal {
	return func(ctx context.Context, target SSHExecutionTarget, config c.SSHResolvedConfig, trustPath, name string, ask func(context.Context, SSHQuestion) (string, error)) error {
		ctx, cancel := context.WithTimeout(ctx, 180*time.Second)
		defer cancel()
		// Without the old key OpenSSH asks as if the host were new. Every other
		// line stays: a revoked key must still be refused.
		global := config.GlobalKnownHostsFiles
		if len(global) == 0 {
			global = []string{"/etc/ssh/ssh_known_hosts", "/etc/ssh/ssh_known_hosts2"}
		}
		var known []string
		for _, path := range slices.Concat([]string{trustPath}, config.UserKnownHostsFiles, global) {
			lines, err := knownHostsWithout(path, name)
			if err != nil {
				return err
			}
			known = append(known, lines...)
		}
		dir, err := os.MkdirTemp("", "hearth-trust-")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		path := filepath.Join(dir, "known_hosts")
		if err := writeKnownHosts(path, known); err != nil {
			return err
		}
		config.UserKnownHostsFiles, config.StrictHostKeyChecking = nil, "ask"
		options := []string{"-o", "PreferredAuthentications=none", "-o", "GlobalKnownHostsFile=" + os.DevNull, "-o", "UpdateHostKeys=no"}
		probe, err := NewOpenSSHTransport(target, config, path, helper, func(ctx context.Context, question SSHQuestion) (string, error) {
			question.Changed = question.Kind == "host-key" && strings.Contains(question.Message, "'"+name+" (")
			return ask(ctx, question)
		}, append(options, BuildSystemSSHArgs(target)[1:]...))
		if err != nil {
			return err
		}
		defer probe.Close()
		_, failure := relayCommand(ctx, probe, "exit", nil)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		presented, err := readSSHKnownHosts(path)
		if err != nil {
			return err
		}
		var added []string
		confirmed := false
		for _, line := range knownHostsLines(presented) {
			if !slices.Contains(known, line) {
				added = append(added, line)
				confirmed = confirmed || knownHostsLineNames(line, name)
			}
		}
		if !confirmed {
			// Refusing the sign-in is how this connection ends, so without a
			// confirmed key something stopped it earlier.
			if failure == nil {
				return sshPromptError("SSH_HOST_KEY_REJECTED", "The SSH host key was not accepted.")
			}
			if isSSHCode(failure, "SSH_CONNECTION_FAILED") {
				return openSSHFailure(failure.Error())
			}
			return failure
		}
		return replaceKnownHost(trustPath, name, added)
	}
}

var knownHostsWrites sync.Mutex

// replaceKnownHost trusts the added keys in place of those trusted for name. It
// reads the file again: while the person decided, another host may have been
// trusted, and its key must stay.
func replaceKnownHost(path, name string, added []string) error {
	knownHostsWrites.Lock()
	defer knownHostsWrites.Unlock()
	lines, err := knownHostsWithout(path, name)
	if err != nil {
		return err
	}
	for _, line := range added {
		if !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	return writeKnownHosts(path, lines)
}

func knownHostsLines(content string) []string {
	return slices.DeleteFunc(strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n"), func(line string) bool { return strings.TrimSpace(line) == "" })
}

// knownHostsLineNames reports whether a line trusts a key for name. A line with
// a marker revokes a key or names an authority, so it does not.
func knownHostsLineNames(line, name string) bool {
	fields := strings.Fields(line)
	return len(fields) >= 3 && !strings.HasPrefix(fields[0], "#") && !strings.HasPrefix(fields[0], "@") && sshHostsMatch(fields[0], name)
}

func knownHostsWithout(path, name string) ([]string, error) {
	content, err := readSSHKnownHosts(path)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(knownHostsLines(content), func(line string) bool { return knownHostsLineNames(line, name) }), nil
}

// writeKnownHosts replaces the file at once, so a crash cannot lose the trust
// of every other host.
func writeKnownHosts(path string, lines []string) (err error) {
	file, err := os.CreateTemp(filepath.Dir(path), "known_hosts-*") // Private from the start.
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	content := ""
	if len(lines) > 0 {
		content = strings.Join(lines, "\n") + "\n"
	}
	_, err = file.WriteString(content)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
