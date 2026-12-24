package runtime

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// piModelsTestTimeout bounds a connection test. Pi retries unreachable
// servers for several seconds before it reports an error.
var piModelsTestTimeout = 30 * time.Second

// testPiModelsProvider asks Pi to answer one prompt through provider. Pi runs
// in a temporary agent directory that holds only this entry, so the real
// models.json and auth.json are neither read nor changed, and credentials the
// instance binds from the environment are removed so only the key in the form
// is tried.
func testPiModelsProvider(ctx context.Context, config c.ProviderInstanceConfig, source map[string]string, home string, provider c.CustomProvider) (*c.ProviderConnectionTestResult, error) {
	dir, err := os.MkdirTemp("", "hearth-pi-test-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := writePiModelsFile(filepath.Join(dir, "models.json"), "", []c.CustomProvider{provider}); err != nil {
		return nil, err
	}
	env, err := BuildProviderEnvironment(config, source, nil, home, dir)
	if err != nil {
		return nil, err
	}
	keep := piModelsKeyVariable(provider.APIKey)
	for key := range env {
		if key != keep && piModelsCredentialVariable(key) {
			delete(env, key)
		}
	}
	env["PI_CODING_AGENT_DIR"], env["PI_SKIP_VERSION_CHECK"] = dir, "1"
	secrets := []string{provider.APIKey}
	if keep != "" {
		secrets = append(secrets, env[keep])
	}

	ctx, cancel := context.WithTimeout(ctx, piModelsTestTimeout)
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
	options := providers.ProbeCommandOptions{Cwd: dir, Env: probeEnvironmentEntries(env), Kind: "pi"}
	model := ""
	if len(provider.Models) > 0 {
		model = provider.Models[0].ID
	} else {
		models, err := readPiCatalog(ctx, config, options)
		if err != nil {
			return finish(err.Error()), nil
		}
		for _, item := range models {
			if item.Provider != nil && *item.Provider == provider.ID {
				model = strings.TrimPrefix(item.ID, provider.ID+"/")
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
	err = providers.LaunchProviderProcess(config.BinaryPath, dir, options.Env, func(path providers.Launch) error {
		cmd := path.Command(ctx, "--print", "--no-session", "--no-tools", "--no-extensions", "--no-skills", "--no-context-files", "--model", provider.ID+"/"+model, "Reply with OK.")
		cmd.Dir, cmd.Env, cmd.WaitDelay = dir, options.Env, time.Second
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		return runCommandTree(cmd)
	})
	if err == nil {
		result.OK, result.Reason = true, ""
		return finish(""), nil
	}
	message := strings.TrimSpace(stderr.String())
	if message == "" {
		message = strings.TrimSpace(stdout.String())
	}
	var exit *exec.ExitError
	if message == "" || !errors.As(err, &exit) {
		message = strings.TrimSpace(err.Error() + "\n" + message)
	}
	return finish(message), nil
}

// piModelsKeyVariable names the variable an apiKey of "$NAME" or "${NAME}"
// reads, which the test must keep.
func piModelsKeyVariable(key string) string {
	if !strings.HasPrefix(key, "$") || strings.HasPrefix(key, "$$") {
		return ""
	}
	return strings.Trim(key[1:], "{}")
}

func piModelsCredentialVariable(key string) bool {
	for _, suffix := range []string{"_API_KEY", "_TOKEN", "_ACCESS_KEY_ID", "_SECRET_ACCESS_KEY"} {
		if strings.HasSuffix(key, suffix) {
			return true
		}
	}
	return key == "GOOGLE_APPLICATION_CREDENTIALS" || key == "AWS_PROFILE"
}

// connectionTestMessage keeps the end of a failure, where the cause is,
// after masking keys: a cut made first could leave part of a key unmasked.
func connectionTestMessage(message string, secrets []string) string {
	message = maskPiModelsSecrets(message, secrets)
	const limit = 600
	if len(message) <= limit {
		return message
	}
	start := len(message) - limit
	for start < len(message) && !utf8.RuneStart(message[start]) {
		start++
	}
	return message[start:]
}

// maskPiModelsSecrets hides keys that a server may echo in its error.
func maskPiModelsSecrets(message string, secrets []string) string {
	for _, secret := range secrets {
		if len(secret) >= 4 {
			message = strings.ReplaceAll(message, secret, "••••")
		}
	}
	return message
}
