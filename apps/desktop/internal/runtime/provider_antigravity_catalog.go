package runtime

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// antigravityCatalog is what a signed-in Antigravity offers.
type antigravityCatalog struct {
	auth   c.ProviderAuth
	models []c.ProviderModel
	modes  []string // The Chat's permission modes that work with it.
}

// readAntigravityCatalog asks Antigravity for its models and modes. Only a session
// tells them, and Antigravity saves every session, so this one is deleted.
func readAntigravityCatalog(ctx context.Context, config c.ProviderInstanceConfig, options providers.ProbeCommandOptions, env map[string]string, home string) (antigravityCatalog, error) {
	catalog := antigravityCatalog{auth: c.ProviderAuth{Status: "unknown"}, models: []c.ProviderModel{}}
	// An empty folder has no project settings that Antigravity would load.
	folder, err := os.MkdirTemp("", "hearth-antigravity-*")
	if err != nil {
		return catalog, err
	}
	defer func() { _ = os.RemoveAll(folder) }()
	options.Cwd = folder
	process, finish, err := startAntigravityReader(ctx, config, options)
	if err != nil {
		return catalog, err
	}
	defer func() {
		finish()
		if process.session != "" {
			discardAntigravitySession(config, folder, env, home, process.session)
		}
	}()
	if err = process.initialize(ctx); err == nil {
		err = process.open(ctx, folder, "")
	}
	var failure chatFailure
	if errors.As(err, &failure) && failure.reason == c.ChatFailureSignIn {
		catalog.auth = c.ProviderAuth{Status: "unauthenticated", LoginCommand: "agy login"}
		return catalog, nil
	}
	if err != nil {
		return catalog, err
	}
	catalog.auth.Status = "authenticated"
	offered := process.option("mode").values()
	for _, mode := range []string{"antigravity-default", "antigravity-accept-edits", "antigravity-auto"} {
		if slices.Contains(offered, antigravityModes[mode]) {
			catalog.modes = append(catalog.modes, mode)
		}
	}
	models := process.option("model")
	for _, choice := range models.Options {
		// The efforts on offer are those of the chosen model.
		if err := process.configure(ctx, "model", choice.Value); err != nil {
			return catalog, err
		}
		effort, images := process.option("thought_level"), true
		reasoning := len(effort.Options) > 0
		catalog.models = append(catalog.models, c.ProviderModel{
			ID: choice.Value, Name: choice.Name, IsDefault: choice.Value == models.CurrentValue, SupportsImages: &images,
			Reasoning: &reasoning, ReasoningEfforts: effort.values(), DefaultReasoningEffort: effort.CurrentValue,
			ServiceTiers: []string{}, Availability: "available",
		})
	}
	if len(catalog.models) == 0 {
		return catalog, errors.New("Antigravity did not report any models")
	}
	return catalog, nil
}

// startAntigravityReader launches an Antigravity that answers questions about its
// models and sessions and serves no Chat. finish ends it and waits for its exit.
func startAntigravityReader(parent context.Context, config c.ProviderInstanceConfig, options providers.ProbeCommandOptions) (process *antigravityProcess, finish func(), err error) {
	ctx, cancel := context.WithCancel(parent)
	cmd, input, output, err := startCatalogCommand(ctx, config.BinaryPath, append([]string{"acp"}, config.LaunchArgs...), options)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	process = &antigravityProcess{lineProcess: &lineProcess{cmd: cmd, in: input, lines: make(chan []byte), exited: make(chan struct{}), errors: &providers.OutputTail{}}}
	go func() {
		defer close(process.lines)
		defer close(process.exited)
		defer func() { _ = cmd.Wait() }()
		for output.Scan() {
			select {
			case process.lines <- append([]byte(nil), output.Bytes()...):
			case <-ctx.Done():
				return
			}
		}
	}()
	return process, func() {
		defer cancel()
		// It writes a session until it exits, which it does without input.
		_ = input.Close()
		grace := time.After(3 * time.Second)
		for open := true; open; {
			select {
			case _, open = <-process.lines:
			case <-grace:
				cancel()
				grace = nil
			}
		}
	}, nil
}
