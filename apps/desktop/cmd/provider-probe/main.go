// Command hearth-provider-probe checks selected local CLIs without starting a session.
package main

import (
	"context"
	"encoding/json"
	"os"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
)

func main() {
	cwd, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	encoder := json.NewEncoder(os.Stdout)
	for _, name := range []string{"claude", "codex", "opencode", "pi", "agy", "grok"} {
		result := map[string]any{"kind": name, "installed": false}
		selected, err := providers.ResolveExecutable(name, cwd, os.Environ())
		if err == nil {
			result["installed"] = true
			version, probeErr := providers.ProbeVersion(context.Background(), selected, cwd, os.Environ())
			if probeErr != nil {
				err = probeErr
			} else {
				result["version"] = version
			}
			if name == "pi" && err == nil {
				_, err = providers.ResolvePiInstallation(selected)
				result["bridgeModulesAvailable"] = err == nil
			}
		}
		if err != nil {
			result["error"] = err.Error()
		}
		if err := encoder.Encode(result); err != nil {
			panic(err)
		}
	}
}
