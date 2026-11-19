package runtime

import (
	"errors"
	"net/http"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers"
)

// RunNativeProviderInstaller is the confirmed operation's script runner. It
// completes bounded download before preparing environment or starting the process.
// The caller owns method allowlisting, confirmation and post-install probing.
func RunNativeProviderInstaller(command ProviderMaintenanceCommand, config c.ProviderInstanceConfig) (ProviderMaintenanceOutput, error) {
	return runNativeProviderInstaller(nil, command, config)
}
func runNativeProviderInstaller(client *http.Client, command ProviderMaintenanceCommand, config c.ProviderInstanceConfig) (ProviderMaintenanceOutput, error) {
	if command.ScriptURL == nil || *command.ScriptURL == "" {
		return ProviderMaintenanceOutput{}, errors.New("installer script URL is required")
	}
	body, err := DownloadProviderInstaller(client, *command.ScriptURL)
	if err != nil {
		return ProviderMaintenanceOutput{}, err
	}
	cwd, env, err := nativeProviderCommandEnvironment(command, config)
	if err != nil {
		return ProviderMaintenanceOutput{}, err
	}
	output, err := providers.RunInstallerCommand(command.Command, command.Args, body, providers.CommandOptions{Cwd: cwd, Env: env, Timeout: 10 * time.Minute, MaxBuffer: 10 * 1024, WindowsHide: true})
	return ProviderMaintenanceOutput{Stdout: output.Stdout, Stderr: output.Stderr}, err
}
