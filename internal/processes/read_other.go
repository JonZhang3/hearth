//go:build !windows

package processes

import (
	"context"
	"errors"
)

func readWindows(context.Context) ([]Sample, error) { return nil, errors.ErrUnsupported }
