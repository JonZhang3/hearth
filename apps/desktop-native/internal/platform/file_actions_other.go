//go:build !darwin && !windows && !linux

package platform

import "errors"

func CopyNativeFile(path string) error {
	return errors.New("Native file clipboard is unavailable on this platform")
}
