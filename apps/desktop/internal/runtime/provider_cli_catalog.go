package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
// account, if given, returns the variables that run the instance as its
// default account: the models Pi offers depend on who is signed in.
func NewCatalogProbe(config c.ProviderInstanceConfig, home, cwd string, environment func() map[string]string, account func() (map[string]*string, error)) (*ProviderProbeAdapter, error) {
	if config.Kind != "pi" && config.Kind != "opencode" && config.Kind != "claude" && config.Kind != "antigravity" && config.Kind != "grok" {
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
		if config.Kind == "antigravity" {
			modes, mode = []string{"antigravity-default", "antigravity-accept-edits"}, "antigravity-default"
			supported := true
			snapshot.SupportsPlan = &supported
		}
		if config.Kind == "grok" {
			modes, mode = []string{"grok-default", "grok-auto", "grok-always-approve"}, "grok-default"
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
			var overrides map[string]*string
			var accountErr error
			if config.Kind == "pi" && account != nil {
				overrides, accountErr = account()
			}
			env, err := BuildProviderEnvironment(config, environment(), overrides, home, cwd)
			err = errors.Join(accountErr, err)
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
				if overrides["PI_CODING_AGENT_DIR"] == nil {
					env["PI_CODING_AGENT_DIR"] = providerPiAgentDir(config, home, cwd)
				}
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
				if config.Kind == "antigravity" && strings.Contains(strings.TrimSpace(version.Stdout), "\n") {
					// The editor of the same name can own the command. It also prints
					// its commit and architecture, and would open a window for "acp".
					return fail(errors.New(config.BinaryPath + " starts the Antigravity editor, not the Antigravity CLI"))
				}
				if config.Kind == "grok" && !strings.HasPrefix(version.Stdout, "grok ") {
					// Others publish programs of the same name, which print only a number.
					return fail(errors.New(config.BinaryPath + " starts another program, not Grok Build"))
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
				var version string
				models, version, err = readOpenCodeCatalog(ctx, config, options)
				if config.ServerURL != nil && version != "" {
					snapshot.Version = &version
				}
			case "claude":
				snapshot.Auth, models, err = readClaudeCatalog(ctx, config, options)
			case "antigravity":
				var catalog antigravityCatalog
				catalog, err = readAntigravityCatalog(ctx, config, options, env, home)
				snapshot.Auth, models = catalog.auth, catalog.models
				if len(catalog.modes) > 0 {
					snapshot.RuntimeModes = &catalog.modes
				}
			case "grok":
				snapshot.Auth, models, err = readGrokCatalog(ctx, config, options)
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
			if config.Kind != "claude" && config.Kind != "antigravity" && config.Kind != "grok" {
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
	err := providers.LaunchProviderProcess(binary, options.Cwd, options.Env, func(path providers.Launch) error {
		cmd = path.Command(ctx, args...)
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
		// Hearth's own probes and forks must not read as another writer of a
		// Provider session.
		if err := startOwnCommand(cmd); err != nil {
			_ = input.Close()
			_ = output.Close()
			return err
		}
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	// Callers end the process by cancelling ctx, and then wait for it.
	pid, started := cmd.Process.Pid, processStartMicros(cmd.Process.Pid)
	context.AfterFunc(ctx, func() {
		for deadline := time.Now().Add(5 * time.Second); started != 0 && processStartMicros(pid) == started && time.Now().Before(deadline); {
			time.Sleep(20 * time.Millisecond)
		}
		releaseOwnCommand(cmd)
	})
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

// openCodeCatalog is OpenCode's list of Providers and their models.
type openCodeCatalog struct {
	// Connected names the Providers with credentials. 2.x lists no others.
	Connected []string
	All       []openCodeCatalogProvider
	version   string // What the server reports, if it was asked.
}

type openCodeCatalogProvider struct {
	ID, Name string
	Models   map[string]openCodeCatalogModel
}

type openCodeCatalogModel struct {
	Name       string
	Modalities struct{ Input []string }
	Family     string
	Reasoning  bool
	Limit      struct{ Context float64 }
	Variants   map[string]struct{ Disabled bool }
}

// fetchOpenCodeCatalog asks the configured server, or one started for the
// request.
func fetchOpenCodeCatalog(parent context.Context, config c.ProviderInstanceConfig, options providers.ProbeCommandOptions) (*openCodeCatalog, error) {
	env := map[string]string{}
	for _, entry := range options.Env {
		if name, value, ok := strings.Cut(entry, "="); ok {
			env[name] = value
		}
	}
	config.LaunchArgs = nil
	// Models do not wait for the history to be converted.
	connect, closeServer, err := startOpenCodeWorktree(parent, config, options.Cwd, env, nil, nil)
	if err != nil {
		return nil, err
	}
	defer closeServer()
	conn := connect(options.Cwd)
	conn.waitLoaded(parent)
	catalog := &openCodeCatalog{version: conn.version}
	if !conn.v2 {
		if _, err := conn.request(parent, http.MethodGet, "/provider", nil, catalog); err != nil {
			return nil, openCodeCatalogError(parent, err)
		}
		return catalog, nil
	}
	rows, err := openCode2Data[[]struct{ ID, Name string }](parent, conn.request, http.MethodGet, "/api/provider", nil)
	if err != nil {
		return nil, openCodeCatalogError(parent, err)
	}
	models, err := openCode2Data[[]struct {
		ID, ProviderID, Family, Name string
		Enabled                      *bool
		Capabilities                 struct{ Input []string }
		Variants                     []struct{ ID string }
		Limit                        struct{ Context float64 }
	}](parent, conn.request, http.MethodGet, "/api/model", nil)
	if err != nil {
		return nil, openCodeCatalogError(parent, err)
	}
	for _, row := range rows {
		provider := openCodeCatalogProvider{ID: row.ID, Name: row.Name, Models: map[string]openCodeCatalogModel{}}
		for _, item := range models {
			if item.ProviderID != row.ID || item.Enabled != nil && !*item.Enabled {
				continue
			}
			model := openCodeCatalogModel{Name: item.Name, Family: item.Family, Reasoning: len(item.Variants) > 0, Limit: item.Limit, Variants: map[string]struct{ Disabled bool }{}}
			model.Modalities.Input = item.Capabilities.Input
			for _, variant := range item.Variants {
				model.Variants[variant.ID] = struct{ Disabled bool }{}
			}
			provider.Models[item.ID] = model
		}
		catalog.All = append(catalog.All, provider)
	}
	return catalog, nil
}

// openCodeCatalogError leaves out the server's address, which can be private.
func openCodeCatalogError(ctx context.Context, err error) error {
	var transport *url.Error
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &transport):
		return errors.New("Could not connect to the OpenCode server")
	}
	return err
}

func readOpenCodeCatalog(parent context.Context, config c.ProviderInstanceConfig, options providers.ProbeCommandOptions) ([]c.ProviderModel, string, error) {
	catalog, err := fetchOpenCodeCatalog(parent, config, options)
	if err != nil {
		return nil, "", err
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
	return models, catalog.version, nil
}
