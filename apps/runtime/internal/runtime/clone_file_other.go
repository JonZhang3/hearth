//go:build !darwin

package runtime

import "errors"

func cloneFile(string, string) error { return errors.ErrUnsupported }
