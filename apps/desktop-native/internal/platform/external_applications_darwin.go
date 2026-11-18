//go:build darwin

package platform

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func prepareExternalDiscoveryCommand(*exec.Cmd) {}
func discoverExternalApplications() map[string]string {
	home, _ := os.UserHomeDir()
	directories := []string{filepath.Join(home, "Applications"), "/Applications", "/System/Applications", "/System/Applications/Utilities", "/System/Library/CoreServices"}
	found := map[string]string{}
	names := []string{}
	for _, definition := range externalApplicationDefinitions {
		for _, name := range definition.MacBundleNames {
			key := strings.ToLower(strings.TrimSpace(name))
			names = append(names, key)
			for _, directory := range directories {
				candidate := filepath.Join(directory, name)
				if externalPathExists(candidate, false) {
					found[key] = externalRealPath(candidate)
				}
			}
		}
	}
	queries := make([]string, 0, len(names))
	allowed := map[string]bool{}
	for _, name := range names {
		allowed[name] = true
		literal := strings.ReplaceAll(strings.ReplaceAll(name, `\`, `\\`), "'", `\'`)
		queries = append(queries, "kMDItemFSName == '"+literal+"'cd")
	}
	paths := strings.Split(runExternalDiscovery("/usr/bin/mdfind", strings.Join(queries, " || ")), "\n")
	for i, candidate := range paths {
		if i >= 5000 {
			break
		}
		key := strings.ToLower(strings.TrimSpace(filepath.Base(candidate)))
		if allowed[key] && found[key] == "" && externalPathExists(candidate, false) {
			found[key] = externalRealPath(candidate)
		}
	}
	return found
}

func runExternalDiscovery(command string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, args...)
	prepareExternalDiscoveryCommand(cmd)
	raw, err := cmd.Output()
	if err != nil {
		return ""
	}
	return string(raw)
}
