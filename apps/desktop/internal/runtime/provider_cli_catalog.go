package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

// NewCatalogProbe reads real provider metadata without starting a chat.
func NewCatalogProbe(config c.ProviderInstanceConfig, home, cwd string, environment func() map[string]string) (*ProviderProbeAdapter, error) {
	if config.Kind != "pi" && config.Kind != "opencode" && config.Kind != "claude" {
		return nil, fmt.Errorf("unsupported native catalog: %s", config.Kind)
	}
	base := func(env map[string]string) c.ProviderSnapshot {
		modes := []string{"provider-default"}
		mode := "provider-default"
		snapshot := c.ProviderSnapshot{
			InstanceID: config.InstanceID, Kind: config.Kind, DisplayName: config.DisplayName,
			Status: "checking", Auth: c.ProviderAuth{Status: "unknown"}, Models: []c.ProviderModel{},
			Capabilities: c.ProviderCapabilities{Provider: config.Kind, Resume: true, Features: []string{}},
			RuntimeModes: &modes, DefaultRuntimeMode: &mode,
			CheckedAt: time.Now().UTC().Format(time.RFC3339Nano),
		}
		if config.Kind == "claude" && env != nil {
			modes, mode = claudeRuntimeModes(env)
			supported := true
			snapshot.SupportsPlan = &supported
		}
		return snapshot
	}
	return &ProviderProbeAdapter{
		InstanceID: config.InstanceID, MetadataOnly: true, Checking: func() c.ProviderSnapshot {
			var env map[string]string
			if config.Kind == "claude" {
				env, _ = BuildProviderEnvironment(config, environment(), nil, home, cwd)
			}
			return base(env)
		},
		Probe: func(ctx context.Context) (c.ProviderSnapshot, error) {
			env, err := BuildProviderEnvironment(config, environment(), nil, home, cwd)
			snapshot := base(env)
			fail := func(err error) (c.ProviderSnapshot, error) {
				snapshot.Status = "unavailable"
				if snapshot.Installed {
					snapshot.Status = "error"
				}
				message := err.Error()
				snapshot.Message = &message
				return snapshot, nil
			}
			if err != nil {
				return fail(err)
			}
			if config.Kind == "pi" {
				snapshot.Auth.Status = "not_required"
				agentDir := "~/.pi/agent"
				if config.AgentDir != nil && *config.AgentDir != "" {
					agentDir = *config.AgentDir
				}
				env["PI_CODING_AGENT_DIR"] = ExpandProviderHome(agentDir, home, cwd)
				env["PI_SKIP_VERSION_CHECK"] = "1"
			}
			if config.Kind == "claude" {
				claudeLaunchEnvironment(env)
			}
			options := providers.ProbeCommandOptions{Cwd: cwd, Env: probeEnvironmentEntries(env), Kind: config.Kind}
			if config.Kind == "opencode" && config.ServerURL != nil && *config.ServerURL != "" {
				snapshot.Installed = true
			} else {
				version, err := providers.RunProbeCommand(ctx, config.BinaryPath, []string{"--version"}, options)
				if err != nil {
					return fail(err)
				}
				snapshot.Installed = true
				text := providers.PrintedVersion(version.Stdout, version.Stderr)
				if text != "" {
					snapshot.Version = &text
				}
				if !checkProviderVersion(&snapshot) {
					return snapshot, nil
				}
			}
			var models []c.ProviderModel
			switch config.Kind {
			case "pi":
				models, err = readPiCatalog(ctx, config, options)
			case "opencode":
				models, err = readOpenCodeCatalog(ctx, config, options)
			case "claude":
				snapshot.Auth, models, err = readClaudeCatalog(ctx, config, options)
			}
			if err != nil {
				return fail(err)
			}
			snapshot.Status, snapshot.Models = "ready", models
			if config.Kind == "opencode" {
				supported := true
				snapshot.SupportsPlan = &supported
				snapshot.SupportsAutoAcceptPermissions = &supported
			}
			if config.Kind != "claude" {
				snapshot.Auth.Status = "not_required"
			} else if snapshot.Auth.Status == "unauthenticated" {
				snapshot.Status = "unauthenticated"
			}
			return snapshot, nil
		},
	}, nil
}

// Claude Code's Auto mode is unavailable when the instance uses Bedrock or
// Vertex. The same resolved environment is passed to catalog discovery.
func claudeRuntimeModes(env map[string]string) ([]string, string) {
	enabled := func(name string) bool {
		switch strings.ToLower(strings.TrimSpace(env[name])) {
		case "", "0", "false", "no", "off":
			return false
		default:
			return true
		}
	}
	modes := []string{"claude-default", "claude-accept-edits"}
	mode := "claude-default"
	if !enabled("CLAUDE_CODE_USE_BEDROCK") && !enabled("CLAUDE_CODE_USE_VERTEX") {
		mode = "claude-auto"
		modes = append(modes, mode)
	}
	return append(modes, "claude-bypass"), mode
}

func startCatalogCommand(ctx context.Context, binary string, args []string, options providers.ProbeCommandOptions) (*exec.Cmd, io.WriteCloser, *bufio.Scanner, error) {
	cmd, input, output, err := startProviderCommand(ctx, binary, args, options, (*exec.Cmd).StdoutPipe)
	if err != nil {
		return nil, nil, nil, err
	}
	return cmd, input, providerLines(output), nil
}

func providerLines(output io.Reader) *bufio.Scanner {
	reader := bufio.NewScanner(output)
	reader.Buffer(make([]byte, 4096), 16<<20)
	return reader
}

// startProviderCommand launches a Provider CLI with piped input and the output
// that openOutput attaches to it.
func startProviderCommand(ctx context.Context, binary string, args []string, options providers.ProbeCommandOptions, openOutput func(*exec.Cmd) (io.ReadCloser, error)) (*exec.Cmd, io.WriteCloser, io.ReadCloser, error) {
	var cmd *exec.Cmd
	var input io.WriteCloser
	var output io.ReadCloser
	err := providers.LaunchProviderProcess(binary, options.Cwd, options.Env, func(path string) error {
		cmd = exec.CommandContext(ctx, path, args...)
		cmd.Dir, cmd.Env, cmd.WaitDelay = options.Cwd, options.Env, time.Second
		var err error
		input, err = cmd.StdinPipe()
		if err != nil {
			return err
		}
		output, err = openOutput(cmd)
		if err != nil {
			_ = input.Close()
			return err
		}
		if err := cmd.Start(); err != nil {
			_ = input.Close()
			_ = output.Close()
			return err
		}
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	// Hearth's own probes and forks must not read as another writer of a
	// Provider session. Callers end the process by cancelling ctx.
	pid := cmd.Process.Pid
	ownProviderPIDs.Store(pid, struct{}{})
	context.AfterFunc(ctx, func() { ownProviderPIDs.Delete(pid) })
	return cmd, input, output, nil
}

type piCatalogModel struct {
	Input          []string                   `json:"input"`
	ID             string                     `json:"id"`
	Name           string                     `json:"name"`
	Provider       string                     `json:"provider"`
	Reasoning      bool                       `json:"reasoning"`
	ContextWindow  float64                    `json:"contextWindow"`
	ThinkingLevels map[string]json.RawMessage `json:"thinkingLevelMap"`
}

func readPiCatalog(parent context.Context, config c.ProviderInstanceConfig, options providers.ProbeCommandOptions) ([]c.ProviderModel, error) {
	ctx, cancel := context.WithCancel(parent)
	cmd, input, output, err := startCatalogCommand(ctx, config.BinaryPath, []string{"--mode", "rpc", "--no-session"}, options)
	if err != nil {
		cancel()
		return nil, err
	}
	defer func() { cancel(); _ = input.Close(); _ = cmd.Wait() }()
	request := func(name string, result any) error {
		if err := json.NewEncoder(input).Encode(map[string]string{"id": name, "type": name}); err != nil {
			return err
		}
		for output.Scan() {
			var response struct {
				ID      string
				Type    string
				Success bool
				Data    json.RawMessage
			}
			if json.Unmarshal(output.Bytes(), &response) != nil || response.Type != "response" || response.ID != name {
				continue
			}
			if !response.Success {
				return fmt.Errorf("Pi could not complete %s", name)
			}
			return json.Unmarshal(response.Data, result)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Pi closed its metadata stream")
	}
	var available struct{ Models []piCatalogModel }
	var state struct {
		Model         piCatalogModel
		ThinkingLevel string
	}
	if err := request("get_available_models", &available); err != nil {
		return nil, err
	}
	if err := request("get_state", &state); err != nil {
		return nil, err
	}
	models := make([]c.ProviderModel, 0, len(available.Models))
	names := piProviderNames(parent, config.BinaryPath, options)
	for _, item := range available.Models {
		if item.Provider == "" || item.ID == "" {
			continue
		}
		efforts := []string{}
		if item.Reasoning {
			for _, level := range []string{core.ReasoningEffortOff, "minimal", "low", "medium", "high", "xhigh", "max"} {
				mapped, present := item.ThinkingLevels[level]
				if string(mapped) != "null" && (present || level != "xhigh" && level != "max") {
					efforts = append(efforts, level)
				}
			}
		}
		defaultModel := item.Provider == state.Model.Provider && item.ID == state.Model.ID
		reasoning := len(efforts) > 0
		model := c.ProviderModel{
			ID: item.Provider + "/" + item.ID, Name: item.Name, Provider: &item.Provider,
			IsDefault: defaultModel, Reasoning: &reasoning, ReasoningEfforts: efforts,
			ServiceTiers: []string{}, Availability: "available",
		}
		if name, ok := names[item.Provider]; ok {
			model.ProviderName = &name
		}
		if item.Input != nil {
			images := slices.Contains(item.Input, "image")
			model.SupportsImages = &images
		}
		if model.Name == "" {
			model.Name = item.ID
		}
		if item.ContextWindow > 0 {
			model.ContextWindowTokens = &item.ContextWindow
		}
		if len(efforts) > 0 {
			model.DefaultReasoningEffort = efforts[0]
			if slices.Contains(efforts, "medium") {
				model.DefaultReasoningEffort = "medium"
			}
			if defaultModel && slices.Contains(efforts, state.ThinkingLevel) {
				model.DefaultReasoningEffort = state.ThinkingLevel
			}
		}
		models = append(models, model)
	}
	return models, nil
}

// fetchOpenCodeProviders decodes OpenCode's /provider response into out,
// from the configured server or one started for the request.
func fetchOpenCodeProviders(parent context.Context, config c.ProviderInstanceConfig, options providers.ProbeCommandOptions, out any) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	base := ""
	if config.ServerURL != nil {
		base = *config.ServerURL
	}
	if base == "" {
		cmd, input, output, err := startCatalogCommand(ctx, config.BinaryPath, []string{"serve", "--hostname=127.0.0.1", "--port=0"}, options)
		if err != nil {
			return err
		}
		defer func() { cancel(); _ = input.Close(); _ = cmd.Wait() }()
		for output.Scan() {
			line := output.Text()
			if strings.Contains(line, "opencode server listening") {
				for _, word := range strings.Fields(line) {
					u, err := url.Parse(word)
					if err == nil && u.Scheme == "http" && u.Hostname() == "127.0.0.1" && u.Port() != "" {
						base = u.String()
						break
					}
				}
				if base != "" {
					break
				}
			}
		}
		if base == "" {
			return errors.New("OpenCode server did not report a loopback address")
		}
		// Keep draining the child so its logging cannot block the catalog request.
		go func() {
			for output.Scan() {
			}
		}()
	}
	baseURL, err := url.Parse(base)
	if err != nil || baseURL.Host == "" || baseURL.User != nil || baseURL.Scheme != "http" && baseURL.Scheme != "https" {
		return errors.New("OpenCode requires a valid HTTP server URL")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL.JoinPath("provider").String(), nil)
	if err != nil {
		return err
	}
	for _, entry := range options.Env {
		name, value, ok := strings.Cut(entry, "=")
		if ok && name == "OPENCODE_SERVER_PASSWORD" && value != "" {
			request.SetBasicAuth("opencode", value)
			break
		}
	}
	transport := &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Could not connect to the OpenCode server")
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("OpenCode provider catalog returned HTTP %d", response.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(out)
}

func readOpenCodeCatalog(parent context.Context, config c.ProviderInstanceConfig, options providers.ProbeCommandOptions) ([]c.ProviderModel, error) {
	var catalog struct {
		Connected []string
		All       []struct {
			ID     string
			Name   string
			Models map[string]struct {
				Name       string
				Modalities struct{ Input []string }
				Family     string
				Reasoning  bool
				Limit      struct{ Context float64 }
				Variants   map[string]struct{ Disabled bool }
			}
		}
	}
	if err := fetchOpenCodeProviders(parent, config, options, &catalog); err != nil {
		return nil, err
	}
	models := []c.ProviderModel{}
	for _, provider := range catalog.All {
		if provider.ID == "" || catalog.Connected != nil && !slices.Contains(catalog.Connected, provider.ID) {
			continue
		}
		providerName := provider.Name
		if providerName == "" {
			providerName = provider.ID
		}
		for id, item := range provider.Models {
			name, description := item.Name, provider.Name
			if name == "" {
				name = id
			}
			if description == "" {
				description = provider.ID
			}
			if item.Family != "" {
				description += " - " + item.Family
			}
			var variants []string
			for key, value := range item.Variants {
				if key != "default" && !value.Disabled {
					variants = append(variants, key)
				}
			}
			order := []string{"minimal", "low", "medium", "high", "xhigh", "max"}
			slices.SortFunc(variants, func(a, b string) int {
				left, right := slices.Index(order, a), slices.Index(order, b)
				if left < 0 {
					left = len(order)
				}
				if right < 0 {
					right = len(order)
				}
				if left != right {
					return left - right
				}
				return strings.Compare(a, b)
			})
			model := c.ProviderModel{ID: provider.ID + "/" + id, Name: name, Description: &description, Provider: &provider.ID, ProviderName: &providerName, Reasoning: &item.Reasoning, ReasoningEfforts: []string{}, ServiceTiers: []string{}, VariantOptions: variants, Availability: "available"}
			if item.Modalities.Input != nil {
				images := slices.Contains(item.Modalities.Input, "image")
				model.SupportsImages = &images
			}
			if item.Limit.Context > 0 {
				model.ContextWindowTokens = &item.Limit.Context
			}
			models = append(models, model)
		}
	}
	slices.SortFunc(models, func(a, b c.ProviderModel) int {
		if compared := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); compared != 0 {
			return compared
		}
		return strings.Compare(a.ID, b.ID)
	})
	return models, nil
}
