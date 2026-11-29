package runtime

import (
	"golang.org/x/sys/unix"
	"os"
	"path"
	"syscall"
)

// Rename against a retained parent descriptor; an external creator must never
// be overwritten between the conflict check and the actual rename.
func renameFileExclusive(root *os.Root, source, target string) error {
	parent, err := root.Open(path.Dir(source))
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	sourceInfo, sourceError := root.Lstat(source)
	targetInfo, targetError := root.Lstat(target)
	if sourceError == nil && targetError == nil && os.SameFile(sourceInfo, targetInfo) {
		entries, err := parent.ReadDir(-1)
		if err != nil {
			return err
		}
		exactTarget := false
		for _, entry := range entries {
			if entry.Name() == path.Base(target) {
				exactTarget = true
				break
			}
		}
		if !exactTarget {
			return unix.Renameat(int(parent.Fd()), path.Base(source), int(parent.Fd()), path.Base(target))
		}
	}
	return unix.RenameatxNp(int(parent.Fd()), path.Base(source), int(parent.Fd()), path.Base(target), unix.RENAME_EXCL)
}

func fileChangeTime(info os.FileInfo) int64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return stat.Ctimespec.Nano()
	}
	return info.ModTime().UnixNano()
}

func fileReadFlags() int { return os.O_RDONLY | unix.O_NONBLOCK }
