package runtime

import (
	"errors"
	"net/http"
	"os"
	"path"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// RunProviderInstaller is the confirmed operation's script runner. It
// completes bounded download before preparing environment or starting the process.
// The caller owns method allowlisting, confirmation and post-install probing.
func RunProviderInstaller(command ProviderMaintenanceCommand, config c.ProviderInstanceConfig) (ProviderMaintenanceOutput, error) {
	return runProviderInstaller(nil, command, config)
}
func runProviderInstaller(client *http.Client, command ProviderMaintenanceCommand, config c.ProviderInstanceConfig) (ProviderMaintenanceOutput, error) {
	if command.ScriptURL == nil || *command.ScriptURL == "" {
		return ProviderMaintenanceOutput{}, errors.New("installer script URL is required")
	}
	body, err := DownloadProviderInstaller(client, *command.ScriptURL)
	if err != nil {
		return ProviderMaintenanceOutput{}, err
	}
	cwd, env, err := providerCommandEnvironment(command, config)
	if err != nil {
		return ProviderMaintenanceOutput{}, err
	}
	args := command.Args
	if path.Ext(*command.ScriptURL) == ".ps1" {
		// PowerShell takes a script on stdin line by line, as if typed. Only as a
		// file does it run as a whole and end with an exit code when it fails.
		script, err := writeInstallerScript(body)
		if err != nil {
			return ProviderMaintenanceOutput{}, err
		}
		defer func() { _ = os.Remove(script) }()
		args, body = append(slices.Clip(args), script), nil
	}
	output, err := providers.RunInstallerCommand(command.Command, args, body, providers.CommandOptions{Cwd: cwd, Env: env, Timeout: 10 * time.Minute, MaxBuffer: 10 * 1024, WindowsHide: true})
	return ProviderMaintenanceOutput{Stdout: output.Stdout, Stderr: output.Stderr}, err
}

// writeInstallerScript keeps a downloaded PowerShell script in a temporary file
// of the user's own, which the caller removes.
func writeInstallerScript(body []byte) (string, error) {
	file, err := os.CreateTemp("", "hearth-install-*.ps1")
	if err != nil {
		return "", err
	}
	_, err = file.Write(body)
	if err = errors.Join(err, file.Close()); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}
