package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
)

// NewNativeCodexProbe binds the real CLI/app-server discovery sequence. This is
// a probe adapter only; Chat sessions and Registry event ownership remain separate.
func NewNativeCodexProbe(config c.ProviderInstanceConfig, home, cwd string, environment func() map[string]string, overrides map[string]*string) (*ProviderProbeAdapter, error) {
	raw, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	checked, err := c.ParseProviderInstanceConfig(raw)
	if err != nil {
		return nil, err
	}
	if checked.Kind != "codex" || environment == nil || !filepath.IsAbs(home) || !filepath.IsAbs(cwd) {
		return nil, errors.New("Codex probe requires Codex config and absolute Runtime paths")
	}
	owned := map[string]*string{}
	for key, value := range overrides {
		if value == nil {
			owned[key] = nil
		} else {
			copy := *value
			owned[key] = &copy
		}
	}
	return &ProviderProbeAdapter{InstanceID: checked.InstanceID, Checking: func() c.ProviderSnapshot {
		snapshot := codexProbeBase(*checked)
		snapshot.Status = "checking"
		disabled := false
		snapshot.SupportsAutoAcceptPermissions = &disabled
		return snapshot
	}, Probe: func(ctx context.Context) (c.ProviderSnapshot, error) {
		return runNativeCodexProbe(ctx, *checked, home, cwd, environment(), owned), nil
	}}, nil
}
func codexProbeBase(config c.ProviderInstanceConfig) c.ProviderSnapshot {
	supported := true
	modes := []string{"codex-default", "codex-full-access"}
	defaultMode := "codex-default"
	return c.ProviderSnapshot{InstanceID: config.InstanceID, Kind: "codex", DisplayName: config.DisplayName, Status: "unavailable", Auth: c.ProviderAuth{Status: "unknown"}, Models: []c.ProviderModel{}, Capabilities: c.ProviderCapabilities{Provider: "codex", Resume: true, Features: []string{"turn.steer", "session.compact", "thread.read", "thread.fork", "model.list", "skills.list", "mcp.status", "mcp.oauth", "account.usage", "account.rateLimits", "approval", "userInput"}}, SupportsPlan: &supported, RuntimeModes: &modes, DefaultRuntimeMode: &defaultMode, CheckedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z")}
}
func probeEnvironmentEntries(environment map[string]string) []string {
	entries := make([]string, 0, len(environment))
	for name, value := range environment {
		entries = append(entries, name+"="+value)
	}
	sort.Strings(entries)
	return entries
}
func runNativeCodexProbe(ctx context.Context, config c.ProviderInstanceConfig, home, cwd string, source map[string]string, overrides map[string]*string) c.ProviderSnapshot {
	snapshot := codexProbeBase(config)
	fail := func(err error) c.ProviderSnapshot {
		if snapshot.Installed {
			snapshot.Status = "incompatible"
		}
		message := err.Error()
		snapshot.Message = &message
		return snapshot
	}
	env, err := BuildProviderEnvironment(config, source, nil, home, cwd)
	if err != nil {
		return fail(err)
	}
	commandOptions := providers.ProbeCommandOptions{Cwd: cwd, Env: probeEnvironmentEntries(env), Kind: "codex"}
	version, err := providers.RunProbeCommand(ctx, config.BinaryPath, []string{"--version"}, commandOptions)
	if err != nil {
		return fail(err)
	}
	snapshot.Installed = true
	clientEnv, err := BuildProviderEnvironment(config, source, overrides, home, cwd)
	if err != nil {
		return fail(err)
	}
	// The original createClient overlays the configured home after environment
	// preparation, including its literal spelling rather than resolving it again.
	if config.HomePath != nil && *config.HomePath != "" {
		clientEnv["CODEX_HOME"] = *config.HomePath
	}
	entries := probeEnvironmentEntries(clientEnv)
	var client *codex.Client
	err = providers.LaunchProviderProcess(config.BinaryPath, cwd, entries, func(path string) error { var err error; client, err = codex.Start(path, cwd, entries, nil); return err })
	if err != nil {
		return fail(err)
	}
	stopAbort := context.AfterFunc(ctx, client.Close)
	defer func() { stopAbort(); client.Close() }()
	go func() {
		for range client.Events() {
		}
	}()
	if err := client.Initialize(ctx); err != nil {
		return fail(err)
	}
	models, auth, err := client.ProbeMetadata(ctx)
	if err != nil {
		return fail(err)
	}
	if auth == nil {
		fallback, err := providers.RunProbeCommandResult(ctx, config.BinaryPath, []string{"login", "status"}, commandOptions)
		resolved := c.ProviderAuth{Status: "unknown"}
		if err == nil {
			if fallback.ExitCode == 0 {
				resolved.Status = "authenticated"
			} else if strings.Contains(strings.ToLower(fallback.Stdout+"\n"+fallback.Stderr), "not logged in") {
				resolved.Status = "unauthenticated"
				resolved.LoginCommand = "codex login"
			}
		}
		auth = &resolved
	}
	snapshot.Auth = *auth
	snapshot.Models = models
	snapshot.Status = "ready"
	if auth.Status == "unauthenticated" {
		snapshot.Status = "unauthenticated"
	}
	text := trimAccountText(version.Stdout)
	if text == "" {
		text = trimAccountText(version.Stderr)
	}
	if text != "" {
		snapshot.Version = &text
	}
	if codexProbeAutoReview(text) {
		modes := []string{"codex-default", "codex-auto-review", "codex-full-access"}
		mode := "codex-auto-review"
		snapshot.RuntimeModes = &modes
		snapshot.DefaultRuntimeMode = &mode
	}
	return snapshot
}

var codexProbeVersion = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

func codexProbeAutoReview(value string) bool {
	match := codexProbeVersion.FindStringSubmatch(value)
	if match == nil {
		return false
	}
	for index, minimum := range []float64{0, 115, 0} {
		component, _ := strconv.ParseFloat(match[index+1], 64)
		if component > minimum {
			return true
		}
		if component < minimum {
			return false
		}
	}
	return true
}
