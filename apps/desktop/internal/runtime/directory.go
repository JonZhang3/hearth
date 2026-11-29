package runtime

import (
	"github.com/JonZhang3/hearth/internal/contracts"
	"os"
	"path/filepath"
	"strings"
)

// ResolveDirectory uses the host's home and filesystem, never the UI's cwd.
func ResolveDirectory(input string) (string, error) {
	if input == "~" || strings.HasPrefix(input, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		input = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(input, "~"), "/"))
	}
	if !filepath.IsAbs(input) {
		return "", &contracts.RuntimeError{Code: "INVALID_DIRECTORY", Message: "Choose an absolute host directory."}
	}
	path, err := filepath.EvalSymlinks(input)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", &contracts.RuntimeError{Code: "INVALID_DIRECTORY", Message: "Choose a host directory."}
	}
	return path, nil
}
