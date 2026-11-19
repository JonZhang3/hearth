//go:build !darwin && !linux && !windows

package runtime

import (
	"errors"
	"os"
)

func renameFileExclusive(root *os.Root, source, target string) error {
	return errors.New("Exclusive file rename is not supported on this platform")
}

func fileChangeTime(info os.FileInfo) int64 { return info.ModTime().UnixNano() }

func fileReadFlags() int { return os.O_RDONLY }
