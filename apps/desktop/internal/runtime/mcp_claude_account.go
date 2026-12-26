package runtime

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

func (s *McpSettings) claudeAccountConnectors(parent context.Context, native mcpNativeConfig) ([]c.McpAccountConnector, error) {
	config, env := native.config, native.env
	if s.accounts != nil {
		active, err := s.accounts.Resolve(config, nil)
		if err != nil {
			return nil, err
		}
		config = active.Config
		env, err = BuildProviderEnvironment(config, s.environment(), active.EnvironmentOverrides, s.home, native.home)
		if err != nil {
			return nil, err
		}
	}
	claudeLaunchEnvironment(env)
	options := providers.ProbeCommandOptions{Cwd: native.home, Kind: config.Kind, Env: probeEnvironmentEntries(env)}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()

	var connectors []c.McpAccountConnector
	err := withClaudeControls(ctx, config, options, "user", func(request func(string, any) error) error {
		if err := request("initialize", nil); err != nil {
			return err
		}
		// Cloud discovery continues after initialize, and even the first
		// nonempty status can contain only local or plugin servers.
		window := time.NewTimer(6 * time.Second)
		defer window.Stop()
		poll := time.NewTicker(400 * time.Millisecond)
		defer poll.Stop()
		for {
			var result struct {
				MCPServers []struct{ Name, Status, Source, Scope string }
			}
			if err := request("mcp_status", &result); err != nil {
				return err
			}
			connectors = connectors[:0]
			for _, row := range result.MCPServers {
				if row.Source != "claudeai" && row.Scope != "claudeai" {
					continue
				}
				name := strings.TrimSpace(strings.TrimPrefix(row.Name, claudeConnectorPrefix))
				if name != "" {
					connectors = append(connectors, c.McpAccountConnector{Name: name, Status: claudeAccountConnectorStatus(row.Status)})
				}
			}
			if len(connectors) > 0 && !slices.ContainsFunc(connectors, func(row c.McpAccountConnector) bool { return row.Status == "connecting" }) {
				return nil
			}
			select {
			case <-poll.C:
			case <-window.C:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	})
	if err != nil && (len(connectors) == 0 || !errors.Is(err, context.DeadlineExceeded) || parent.Err() != nil) {
		return nil, err
	}
	slices.SortFunc(connectors, func(a, b c.McpAccountConnector) int { return strings.Compare(a.Name, b.Name) })
	return connectors, nil
}

func claudeAccountConnectorStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "needs-auth", "authentication-required":
		return "needs-auth"
	case "disabled", "hidden":
		return "disabled"
	case "session-token-rejected":
		return "error"
	case "connected", "pending", "connecting", "starting", "error", "failed", "failure", "disconnected":
		return composerMCPState(status)
	default:
		return "unknown"
	}
}
