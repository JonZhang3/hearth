package providers

import (
	"context"
	"fmt"
)

func RunProbeCommandResult(ctx context.Context, name string, args []string, options ProbeCommandOptions) (ProbeCommandResult, error) {
	return ProbeCommandResult{}, fmt.Errorf("Windows Provider probe command shim has not been implemented")
}
