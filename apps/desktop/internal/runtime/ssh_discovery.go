package runtime

import (
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"math"
	"strings"
)

type parsedSSHHost struct {
	alias                                                     string
	hostname, username, identityFile, proxyCommand, proxyJump *string
	port                                                      *int
}

func parseNamedSSHHosts(contents, home string) []*parsedSSHHost {
	hosts := []*parsedSSHHost{}
	current := []*parsedSSHHost{}
	for _, raw := range strings.Split(contents, "\n") {
		chars := []rune(raw)
		for i, ch := range chars {
			if ch == '#' && i > 0 && strings.ContainsRune(sshWhitespace, chars[i-1]) {
				raw = string(chars[:i])
				break
			}
		}
		line := strings.Trim(raw, sshWhitespace)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.FieldsFunc(line, func(ch rune) bool { return strings.ContainsRune(sshWhitespace, ch) })
		keyword := strings.ToLower(parts[0])
		value := strings.Trim(line[len(parts[0]):], sshWhitespace)
		if keyword == "host" {
			current = nil
			for _, alias := range parts[1:] {
				if !strings.HasPrefix(alias, "!") && !strings.ContainsAny(alias, "*?[]") {
					host := &parsedSSHHost{alias: alias}
					current = append(current, host)
					hosts = append(hosts, host)
				}
			}
			continue
		}
		for _, host := range current {
			switch keyword {
			case "hostname":
				if host.hostname == nil {
					v := value
					host.hostname = &v
				}
			case "user":
				if host.username == nil {
					v := value
					host.username = &v
				}
			case "port":
				n := sshNumber(value)
				if host.port == nil && n >= 1 && n <= 65535 && math.Trunc(n) == n {
					v := int(n)
					host.port = &v
				}
			case "identityfile":
				if host.identityFile == nil {
					v := expandSSHHome(value, home)
					host.identityFile = &v
				}
			case "proxycommand":
				if host.proxyCommand == nil {
					v := value
					host.proxyCommand = &v
				}
			case "proxyjump":
				if host.proxyJump == nil {
					v := value
					host.proxyJump = &v
				}
			}
		}
	}
	return hosts
}

// DiscoverSSHHostsInExpandedConfig implements the source's discovery semantics,
// not effective OpenSSH matching. The bounded Include reader supplies contents;
// actual connection configuration is always separately resolved by ssh -G.
func DiscoverSSHHostsInExpandedConfig(contents, home, defaultUsername string, existing []c.SSHTarget) []c.SSHConfigHostSummary {
	imported := map[string]bool{}
	for _, target := range existing {
		if target.Source == "ssh-config" && target.ConfigHost != nil {
			imported[strings.ToLower(*target.ConfigHost)] = true
		}
	}
	positions := map[string]int{}
	unique := []*parsedSSHHost{}
	for _, host := range parseNamedSSHHosts(contents, home) {
		key := strings.ToLower(host.alias)
		if index, exists := positions[key]; exists {
			unique[index] = host
		} else {
			positions[key] = len(unique)
			unique = append(unique, host)
		}
	}
	result := []c.SSHConfigHostSummary{}
	nonempty := func(value *string) *string {
		if value != nil && *value != "" {
			return value
		}
		return nil
	}
	for _, host := range unique {
		value := c.SSHConfigHostSummary{Alias: host.alias, Hostname: host.alias, Port: 22, Username: defaultUsername, IdentityFile: nonempty(host.identityFile), ProxyCommand: nonempty(host.proxyCommand), ProxyJump: nonempty(host.proxyJump), AlreadyImported: imported[strings.ToLower(host.alias)]}
		if host.hostname != nil {
			value.Hostname = *host.hostname
		}
		if host.username != nil {
			value.Username = *host.username
		}
		if host.port != nil {
			value.Port = *host.port
		}
		result = append(result, value)
	}
	return result
}
func FilterSSHConfigHosts(discovered []c.SSHConfigHostSummary, query string) (*c.SSHConfigHostListResult, error) {
	query = strings.ToLower(strings.Trim(query, sshWhitespace))
	result := c.SSHConfigHostListResult{Hosts: []c.SSHConfigHostSummary{}, TotalHostCount: len(discovered)}
	for _, host := range discovered {
		if query != "" && !strings.Contains(strings.ToLower(host.Alias), query) && !strings.Contains(strings.ToLower(host.Hostname), query) && !strings.Contains(strings.ToLower(host.Username), query) {
			continue
		}
		result.MatchCount++
		if len(result.Hosts) < 100 {
			result.Hosts = append(result.Hosts, host)
		}
	}
	result.HasMore = result.MatchCount > len(result.Hosts)
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return c.ParseSSHConfigHostListResult(raw)
}

// ImportDiscoveredConfig applies the original explicit-import policy. Discovery
// must complete first; parse/read failures must not turn into an empty success.
// Import is intentionally incremental, matching the original update/add loop.
func (m *SSHTargetManager) ImportDiscoveredConfig(hosts []c.SSHConfigHostSummary, aliases []string) ([]c.SSHTarget, error) {
	return m.importDiscoveredConfig(hosts, aliases, nil)
}
func (m *SSHTargetManager) importDiscoveredConfig(hosts []c.SSHConfigHostSummary, aliases []string, reserve func(string) (func(), error)) ([]c.SSHTarget, error) {
	// Serialize alias lookup and upsert so overlapping imports retain a single profile ID.
	m.mu.Lock()
	defer m.mu.Unlock()
	selected := map[string]bool{}
	for _, alias := range aliases {
		selected[strings.ToLower(alias)] = true
	}
	existing, err := m.List()
	if err != nil {
		return nil, err
	}
	byAlias := make(map[string]string)
	for _, target := range existing {
		if target.Source == "ssh-config" && target.ConfigHost != nil {
			alias := strings.ToLower(*target.ConfigHost)
			if byAlias[alias] == "" {
				byAlias[alias] = target.ID
			}
		}
	}
	var imports []c.SSHConfigHostSummary
	for _, host := range hosts {
		alias := strings.ToLower(host.Alias)
		if len(selected) > 0 && !selected[alias] {
			continue
		}
		if id := byAlias[alias]; id != "" && reserve != nil {
			release, err := reserve(id)
			if err != nil {
				return nil, err
			}
			defer release()
		}
		imports = append(imports, host)
	}
	result := make([]c.SSHTarget, 0, len(imports))
	for _, host := range imports {
		id := byAlias[strings.ToLower(host.Alias)]
		value := c.SSHTargetFields{Label: host.Alias, Source: "ssh-config", ConfigHost: &host.Alias, Host: host.Hostname, Port: host.Port, Username: host.Username, IdentityFile: host.IdentityFile, ProxyCommand: host.ProxyCommand, ProxyJump: host.ProxyJump}
		var saved *c.SSHTarget
		if id == "" {
			saved, err = m.Add(value)
		} else {
			raw, encodeErr := json.Marshal(value)
			if encodeErr != nil {
				return nil, encodeErr
			}
			patch, parseErr := c.ParseSSHTargetUpdate(raw)
			if parseErr != nil {
				return nil, parseErr
			}
			// The alias identifies the config entry. Its display label belongs to the user.
			patch.Label = nil
			saved, err = m.updateLocked(id, patch)
		}
		if err != nil {
			return nil, err
		}
		result = append(result, *saved)
	}
	return result, nil
}
