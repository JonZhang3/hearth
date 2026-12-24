package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/realpath"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Pi's RPC reports only Provider IDs. The Providers it includes, with their
// names, come from the pi-ai package installed alongside the Pi executable.
const piBuiltinProvidersTimeout = 5 * time.Second

// piBuiltinProvidersScript prints pi-ai's built-in Providers as JSON.
const piBuiltinProvidersScript = `const m = await import(process.argv[1]);
const list = typeof m.builtinProviders === "function" ? m.builtinProviders() : m.builtinProviders;
process.stdout.write(JSON.stringify((list ?? []).map((p) => ({ id: p.id, name: p.name }))));`

type piBuiltinProvidersEntry struct {
	modified time.Time
	size     int64
	choices  []c.CustomProviderChoice
	err      error
}

// piBuiltinProvidersCache keys a read by the pi-ai module path, and keeps it
// while that file is unchanged, so an update of Pi reads its list again. A
// failed read is kept too: every catalog read would otherwise wait for it.
var piBuiltinProvidersCache sync.Map

// readPiBuiltinProviders lists the Providers the Pi executable includes, by
// name. It fails when Pi was not installed as a Node package.
func readPiBuiltinProviders(ctx context.Context, binary, cwd string, env []string) ([]c.CustomProviderChoice, error) {
	resolved, err := resolveProviderExecutable(binary, cwd, env)
	if err != nil {
		return nil, err
	}
	module, err := piAIProvidersModule(resolved)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(module)
	if err != nil {
		return nil, err
	}
	if cached, ok := piBuiltinProvidersCache.Load(module); ok {
		entry := cached.(piBuiltinProvidersEntry)
		if entry.modified.Equal(info.ModTime()) && entry.size == info.Size() {
			return slices.Clone(entry.choices), entry.err
		}
	}
	choices, err := listPiBuiltinProviders(ctx, module, cwd, env)
	if err != nil && ctx.Err() != nil {
		// The caller gave up; a later read may still succeed.
		return nil, err
	}
	piBuiltinProvidersCache.Store(module, piBuiltinProvidersEntry{modified: info.ModTime(), size: info.Size(), choices: choices, err: err})
	return slices.Clone(choices), err
}

// listPiBuiltinProviders imports the pi-ai module with Node and lists its
// built-in Providers, sorted by name.
func listPiBuiltinProviders(ctx context.Context, module, cwd string, env []string) ([]c.CustomProviderChoice, error) {
	node, err := resolveProviderExecutable("node", cwd, env)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, piBuiltinProvidersTimeout)
	defer cancel()
	urlPath := filepath.ToSlash(module)
	if !strings.HasPrefix(urlPath, "/") {
		urlPath = "/" + urlPath // A drive letter is not the host.
	}
	cmd := exec.CommandContext(ctx, node, "--input-type=module", "-e", piBuiltinProvidersScript, (&url.URL{Scheme: "file", Path: urlPath}).String())
	cmd.Dir, cmd.Env, cmd.WaitDelay = cwd, env, time.Second
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	var listed []struct{ ID, Name string }
	if err := json.Unmarshal(stdout.Bytes(), &listed); err != nil {
		return nil, err
	}
	choices := []c.CustomProviderChoice{}
	for _, provider := range listed {
		if provider.ID == "" {
			continue
		}
		if provider.Name == "" {
			provider.Name = provider.ID
		}
		choices = append(choices, c.CustomProviderChoice{ID: provider.ID, Name: provider.Name})
	}
	slices.SortFunc(choices, func(a, b c.CustomProviderChoice) int {
		if compared := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); compared != 0 {
			return compared
		}
		return strings.Compare(a.ID, b.ID)
	})
	return choices, nil
}

// resolveProviderExecutable finds name the way a Provider launch would,
// without starting it.
func resolveProviderExecutable(name, cwd string, env []string) (string, error) {
	resolved := ""
	err := providers.LaunchProviderProcess(name, cwd, env, func(path providers.Launch) error {
		program := path.Program()
		info, err := os.Stat(program)
		if err != nil {
			return err
		}
		// Windows has no such permission, and its launch finds only programs.
		if info.IsDir() || goruntime.GOOS != "windows" && info.Mode()&0o111 == 0 {
			return &os.PathError{Op: "stat", Path: program, Err: syscall.ENOENT}
		}
		resolved = program
		return nil
	})
	return resolved, err
}

// piAIProvidersModule finds the pi-ai module the Pi executable loads: in its
// own package's node_modules, or hoisted beside it.
func piAIProvidersModule(binary string) (string, error) {
	path, err := realpath.Resolve(binary)
	if err != nil {
		return "", err
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		candidate := filepath.Join(dir, "node_modules", "@earendil-works", "pi-ai", "dist", "providers", "all.js")
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
		if parent := filepath.Dir(dir); parent == dir {
			break
		}
	}
	return "", errors.New("Pi's Provider list is not available")
}

// piProviderNames names the Providers of Pi's models: models.json names its
// own entries, and pi-ai names the rest. Either may be missing.
func piProviderNames(ctx context.Context, binary string, options providers.ProbeCommandOptions) map[string]string {
	names := map[string]string{}
	if builtins, err := readPiBuiltinProviders(ctx, binary, options.Cwd, options.Env); err == nil {
		for _, provider := range builtins {
			names[provider.ID] = provider.Name
		}
	}
	for _, entry := range options.Env {
		if dir, ok := strings.CutPrefix(entry, "PI_CODING_AGENT_DIR="); ok && dir != "" {
			if document, err := readPiModelsFile(filepath.Join(dir, "models.json")); err == nil {
				for _, provider := range document.Providers {
					if provider.Name != "" {
						names[provider.ID] = provider.Name
					}
				}
			}
		}
	}
	return names
}
