package runtime

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// SSHExecutionTarget adds the Runtime-only managed key. It is never marshaled
// into persisted profiles or Renderer responses.
type SSHExecutionTarget struct {
	Target              c.SSHTarget
	ManagedIdentityFile string
}

func sshYesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

// BuildSystemSSHArgs preserves the actual argv boundary; no shell concatenation
// is used. Manual profiles exclude unrelated user config with -F none.
func BuildSystemSSHArgs(target SSHExecutionTarget) []string {
	value := target.Target
	args := []string{"-tt"}
	if target.ManagedIdentityFile != "" {
		args = append(args, "-i", target.ManagedIdentityFile, "-o", "IdentitiesOnly=yes")
	}
	if value.Source == "ssh-config" {
		host := value.Host
		if value.ConfigHost != nil {
			host = *value.ConfigHost
		}
		return append(args, "--", host)
	}
	args = append(args, "-F", "none", "-p", strconv.Itoa(value.Port), "-l", value.Username)
	if value.IdentityFile != nil && *value.IdentityFile != "" {
		args = append(args, "-i", *value.IdentityFile)
	}
	if value.IdentityAgent != nil && *value.IdentityAgent != "" {
		args = append(args, "-o", "IdentityAgent="+*value.IdentityAgent)
	}
	if target.ManagedIdentityFile == "" && value.IdentitiesOnly != nil {
		args = append(args, "-o", "IdentitiesOnly="+sshYesNo(*value.IdentitiesOnly))
	}
	if value.GSSAPIAuthentication != nil {
		args = append(args, "-o", "GSSAPIAuthentication="+sshYesNo(*value.GSSAPIAuthentication))
	}
	if value.ProxyCommand != nil && *value.ProxyCommand != "" {
		args = append(args, "-o", "ProxyCommand="+*value.ProxyCommand)
	}
	if value.ProxyJump != nil && *value.ProxyJump != "" {
		args = append(args, "-J", *value.ProxyJump)
	}
	return append(args, "--", value.Host)
}

const sshWhitespace = "\u0009\u000a\u000b\u000c\u000d\u0020\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

// splitSSHArguments splits a configuration line as OpenSSH does: a backslash is
// part of a Windows path unless it stands before a quote, a backslash or a space.
func splitSSHArguments(value string) []string {
	result := []string{}
	var current strings.Builder
	var quote rune
	chars := []rune(value)
	for i := 0; i < len(chars); i++ {
		ch := chars[i]
		if ch == '\\' && i+1 < len(chars) && (strings.ContainsRune(`'"\`, chars[i+1]) || quote == 0 && chars[i+1] == ' ') {
			i++
			current.WriteRune(chars[i])
		} else if (quote != 0 && ch == quote) || (quote == 0 && (ch == '"' || ch == '\'')) {
			if quote != 0 {
				quote = 0
			} else {
				quote = ch
			}
		} else if quote == 0 && strings.ContainsRune(sshWhitespace, ch) {
			if current.Len() > 0 {
				result = append(result, current.String())
			}
			current.Reset()
		} else {
			current.WriteRune(ch)
		}
	}
	if current.Len() > 0 {
		result = append(result, current.String())
	}
	return result
}
func expandSSHHome(value, home string) string {
	if value == "~" || strings.HasPrefix(value, "~/") || strings.HasPrefix(value, `~\`) {
		value = home + value[1:]
	}
	return strings.ReplaceAll(value, "%d", home)
}

// sshReportedPaths splits the files that ssh -G lists on one line. It prints
// them bare, so nothing tells a space in a name from one between two files: a
// file that exists decides, and otherwise a name goes on until the next
// absolute one.
func sshReportedPaths(line, home string) []string {
	parts := strings.Split(line, " ")
	path := func(from, to int) string {
		path := expandSSHHome(strings.Join(parts[from:to], " "), home)
		// Windows OpenSSH leaves its own folder for all users unresolved.
		if rest, ok := strings.CutPrefix(path, "__PROGRAMDATA__"); ok {
			path = filepath.Clean(os.Getenv("ProgramData") + rest)
		}
		return path
	}
	absolute := func(path string) bool { return filepath.IsAbs(path) || strings.HasPrefix(path, "/") }
	result := []string{}
	for from := 0; from < len(parts); {
		if parts[from] == "" {
			from++
			continue
		}
		next := from + 1
		for next < len(parts) && !absolute(path(next, next+1)) {
			next++
		}
		for to := next; to > from; to-- {
			if info, err := os.Stat(path(from, to)); err == nil && !info.IsDir() {
				next = to
				break
			}
		}
		result = append(result, path(from, next))
		from = next
	}
	return result
}

var sshDecimalNumber = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

func sshNumber(value string) float64 {
	value = strings.Trim(value, sshWhitespace)
	if value == "" {
		return 0
	}
	if len(value) > 2 && value[0] == '0' {
		base := 0
		switch value[1] {
		case 'x', 'X':
			base = 16
		case 'b', 'B':
			base = 2
		case 'o', 'O':
			base = 8
		}
		if base != 0 {
			n, err := strconv.ParseUint(value[2:], base, 64)
			if err != nil {
				return math.NaN()
			}
			return float64(n)
		}
	}
	if !sshDecimalNumber.MatchString(value) {
		return math.NaN()
	}
	n, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return math.NaN()
	}
	return n
}

// ParseSSHGOutput accepts OpenSSH's repeated path directives and first-value
// semantics. Contract validation rejects malformed destinations before use.
func ParseSSHGOutput(stdout string) (*c.SSHResolvedConfig, error) {
	home, _ := os.UserHomeDir()
	return parseSSHGOutput(stdout, home)
}
func parseSSHGOutput(stdout, home string) (*c.SSHResolvedConfig, error) {
	values := map[string][]string{}
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSuffix(line, "\r")
		separator := strings.IndexByte(line, ' ')
		if separator <= 0 {
			continue
		}
		key := strings.ToLower(line[:separator])
		values[key] = append(values[key], strings.Trim(line[separator+1:], sshWhitespace))
	}
	first := func(key string) *string {
		entries := values[key]
		if len(entries) == 0 {
			return nil
		}
		value := entries[0]
		return &value
	}
	fallback := func(key, defaultValue string) string {
		if v := first(key); v != nil {
			return *v
		}
		return defaultValue
	}
	optional := func(key string) *string {
		v := first(key)
		if v != nil && *v == "none" {
			return nil
		}
		return v
	}
	boolean := func(key string) bool { v := first(key); return v != nil && strings.EqualFold(*v, "yes") }
	forwardAgent := fallback("forwardagent", "no") // May also name the agent to forward.
	paths := func(key string) []string {
		result := []string{}
		for _, line := range values[key] {
			result = append(result, sshReportedPaths(line, home)...)
		}
		return result
	}
	gssapi := boolean("gssapiauthentication")
	value := map[string]any{"hostname": first("hostname"), "port": sshNumber(fallback("port", "22")), "identityFiles": paths("identityfile"), "identitiesOnly": boolean("identitiesonly"), "forwardAgent": !strings.EqualFold(forwardAgent, "no"), "gssapiAuthentication": gssapi, "controlMaster": fallback("controlmaster", "no"), "controlPersist": fallback("controlpersist", "no"), "userKnownHostsFiles": paths("userknownhostsfile"), "globalKnownHostsFiles": paths("globalknownhostsfile"), "strictHostKeyChecking": fallback("stricthostkeychecking", "ask")}
	for key, pointer := range map[string]*string{"user": first("user"), "identityAgent": first("identityagent"), "proxyCommand": optional("proxycommand"), "proxyJump": optional("proxyjump"), "controlPath": optional("controlpath"), "hostKeyAlias": optional("hostkeyalias")} {
		if pointer != nil {
			value[key] = *pointer
		}
	}
	if timeout := optional("connecttimeout"); timeout != nil {
		value["connectTimeout"] = sshNumber(*timeout)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return c.ParseSSHResolvedConfig(raw)
}
