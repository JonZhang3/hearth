package app

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// OpenShellLayout restores only renderer-owned layout preferences, separate from
// the Runtime database. Like the original localStorage, unavailable persistence
// does not prevent in-memory navigation. report receives write failures only.
func OpenShellLayout(path string, report func(error)) *ShellLayout {
	if !filepath.IsAbs(path) {
		panic("shell preference path must be absolute")
	}
	type values struct {
		Open  *bool    `json:"hearth-shell-sidebar-open"`
		Width *float32 `json:"hearth-shell-sidebar-width"`
	}
	open, width := true, float32(256)
	if raw, err := os.ReadFile(path); err == nil {
		var saved values
		if json.Unmarshal(raw, &saved) == nil {
			if saved.Open != nil {
				open = *saved.Open
			}
			if saved.Width != nil {
				width = *saved.Width
			}
		}
	}
	return NewShellLayout(open, width, func(open bool, width float32) {
		err := func() error {
			raw, err := json.Marshal(values{&open, &width})
			if err != nil {
				return err
			}
			if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return err
			}
			file, err := os.CreateTemp(filepath.Dir(path), ".shell-preferences-*")
			if err != nil {
				return err
			}
			defer func() { _ = os.Remove(file.Name()) }()
			if _, err = file.Write(raw); err != nil {
				_ = file.Close()
				return err
			}
			if err = file.Close(); err != nil {
				return err
			}
			return os.Rename(file.Name(), path)
		}()
		if err != nil && report != nil {
			report(err)
		}
	})
}
