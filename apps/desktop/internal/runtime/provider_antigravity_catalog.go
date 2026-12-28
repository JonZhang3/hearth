package runtime

import (
	"context"
	"errors"
	"os"
	"slices"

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
	catalog.models, err = process.models(ctx, "thought_level")
	return catalog, err
}

// startAntigravityReader is startACPReader for Antigravity.
func startAntigravityReader(ctx context.Context, config c.ProviderInstanceConfig, options providers.ProbeCommandOptions) (*antigravityProcess, func(), error) {
	process, finish, err := startACPReader(ctx, "Antigravity", config.BinaryPath, append([]string{"acp"}, config.LaunchArgs...), options)
	return &antigravityProcess{acpProcess: process}, finish, err
}
