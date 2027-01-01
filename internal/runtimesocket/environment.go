package runtimesocket

import "os"

// sessionVariables change while a Runtime keeps running: the user signs in
// again, changes a proxy or restarts the SSH agent.
var sessionVariables = []string{
	"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy",
	"SSH_AUTH_SOCK", "SSH_AGENT_PID",
	"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "XDG_RUNTIME_DIR", "XDG_SESSION_ID", "XDG_SESSION_TYPE", "XDG_CURRENT_DESKTOP",
	"DBUS_SESSION_BUS_ADDRESS", "LANG", "LC_ALL", "LC_CTYPE",
}

// SessionEnvironment returns the session's variables of this process.
func SessionEnvironment() map[string]string {
	result := map[string]string{}
	for _, name := range sessionVariables {
		if value, ok := os.LookupEnv(name); ok {
			result[name] = value
		}
	}
	return result
}

// ApplyEnvironment takes over the variables of the session a desktop runs in,
// including that one is no longer set. Other names are ignored.
func ApplyEnvironment(environment map[string]string) {
	if len(environment) == 0 {
		return
	}
	for _, name := range sessionVariables {
		if value, ok := environment[name]; ok {
			_ = os.Setenv(name, value)
		} else {
			_ = os.Unsetenv(name)
		}
	}
}
