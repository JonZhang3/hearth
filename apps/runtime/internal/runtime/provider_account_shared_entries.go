package runtime

import (
	"errors"
	"os"
	"syscall"
)

func accountOptionalStat(path string, link bool) (os.FileInfo, error) {
	var info os.FileInfo
	var err error
	if link {
		info, err = os.Lstat(path)
	} else {
		info, err = os.Stat(path)
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil, nil
	}
	return info, err
}
