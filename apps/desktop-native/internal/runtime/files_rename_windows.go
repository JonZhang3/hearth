package runtime

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
)

func renameFileExclusive(root *os.Root, source, target string) error {
	parent, err := filepath.EvalSymlinks(filepath.Join(root.Name(), filepath.Dir(source)))
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root.Name(), parent)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("Rename parent escapes its Workspace")
	}
	from, err := windows.UTF16PtrFromString(filepath.Join(parent, filepath.Base(source)))
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(filepath.Join(parent, filepath.Base(target)))
	if err != nil {
		return err
	}
	return windows.MoveFile(from, to)
}

func fileChangeTime(info os.FileInfo) int64 { return info.ModTime().UnixNano() }

func fileReadFlags() int { return os.O_RDONLY }
