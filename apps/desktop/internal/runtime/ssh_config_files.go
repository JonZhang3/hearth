package runtime

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// SSHIncludeGlob expands a pattern using the host filesystem. It must follow
// Node's glob semantics; callers cannot substitute shell expansion.
type SSHIncludeGlob func(string) ([]string, error)

// ReadExpandedSSHConfig implements the original bounded, lexical Include graph.
// Glob expansion is a required dependency so incomplete wildcard support cannot
// silently drop imported hosts. No config directive is executed during discovery.
// A missing config names no hosts, while one that cannot be read is an error.
func ReadExpandedSSHConfig(root, home string, glob SSHIncludeGlob) (string, error) {
	if glob == nil {
		panic("SSH Include discovery requires a native glob implementation")
	}
	if root == "" {
		root = filepath.Join(home, ".ssh", "config")
	}
	visited := map[string]bool{}
	total := 0
	var visit func(string, int) (string, error)
	visit = func(path string, depth int) (string, error) {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return "", nil
		}
		if depth > 16 || len(visited) >= 128 || visited[absolute] {
			return "", nil
		}
		visited[absolute] = true
		unreadable := func(err error) error {
			if depth > 0 || errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return sshPromptError("SSH_CONFIG_UNREADABLE", "The SSH config could not be read.")
		}
		file, err := os.Open(absolute)
		if err != nil {
			return "", unreadable(err)
		}
		// Only bytes relevant to the original aggregate bound need allocation.
		raw, readErr := io.ReadAll(io.LimitReader(file, int64(1024*1024-total+1)))
		_ = file.Close()
		if readErr != nil {
			return "", unreadable(readErr)
		}
		total += len(raw)
		if total > 1024*1024 {
			return "", sshPromptError("SSH_CONFIG_TOO_LARGE", "SSH config exceeds the safe read limit.")
		}
		output := []string{}
		for _, line := range strings.Split(strings.ToValidUTF8(string(raw), "�"), "\n") {
			line = strings.TrimSuffix(line, "\r")
			trimmed := strings.Trim(line, sshWhitespace)
			split := strings.IndexFunc(trimmed, func(ch rune) bool { return strings.ContainsRune(sshWhitespace, ch) })
			if split <= 0 || !strings.EqualFold(trimmed[:split], "include") {
				output = append(output, line)
				continue
			}
			remainder := strings.Trim(trimmed[split:], sshWhitespace)
			if remainder == "" {
				output = append(output, line)
				continue
			}
			for _, pattern := range splitSSHArguments(remainder) {
				expanded := expandSSHHome(pattern, home)
				if !filepath.IsAbs(expanded) {
					expanded = filepath.Join(filepath.Dir(absolute), expanded)
				}
				paths := []string{expanded}
				if strings.ContainsAny(expanded, "*?[]") {
					paths, err = glob(expanded)
					if err != nil {
						return "", err
					}
					sort.Slice(paths, func(i, j int) bool { return sshUTF16Less(paths[i], paths[j]) })
				}
				for _, included := range paths {
					contents, err := visit(included, depth+1)
					if err != nil {
						return "", err
					}
					output = append(output, contents)
				}
			}
		}
		return strings.Join(output, "\n"), nil
	}
	return visit(root, 0)
}
func sshUTF16Less(a, b string) bool {
	x, y := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] != y[i] {
			return x[i] < y[i]
		}
	}
	return len(x) < len(y)
}

// sshDefaultUsername is the user OpenSSH signs in as when the config names none.
// Windows puts the computer's name before a local account, which OpenSSH drops.
func sshDefaultUsername() string {
	if value, err := user.Current(); err == nil {
		if owner, name, found := strings.Cut(value.Username, `\`); found && strings.EqualFold(owner, os.Getenv("COMPUTERNAME")) {
			return name
		}
		return value.Username
	}
	if value := os.Getenv("USER"); value != "" {
		return value
	}
	if value := os.Getenv("USERNAME"); value != "" {
		return value
	}
	return "unknown"
}

// SSHConfigDiscovery binds filesystem reading to inventory parsing. Keep a
// single instance with the original config path for listing and explicit import.
type SSHConfigDiscovery struct {
	ConfigPath string
	Glob       SSHIncludeGlob
}

// NewSSHConfigDiscovery binds the native matcher; an empty path selects the
// user's standard config. Alternate readers remain injectable for fixtures.
func NewSSHConfigDiscovery(configPath string) SSHConfigDiscovery {
	return SSHConfigDiscovery{ConfigPath: configPath, Glob: NativeSSHIncludeGlob}
}

func (d SSHConfigDiscovery) Discover(existing []c.SSHTarget) ([]c.SSHConfigHostSummary, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	contents, err := ReadExpandedSSHConfig(d.ConfigPath, home, d.Glob)
	if err != nil {
		return nil, err
	}
	return DiscoverSSHHostsInExpandedConfig(contents, home, sshDefaultUsername(), existing), nil
}
func (m *SSHTargetManager) ListConfigHosts(discovery SSHConfigDiscovery, query string) (*c.SSHConfigHostListResult, error) {
	existing, err := m.List()
	if err != nil {
		return nil, err
	}
	hosts, err := discovery.Discover(existing)
	if err != nil {
		return nil, err
	}
	return FilterSSHConfigHosts(hosts, query)
}
func (m *SSHTargetManager) ImportConfig(discovery SSHConfigDiscovery, aliases []string) (*c.SSHTargetImportResult, error) {
	return m.ImportConfigWithReservation(discovery, aliases, nil)
}

// ImportConfigWithReservation reserves only the existing profiles that would change, before the first write.
// One that is in use keeps its settings and does not stop the other hosts.
func (m *SSHTargetManager) ImportConfigWithReservation(discovery SSHConfigDiscovery, aliases []string, reserve func(string) (func(), error)) (*c.SSHTargetImportResult, error) {
	existing, err := m.List()
	if err != nil {
		return nil, err
	}
	hosts, err := discovery.Discover(existing)
	if err != nil {
		return nil, err
	}
	return m.importDiscoveredConfig(hosts, aliases, reserve)
}
