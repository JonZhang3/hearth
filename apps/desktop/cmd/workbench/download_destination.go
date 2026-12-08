package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/text/unicode/norm"
)

type downloadDestination struct {
	path, name      string
	parent          os.FileInfo
	caseInsensitive bool
}

// Resolve and probe the selected directory off the UI thread. Filesystem rules
// can differ across volumes, including volumes mounted on the same machine.
func resolveDownloadDestination(destination string) (downloadDestination, error) {
	path, err := filepath.Abs(destination)
	if err != nil {
		return downloadDestination{}, err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return downloadDestination{}, err
	}
	info, err := os.Stat(parent)
	if err != nil {
		return downloadDestination{}, err
	}
	// On Windows, SameFile resolves the file ID lazily. Load it off the UI thread.
	if !os.SameFile(info, info) {
		return downloadDestination{}, errors.New("Cannot identify the download folder")
	}
	probe, err := os.CreateTemp(parent, ".hearth-download-é-A-*")
	if err != nil {
		return downloadDestination{}, err
	}
	probePath := probe.Name()
	defer func() { _ = os.Remove(probePath) }()
	if err := probe.Close(); err != nil {
		return downloadDestination{}, err
	}

	probeName := filepath.Base(probePath)
	caseInsensitive, err := downloadProbeExists(parent, strings.Replace(probeName, "-A-", "-a-", 1))
	if err != nil {
		return downloadDestination{}, err
	}
	normalizesUnicode, err := downloadProbeExists(parent, norm.NFD.String(probeName))
	if err != nil {
		return downloadDestination{}, err
	}
	basename := filepath.Base(path)
	name := basename
	if runtime.GOOS == "windows" {
		name = strings.TrimRight(name, " .")
	}
	if normalizesUnicode {
		name = norm.NFC.String(name)
	}
	return downloadDestination{path: filepath.Join(parent, basename), name: name, parent: info, caseInsensitive: caseInsensitive}, nil
}

func downloadProbeExists(parent, name string) (bool, error) {
	_, err := os.Lstat(filepath.Join(parent, name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (d downloadDestination) sameFile(other downloadDestination) bool {
	if filepath.Dir(d.path) != filepath.Dir(other.path) && !os.SameFile(d.parent, other.parent) {
		return false
	}
	return d.name == other.name || (d.caseInsensitive && strings.EqualFold(d.name, other.name))
}
