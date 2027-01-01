package providers

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var piVersionPattern = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)`)

// ResolvePiInstallation requires bridge modules from the selected Pi CLI only.
// Hearth does not bundle Node; the user's Pi installation owns its interpreter.
func ResolvePiInstallation(selected Executable) (string, error) {
	if !filepath.IsAbs(selected.RealPath) {
		return "", fmt.Errorf("resolved Pi executable is required")
	}
	directory := filepath.Dir(selected.RealPath)
	extension := strings.ToLower(filepath.Ext(selected.RealPath))
	if extension == ".cmd" || extension == ".bat" {
		directory = filepath.Join(directory, "node_modules", "@earendil-works", "pi-coding-agent")
	}
	for {
		data, err := os.ReadFile(filepath.Join(directory, "package.json"))
		if err == nil {
			var manifest struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			}
			if json.Unmarshal(data, &manifest) == nil && manifest.Name == "@earendil-works/pi-coding-agent" {
				parts := strings.Split(piVersionPattern.FindString(manifest.Version), ".")
				major, minor := 0, 0
				if len(parts) >= 3 {
					major, _ = strconv.Atoi(parts[0])
					minor, _ = strconv.Atoi(parts[1])
				}
				if major < 1 || major == 1 && minor < 2 {
					return "", fmt.Errorf("selected Pi %s lacks required bridge APIs; Pi 1.2.0 or newer is required", manifest.Version)
				}
				for _, relative := range []string{"dist/index.js", "dist/core/session-manager.js", "dist/core/auth-storage.js", "dist/extensions/mcp/config.js", "dist/extensions/mcp/index.js", "dist/extensions/mcp/oauth.js"} {
					info, err := os.Stat(filepath.Join(directory, filepath.FromSlash(relative)))
					if err != nil || !info.Mode().IsRegular() {
						return "", fmt.Errorf("selected Pi installation is missing %s", relative)
					}
				}
				return directory, nil
			}
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			break
		}
		directory = parent
	}
	return "", fmt.Errorf("selected Pi executable has no supported installation")
}
