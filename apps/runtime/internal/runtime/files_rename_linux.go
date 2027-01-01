package runtime

import (
	"golang.org/x/sys/unix"
	"os"
	"path"
	"syscall"
)

func renameFileExclusive(root *os.Root, source, target string) error {
	parent, err := root.Open(path.Dir(source))
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	return unix.Renameat2(int(parent.Fd()), path.Base(source), int(parent.Fd()), path.Base(target), unix.RENAME_NOREPLACE)
}

func fileChangeTime(info os.FileInfo) int64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return stat.Ctim.Nano()
	}
	return info.ModTime().UnixNano()
}

func fileReadFlags() int { return os.O_RDONLY | unix.O_NONBLOCK }
