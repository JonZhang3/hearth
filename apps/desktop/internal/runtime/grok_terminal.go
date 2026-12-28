package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// nameGrokSession gives the session that a Terminal begins an ID of Hearth's, unless
// the user's arguments choose one.
func nameGrokSession(args []string) []string {
	if slices.ContainsFunc(args, func(arg string) bool {
		name, _, _ := strings.Cut(arg, "=")
		return slices.Contains([]string{"-s", "--session-id", "-r", "--resume", "-c", "--continue", "--fork"}, name)
	}) {
		return args
	}
	return append(slices.Clone(args), "--session-id", uuid.NewString())
}

// grokNamedSession is the ID that the arguments of a Terminal give its session.
func grokNamedSession(args []string) string {
	if i := slices.Index(args, "--session-id"); i >= 0 && i+1 < len(args) && uuid.Validate(args[i+1]) == nil {
		return args[i+1]
	}
	return ""
}

// grokSessionOnScreen is the session that a Grok shows which began with the given one.
// It lists the sessions that each process opened, the latest last.
func grokSessionOnScreen(directory, session string) string {
	raw, err := os.ReadFile(filepath.Join(directory, "active_sessions.json"))
	var open []struct {
		SessionID string `json:"session_id"`
		PID       int
	}
	if err != nil || json.Unmarshal(raw, &open) != nil {
		return session
	}
	process := 0
	for _, entry := range open {
		if entry.SessionID == session {
			process = entry.PID
		}
	}
	for _, entry := range slices.Backward(open) {
		if process != 0 && entry.PID == process && uuid.Validate(entry.SessionID) == nil {
			return entry.SessionID
		}
	}
	return session
}

// grokSessionTitle reads the title that Grok gave a session.
func grokSessionTitle(directory, session string) string {
	for _, file := range grokSessionFiles(directory, session) {
		folder := filepath.Dir(file)
		if filepath.Base(folder) == "session-leases" {
			folder = filepath.Join(directory, "agent-host", "sessions", session)
		}
		for _, name := range []string{"summary.json", "meta.json"} {
			raw, err := os.ReadFile(filepath.Join(folder, name))
			var saved struct {
				Title     string
				Generated string `json:"generated_title"`
			}
			if err == nil && json.Unmarshal(raw, &saved) == nil && saved.Title+saved.Generated != "" {
				return saved.Title + saved.Generated
			}
		}
	}
	return ""
}

// grokTakesPlugins tells whether this Grok loads the MCP servers of a plugin that its
// arguments name. The unified build runs sessions in a service of its own, which takes
// only the hooks of such a plugin.
func grokTakesPlugins(ctx context.Context, config c.ProviderInstanceConfig, cwd string, env map[string]string) bool {
	version, err := providers.RunProbeCommand(ctx, config.BinaryPath, []string{"--version"}, providers.ProbeCommandOptions{Cwd: cwd, Env: probeEnvironmentEntries(env), Kind: config.Kind})
	return err == nil && !strings.Contains(version.Stdout, "[unified]")
}

// addGrokPlugin gives a Terminal's Grok the MCP servers of the launch, in a plugin that
// lasts as long as the launch does.
func (launch *mcpLaunch) addGrokPlugin(directory string) error {
	servers := map[string]any{}
	for _, server := range launch.acpServers {
		headers := map[string]string{}
		for _, header := range server["headers"].([]map[string]string) {
			headers[header["name"]] = header["value"]
		}
		servers[server["name"].(string)] = map[string]any{"type": server["type"], "url": server["url"], "headers": headers}
	}
	if len(servers) == 0 {
		return nil
	}
	dir, err := launch.privateFiles(directory, "hearth-grok-*", map[string]any{
		"plugin.json": map[string]string{"name": "hearth", "version": "1.0.0", "description": "Hearth"},
		".mcp.json":   map[string]any{"mcpServers": servers},
	})
	if err == nil {
		launch.arguments = append(launch.arguments, "--plugin-dir", dir)
	}
	return err
}
