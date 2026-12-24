package runtime

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// openCodeProvidersTestTimeout bounds a connection test. OpenCode retries an
// unreachable server until it is stopped.
var openCodeProvidersTestTimeout = 30 * time.Second

var openCodeTerminalEscape = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

var openCodeEnvReference = regexp.MustCompile(`^\{env:([A-Za-z_][A-Za-z0-9_]*)\}$`)

// testOpenCodeProvider asks OpenCode to answer one prompt through provider.
// OpenCode runs with temporary configuration, data and state directories that
// hold only this entry, so the real configuration, stored credentials and
// session list are neither read nor changed. Credentials the instance binds
// from the environment are removed, so only the key in the form is tried.
func testOpenCodeProvider(ctx context.Context, config c.ProviderInstanceConfig, source map[string]string, home string, provider c.CustomProvider) (*c.ProviderConnectionTestResult, error) {
	dir, err := os.MkdirTemp("", "hearth-opencode-test-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	env, err := BuildProviderEnvironment(config, source, nil, home, dir)
	if err != nil {
		return nil, err
	}
	userHome := env["HOME"]
	if userHome == "" {
		userHome = home
	}
	// Downloaded provider packages stay cached between tests.
	if cache := env["XDG_CACHE_HOME"]; !filepath.IsAbs(cache) {
		env["XDG_CACHE_HOME"] = filepath.Join(userHome, ".cache")
	}
	configHome := filepath.Join(dir, "config")
	doc, err := readMcpDocument(filepath.Join(configHome, "opencode", "opencode.json"), "provider", true)
	if err != nil {
		return nil, err
	}
	merge := mergeOpenCodeProvider
	if isOpenCode2Provider(provider.Raw) {
		merge, doc.key = mergeOpenCode2Provider, "providers"
	}
	value, err := merge(provider)
	if err != nil {
		return nil, err
	}
	if err := openCodeProvidersWrite(doc, mcpEdit{name: provider.ID, value: value}); err != nil {
		return nil, err
	}
	keep := ""
	if match := openCodeEnvReference.FindStringSubmatch(provider.APIKey); match != nil {
		keep = match[1]
	}
	for key := range env {
		if key != keep && (piModelsCredentialVariable(key) || strings.HasPrefix(key, "OPENCODE_CONFIG") || key == "OPENCODE_AUTH_CONTENT") {
			delete(env, key)
		}
	}
	env["XDG_CONFIG_HOME"], env["XDG_DATA_HOME"], env["XDG_STATE_HOME"] = configHome, filepath.Join(dir, "data"), filepath.Join(dir, "state")
	env["OPENCODE_DISABLE_AUTOUPDATE"] = "1"
	secrets := []string{provider.APIKey}
	if keep != "" {
		secrets = append(secrets, env[keep])
	}

	ctx, cancel := context.WithTimeout(ctx, openCodeProvidersTestTimeout)
	defer cancel()
	started := time.Now()
	result := &c.ProviderConnectionTestResult{Reason: "failed"}
	finish := func(message string) *c.ProviderConnectionTestResult {
		result.DurationMs = time.Since(started).Milliseconds()
		if ctx.Err() == context.DeadlineExceeded {
			result.OK, result.Reason, message = false, "timeout", ""
		}
		result.Message = connectionTestMessage(message, secrets)
		return result
	}
	entries := probeEnvironmentEntries(env)
	run := func(stdout, stderr *bytes.Buffer, args ...string) error {
		return providers.LaunchProviderProcess(config.BinaryPath, dir, entries, func(path providers.Launch) error {
			cmd := path.Command(ctx, args...)
			cmd.Dir, cmd.Env, cmd.WaitDelay = dir, entries, time.Second
			cmd.Stdout, cmd.Stderr = stdout, stderr
			return runCommandTree(cmd)
		})
	}
	list, ask := []string{"models", provider.ID}, []string{"run", "--pure"}
	v2, err := openCodeBinaryVersion2(ctx, config, dir, env)
	if err != nil {
		return finish(err.Error()), nil
	}
	if v2 {
		// Without the flag 2.x leaves a server running.
		list, ask = []string{"models", "--standalone"}, []string{"run", "--standalone"}
	}
	model := ""
	if len(provider.Models) > 0 {
		model = provider.Models[0].ID
	} else {
		// A Provider OpenCode includes lists its models without the form.
		var stdout, stderr bytes.Buffer
		if err := run(&stdout, &stderr, list...); err != nil {
			return finish(openCodeFailureMessage(err, stdout.String(), stderr.String())), nil
		}
		scanner := bufio.NewScanner(&stdout)
		for scanner.Scan() {
			if id, ok := strings.CutPrefix(strings.TrimSpace(scanner.Text()), provider.ID+"/"); ok && id != "" {
				model = id
				break
			}
		}
		if model == "" {
			result.Reason = "no_model"
			return finish(""), nil
		}
	}
	result.Model = model
	var stdout, stderr bytes.Buffer
	err = run(&stdout, &stderr, append(ask, "--model", provider.ID+"/"+model, "Reply with OK.")...)
	if err == nil {
		result.OK, result.Reason = true, ""
		return finish(""), nil
	}
	return finish(openCodeFailureMessage(err, stdout.String(), stderr.String())), nil
}

// openCodeFailureMessage keeps OpenCode's error text without its terminal
// styling and the banner that names the agent and model.
func openCodeFailureMessage(err error, stdout, stderr string) string {
	var lines []string
	for _, line := range strings.Split(openCodeTerminalEscape.ReplaceAllString(stderr+"\n"+stdout, ""), "\n") {
		line = strings.TrimRight(line, " \r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "> ") {
			continue
		}
		lines = append(lines, line)
	}
	message := strings.TrimPrefix(strings.TrimSpace(strings.Join(lines, "\n")), "Error: ")
	var exit *exec.ExitError
	if message == "" || !errors.As(err, &exit) {
		message = strings.TrimSpace(err.Error() + "\n" + message)
	}
	return message
}
