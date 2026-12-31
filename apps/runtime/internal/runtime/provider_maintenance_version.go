package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// openCode2Package holds OpenCode since 2.x. The package of 1.x goes on apart.
const openCode2Package = "@opencode/cli"

var maintenancePackageNames = map[string]string{"codex": "@openai/codex", "claude": "@anthropic-ai/claude-code", "opencode": openCode2Package, "pi": "@earendil-works/pi-coding-agent"}

// HostMaintenanceDiscoveryEffects connects installation ownership and
// release discovery. An optional client permits controlled transports; nil uses
// direct HTTP like the original fetch, without ambient Go proxy inheritance.
func HostMaintenanceDiscoveryEffects(client *http.Client) ProviderMaintenanceDiscoveryEffects {
	reader := providerVersionReader{client: client, timeout: 4 * time.Second}
	return ProviderMaintenanceDiscoveryEffects{
		ResolveUpdateCommand: func(config c.ProviderInstanceConfig) (*ProviderMaintenanceCommand, error) {
			return ResolveProviderUpdateCommand(config, reader.latestPackage)
		},
		LatestVersion: reader.latest,
	}
}

type providerVersionReader struct {
	client  *http.Client
	timeout time.Duration
}

func (r providerVersionReader) fetch(address string) (any, error) {
	client := r.client
	if client == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		defer transport.CloseIdleConnections()
		client = &http.Client{Transport: transport}
	}
	configured := *client
	configured.CheckRedirect = func(_ *http.Request, via []*http.Request) error {
		if len(via) > 20 {
			return errors.New("version discovery exceeded redirect limit")
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "Hearth")
	response, err := configured.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("This operation was aborted")
		}
		return nil, errors.New("fetch failed")
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("Version source returned HTTP %d.", response.StatusCode)
	}
	data, err := io.ReadAll(response.Body)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("This operation was aborted")
		}
		return nil, errors.New("terminated")
	}
	// Fetch's JSON parser consumes the complete body, including rejecting trailing
	// non-whitespace. Decode errors are propagated, never treated as a release.
	var body any
	if err = json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &body); err != nil {
		return nil, err
	}
	return body, nil
}
func maintenanceJSONField(body any, key string) any {
	if object, ok := body.(map[string]any); ok {
		return object[key]
	}
	return nil
}
func maintenanceString(value any) *string {
	if text, ok := value.(string); ok {
		return &text
	}
	return nil
}
func maintenanceURIComponent(value string) string {
	// QueryEscape encodes the package slash and @ but uses '+' for spaces.
	escaped := strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
	for _, pair := range [][2]string{{"%21", "!"}, {"%27", "'"}, {"%28", "("}, {"%29", ")"}, {"%2A", "*"}} {
		escaped = strings.ReplaceAll(escaped, pair[0], pair[1])
	}
	return escaped
}
func (r providerVersionReader) latestPackage(name string) (string, error) {
	body, err := r.fetch("https://registry.npmjs.org/" + maintenanceURIComponent(name) + "/latest")
	if err != nil {
		return "", err
	}
	if body == nil {
		return "", errors.New("Cannot read properties of null (reading 'version')")
	}
	raw := maintenanceString(maintenanceJSONField(body, "version"))
	version := NormalizeProviderMaintenanceVersion(raw)
	if version == nil || (*raw != *version && *raw != "v"+*version) {
		return "", fmt.Errorf("Package %s did not provide a valid latest version.", name)
	}
	return *version, nil
}
func (r providerVersionReader) latest(config c.ProviderInstanceConfig, command *ProviderMaintenanceCommand) (*string, error) {
	if config.Kind == "antigravity" {
		return nil, nil // Nothing publishes the latest version. The CLI updates itself.
	}
	if config.Kind == "grok" {
		// Its two kinds and their release channels have feeds of their own, which
		// only the CLI knows. It tries them one after the other.
		command := ProviderMaintenanceCommand{Command: config.BinaryPath, Args: []string{"update", "--check", "--json"}}
		output, err := RunProviderMaintenanceCommand(command, config, ProviderMaintenanceCommandOptions{Timeout: 20 * time.Second, MaxBuffer: 10 * 1024, WindowsHide: true})
		if err != nil {
			return nil, err
		}
		var checked struct{ LatestVersion *string }
		if err := json.Unmarshal([]byte(output.Stdout), &checked); err != nil {
			return nil, err
		}
		return NormalizeProviderMaintenanceVersion(checked.LatestVersion), nil
	}
	if config.Kind == "pi" {
		body, err := r.fetch("https://pi.dev/api/latest-version")
		if err != nil {
			return nil, err
		}
		if body == nil {
			return nil, errors.New("Cannot read properties of null (reading 'version')")
		}
		return maintenanceString(maintenanceJSONField(body, "version")), nil
	}
	if command != nil && command.Homebrew != nil {
		source := command.Homebrew
		body, err := r.fetch("https://formulae.brew.sh/api/" + source.Kind + "/" + maintenanceURIComponent(source.Name) + ".json")
		if err != nil {
			return nil, err
		}
		if body == nil {
			key := "version"
			if source.Kind != "cask" {
				key = "versions"
			}
			return nil, fmt.Errorf("Cannot read properties of null (reading '%s')", key)
		}
		value := maintenanceJSONField(body, "version")
		if source.Kind != "cask" {
			value = maintenanceJSONField(maintenanceJSONField(body, "versions"), "stable")
		}
		return NormalizeProviderMaintenanceVersion(maintenanceString(value)), nil
	}
	if config.Kind == "opencode" {
		if command != nil && command.TargetVersion != nil && *command.TargetVersion != "" {
			value := *command.TargetVersion
			return &value, nil
		}
		// Only a package named by the installation is known to be its own.
		if command == nil || command.Package == "" {
			return nil, nil
		}
		value, err := r.latestPackage(command.Package)
		if err != nil {
			return nil, err
		}
		return &value, nil
	}
	if command != nil {
		binary, label := "", ""
		var args []string
		switch command.PackageManager {
		case "apt":
			binary = "apt-cache"
			label = "Candidate"
			args = []string{"policy", "claude-code"}
		case "dnf":
			binary = "dnf"
			label = "Version"
			args = []string{"info", "claude-code"}
		case "apk":
			return nil, nil
		}
		if binary != "" {
			command := ProviderMaintenanceCommand{Command: binary, Args: args}
			options := ProviderMaintenanceCommandOptions{Timeout: 4 * time.Second, MaxBuffer: 10 * 1024, WindowsHide: true}
			return readMaintenancePackageVersion(command, config, options, label)
		}
	}
	tag := "latest"
	if command != nil && command.ReleaseTag != nil {
		tag = *command.ReleaseTag
	} else if config.Kind == "claude" {
		_, env, err := providerCommandEnvironment(ProviderMaintenanceCommand{}, config)
		if err != nil {
			return nil, err
		}
		tag = maintenanceClaudeReleaseChannel(env)
	}
	body, err := r.fetch("https://registry.npmjs.org/" + maintenanceURIComponent(maintenancePackageNames[config.Kind]) + "/" + tag)
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, errors.New("Cannot read properties of null (reading 'version')")
	}
	return NormalizeProviderMaintenanceVersion(maintenanceString(maintenanceJSONField(body, "version"))), nil
}
func maintenanceClaudeReleaseChannel(env []string) string {
	base, _ := os.UserHomeDir()
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, providerHomeVariable("claude")+"="); ok && value != "" {
			base = value
		}
	}
	var settings struct {
		Channel string `json:"autoUpdatesChannel"`
	}
	if data, err := os.ReadFile(filepath.Join(base, ".claude", "settings.json")); err == nil && json.Unmarshal(data, &settings) == nil && settings.Channel == "stable" {
		return "stable"
	}
	return "latest"
}
