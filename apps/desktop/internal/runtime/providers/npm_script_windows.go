package providers

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// npm installs a CLI on Windows as a batch file that starts the package's
// program, or its script with Node. These are the lines that do so.
var (
	npmProgramLine = regexp.MustCompile(`(?mi)^"%dp0%\\([^"%]+\.exe)"[ \t]+%\*[ \t]*\r?$`)
	npmScriptLine  = regexp.MustCompile(`(?mi)& "%_prog%"[ \t]+"%dp0%\\([^"%]+)"[ \t]+%\*[ \t]*\r?$`)
	// npm's own batch file. It would first look for a newer npm among the global
	// packages; the one beside Node serves as well.
	npmOwnLine  = regexp.MustCompile(`(?mi)^[ \t]*SET "NPM_CLI_JS=%~dp0\\(node_modules\\npm\\bin\\npm-cli\.js)"[ \t]*\r?$`)
	npmNodeLine = regexp.MustCompile(`(?mi)^[ \t]*SET "_prog=node"[ \t]*\r?$`)
)

// npmTarget is the file that the batch file npm wrote at path runs, and whether
// Node runs it. It is empty for any other batch file.
func npmTarget(path string) (target string, node bool) {
	info, err := os.Stat(path)
	if err != nil || info.Size() > 16*1024 {
		return "", false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	match := npmProgramLine.FindSubmatch(raw)
	if match == nil && npmNodeLine.Match(raw) {
		match, node = npmScriptLine.FindSubmatch(raw), true
	}
	if match == nil {
		match, node = npmOwnLine.FindSubmatch(raw), true
	}
	if match == nil {
		return "", false
	}
	target = filepath.Join(filepath.Dir(path), string(match[1]))
	if info, err := os.Stat(target); err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return target, node
}

// installedFile is the file of the package that a command npm installed runs.
func installedFile(path string) string {
	if commandScript(path) {
		if target, _ := npmTarget(path); target != "" {
			return target
		}
	}
	return path
}

// resolveProgram finds what to run without cmd.exe where it can. The batch
// file of npm passes arguments through it, which would read them as commands.
func resolveProgram(name, cwd string, env []string) (Launch, error) {
	selected, err := resolveLaunch(name, cwd, env)
	if err != nil {
		return Launch{}, err
	}
	direct := Launch{Path: selected.Path}
	if !commandScript(selected.Path) {
		return direct, nil
	}
	target, node := npmTarget(selected.Path)
	if target == "" {
		return direct, nil
	}
	if !node {
		return Launch{Path: target}, nil
	}
	// As the batch file does, prefer the Node beside it.
	runner, err := resolveLaunch(filepath.Join(filepath.Dir(selected.Path), "node.exe"), cwd, env)
	if err != nil {
		runner, err = resolveLaunch("node", cwd, env)
	}
	if err != nil || !strings.EqualFold(filepath.Ext(runner.Path), ".exe") {
		return direct, nil
	}
	return Launch{Path: runner.Path, Args: []string{target}}, nil
}
