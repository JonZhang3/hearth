// Package providers owns native Provider process discovery and supervision.
package providers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/realpath"
)

// Executable is a command found by name. RealPath is the file installed for it,
// past links and the batch files of npm, and tells how it was installed.
type Executable struct {
	Path     string
	RealPath string
}

var ErrExecutableNotFound = errors.New("provider executable not found")

// ResolveExecutable searches only the supplied environment and working
// directory. It never falls back to Hearth dependencies or another installation.
func ResolveExecutable(binary, cwd string, env []string) (Executable, error) {
	return resolveExecutable(binary, cwd, env, providerExecutableAccess)
}

func resolveExecutable(binary, cwd string, env []string, access func(string) error) (Executable, error) {
	if binary == "" || !filepath.IsAbs(cwd) {
		return Executable{}, errors.New("executable and absolute working directory are required")
	}
	candidates := []string{}
	if filepath.IsAbs(binary) {
		candidates = append(candidates, binary)
	} else if strings.ContainsAny(binary, `/\`) {
		candidates = append(candidates, filepath.Join(cwd, binary))
	} else {
		for _, directory := range strings.Split(executableEnvironmentValue(env, "PATH"), string(os.PathListSeparator)) {
			if directory == "" {
				continue
			}
			directory = strings.TrimSuffix(strings.TrimPrefix(directory, `"`), `"`)
			if !filepath.IsAbs(directory) {
				directory = filepath.Join(cwd, directory)
			}
			candidates = append(candidates, filepath.Join(directory, binary))
		}
	}
	for _, candidate := range candidates {
		variants := []string{candidate}
		if runtime.GOOS == "windows" && providerCommandExtension(binary) == "" {
			variants = nil
			extensions, present := executableEnvironment(env, "PATHEXT")
			if !present {
				extensions = ".COM;.EXE;.BAT;.CMD"
			}
			for _, extension := range strings.Split(extensions, ";") {
				variants = append(variants, candidate+extension)
			}
			variants = append(variants, candidate)
		}
		for _, path := range variants {
			if err := access(path); err != nil {
				continue
			}
			real, err := realpath.Resolve(installedFile(path))
			if err != nil {
				continue
			}
			return Executable{Path: filepath.Clean(path), RealPath: real}, nil
		}
	}
	return Executable{}, fmt.Errorf("%w: %s", ErrExecutableNotFound, binary)
}

// Executable discovery follows Object.entries precedence on Windows. Other
// process-environment helpers retain their own normalized-environment semantics.
func executableEnvironment(env []string, key string) (string, bool) {
	if runtime.GOOS == "windows" {
		for _, entry := range env {
			name, value, ok := strings.Cut(entry, "=")
			if ok && strings.EqualFold(name, key) {
				return value, true
			}
		}
	} else {
		for i := len(env) - 1; i >= 0; i-- {
			name, value, ok := strings.Cut(env[i], "=")
			if ok && name == key {
				return value, true
			}
		}
	}
	return "", false
}
func executableEnvironmentValue(env []string, key string) string {
	value, _ := executableEnvironment(env, key)
	return value
}
func providerCommandExtension(command string) string {
	name := filepath.Base(command)
	if name == "." || name == ".." {
		return ""
	}
	index := strings.LastIndexByte(name, '.')
	if index <= 0 {
		return ""
	}
	return name[index:]
}

func environment(env []string, key string) string {
	for i := len(env) - 1; i >= 0; i-- {
		name, value, ok := strings.Cut(env[i], "=")
		if ok && (name == key || runtime.GOOS == "windows" && strings.EqualFold(name, key)) {
			return value
		}
	}
	return ""
}

var versionPattern = regexp.MustCompile(`\b\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?`)

var versionLine = regexp.MustCompile(`(?m)^\s*(v?\d+\.\d+\.\d+\S*)\s*$`)

// PrintedVersion is what a CLI answered to --version. Pi before 0.80 answers on
// stderr, where warnings of Node or a wrapper can name other versions.
func PrintedVersion(stdout, stderr string) string {
	if text := strings.TrimSpace(stdout); text != "" {
		return text
	}
	if lines := versionLine.FindAllStringSubmatch(stderr, -1); len(lines) > 0 {
		return lines[len(lines)-1][1]
	}
	return strings.TrimSpace(stderr)
}

// ProbeVersion executes the selected CLI directly. It does not start a shell,
// inject a Node runtime, authenticate an account, or infer model availability.
func ProbeVersion(ctx context.Context, selected Executable, cwd string, env []string) (string, error) {
	if !filepath.IsAbs(selected.Path) || !filepath.IsAbs(cwd) {
		return "", errors.New("absolute executable and working directory required")
	}
	extension := strings.ToLower(filepath.Ext(selected.Path))
	if runtime.GOOS == "windows" && (extension == ".cmd" || extension == ".bat") {
		return "", errors.New("Windows command shim launching has not been ported yet")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, selected.Path, "--version")
	command.Dir = cwd
	command.Env = env
	command.WaitDelay = time.Second
	output, diagnostics := &limitedOutput{remaining: 64 * 1024}, &OutputTail{}
	command.Stdout, command.Stderr = output, diagnostics
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("provider version probe failed: %w", err)
	}
	version := versionPattern.FindString(PrintedVersion(output.value.String(), diagnostics.String()))
	if version == "" {
		return "", errors.New("provider returned no recognized version")
	}
	return version, nil
}

type limitedOutput struct {
	value     strings.Builder
	remaining int
}

func (w *limitedOutput) Write(data []byte) (int, error) {
	if len(data) > w.remaining {
		return 0, errors.New("provider version output exceeds limit")
	}
	w.remaining -= len(data)
	return w.value.Write(data)
}
