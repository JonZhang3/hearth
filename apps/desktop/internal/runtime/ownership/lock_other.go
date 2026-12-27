//go:build !darwin && !linux && !windows

package ownership

import (
	"fmt"
	"os"
)

const lockOpenFlags = 0

func acquireFile(*os.File) error {
	return fmt.Errorf("Runtime ownership is unsupported on this platform")
}

func releaseFile(*os.File) error { return nil }
