package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// HearthmateMcpMode is the private subprocess entry through which an agent starts a
// stdio MCP server of its role. Agents differ in what they accept for such a server:
// some have no working directory, some take a value that begins with "!" for a command,
// and some pass on few variables. They all get this command instead, with the name of a
// private file that holds the real one and its secrets.
const HearthmateMcpMode = "--hearthmate-mcp"

// hearthmateMcpCommand is the content of that file. Env adds to the agent's.
type hearthmateMcpCommand struct {
	Command   string            `json:"command"`
	Args      []string          `json:"args"`
	Env       map[string]string `json:"env"`
	Directory string            `json:"directory"`
}

// hearthmateDirectory is where a stdio server of a role runs. Without a directory of
// its own that is Hearth's, so that what it writes stays out of the Project.
func (s *McpSettings) hearthmateDirectory(config c.McpConfig) string {
	if config.Cwd == "" {
		return s.defaultWorkingDirectory()
	}
	return ExpandProviderHome(config.Cwd, s.home, s.home)
}

// hearthmateCommands prepares the stdio servers among records for a launch with env:
// each gets its command in its binding, with a private file that goes with the launch.
func (s *McpSettings) hearthmateCommands(launch *mcpLaunch, records []mcpManagedRecord, bindings map[string]mcpSessionBinding, env map[string]string) error {
	files, names := map[string]any{}, map[string]string{}
	for i, record := range records {
		if record.Config.Type != "stdio" {
			continue
		}
		config, state, _ := record.resolved(env)
		if state != "" {
			return mcpError("MCP_ENV_MISSING")
		}
		if config.Cwd == "" {
			if err := os.MkdirAll(s.defaultWorkingDirectory(), 0o755); err != nil {
				return err
			}
		}
		names[record.ID] = fmt.Sprintf("%d.json", i)
		files[names[record.ID]] = s.hearthmateCommand(config, env)
	}
	if len(files) == 0 {
		return nil
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	directory, err := launch.privateFiles(s.storage.agentLaunchDirectory(), "hearth-mcp-*", files)
	if err != nil {
		return err
	}
	for id, name := range names {
		binding := bindings[id]
		binding.command = []string{executable, HearthmateMcpMode, filepath.Join(directory, name)}
		bindings[id] = binding
	}
	return nil
}

// hearthmateCommand is the content of the private file for config. Agents may keep their
// PATH from the servers they start, so it is in there too.
func (s *McpSettings) hearthmateCommand(config c.McpConfig, env map[string]string) hearthmateMcpCommand {
	values := map[string]string{}
	for name, value := range env {
		if strings.EqualFold(name, "PATH") {
			values[name] = value
		}
	}
	for name, value := range config.Env {
		values[name] = value
	}
	return hearthmateMcpCommand{Command: config.Command, Args: config.Args, Env: values, Directory: s.hearthmateDirectory(config)}
}

// RunHearthmateMcp runs the server that file describes on this process's streams.
func RunHearthmateMcp(file string) error {
	raw, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var command hearthmateMcpCommand
	if err := json.Unmarshal(raw, &command); err != nil {
		return errors.New("the MCP server's command is damaged")
	}
	for name, value := range command.Env {
		if err := os.Setenv(name, value); err != nil {
			return err
		}
	}
	if err := os.Chdir(command.Directory); err != nil {
		return err
	}
	return runMcpCommand(command.Command, command.Args)
}
