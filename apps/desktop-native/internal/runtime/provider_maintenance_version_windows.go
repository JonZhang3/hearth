package runtime

import c "github.com/JonZhang3/hearth/internal/contracts"

func readMaintenancePackageVersion(command ProviderMaintenanceCommand, config c.ProviderInstanceConfig, options ProviderMaintenanceCommandOptions, _ string) (*string, error) {
	// Preserve the maintenance runner's error until Windows command execution is supported.
	_, err := RunNativeProviderMaintenanceCommand(command, config, options)
	return nil, err
}
