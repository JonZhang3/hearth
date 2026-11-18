//go:build !windows

package runtime

import (
	"regexp"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func readMaintenancePackageVersion(command ProviderMaintenanceCommand, config c.ProviderInstanceConfig, options ProviderMaintenanceCommandOptions, label string) (*string, error) {
	output, err := RunNativeProviderMaintenanceCommand(command, config, options)
	if err != nil {
		return nil, err
	}
	match := regexp.MustCompile(`(?im)^[\t\n\f\r ]*` + label + `:[\t\n\f\r ]*(.+)$`).FindStringSubmatch(output.Stdout)
	if match == nil {
		return nil, nil
	}
	return NormalizeProviderMaintenanceVersion(&match[1]), nil
}
