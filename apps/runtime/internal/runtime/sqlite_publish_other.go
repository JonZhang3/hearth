//go:build !darwin && !linux && !windows

package runtime

import "errors"

func publishSQLiteDatabase(_, _ string) error {
	return errors.ErrUnsupported
}
