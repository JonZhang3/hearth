//go:build linux

package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func prepareExternalDiscoveryCommand(*exec.Cmd) {}
func discoverExternalApplications() map[string]string {
	home, _ := os.UserHomeDir()
	dataHome, ok := os.LookupEnv("XDG_DATA_HOME")
	if !ok {
		dataHome = filepath.Join(home, ".local", "share")
	}
	dataDirs, ok := os.LookupEnv("XDG_DATA_DIRS")
	if !ok {
		dataDirs = "/usr/local/share:/usr/share"
	}
	roots := append([]string{dataHome}, strings.Split(dataDirs, ":")...)
	allowed := map[string]bool{}
	for _, definition := range externalApplicationDefinitions {
		for _, name := range definition.Commands {
			allowed[strings.ToLower(name)] = true
		}
	}
	found := map[string]string{}
	remaining := 5000
	for _, root := range roots {
		if root == "" {
			continue
		}
		for _, path := range collectExternalFiles(filepath.Join(root, "applications"), ".desktop", 0) {
			if remaining == 0 {
				return found
			}
			remaining--
			raw, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			executable := desktopEntryExecutable(string(raw))
			name := strings.ToLower(filepath.Base(executable))
			if !allowed[name] || found[name] != "" {
				continue
			}
			candidate := executable
			if !filepath.IsAbs(candidate) {
				candidate = externalCommand(candidate)
			}
			if externalPathExists(candidate, true) {
				found[name] = externalRealPath(candidate)
			}
		}
	}
	return found
}
