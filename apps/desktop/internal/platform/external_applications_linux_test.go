//go:build linux

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDesktopEntryExecutable(t *testing.T) {
	for exec, want := range map[string]string{
		"/usr/share/code/code --new-window %F":                                  "/usr/share/code/code",
		`"/opt/My Editor/idea" %f`:                                              "/opt/My Editor/idea",
		"env BAMF_DESKTOP_FILE_HINT=/var/lib/snapd/a.desktop /snap/bin/code %F": "/snap/bin/code",
		`/usr/bin/env -u GTK_PATH "TITLE=My Editor" 'codium' %F`:                "codium",
		"env ONLY=variables":                                                    "",
	} {
		if got := desktopEntryExecutable("[Desktop Entry]\nType=Application\nExec=" + exec + "\n"); got != want {
			t.Errorf("Exec=%s: got %q, want %q", exec, got, want)
		}
	}
}

// Snap links every command to one launcher, and packages link theirs from
// PATH. Both must be found, and run by the link's name.
func TestDiscoversLinkedEditors(t *testing.T) {
	root := t.TempDir()
	bin, data := filepath.Join(root, "bin"), filepath.Join(root, "data")
	launcher := filepath.Join(root, "snap")
	for _, dir := range []string{bin, filepath.Join(data, "applications")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, exec := range map[string]string{
		"code":              "env HINT=x " + filepath.Join(bin, "code") + " %F",
		"codium":            "codium %F",
		"pycharm-community": "env HINT=x " + filepath.Join(bin, "pycharm-community") + " %f",
	} {
		if err := os.Symlink(launcher, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
		entry := "[Desktop Entry]\nType=Application\nExec=" + exec + "\n"
		if err := os.WriteFile(filepath.Join(data, "applications", name+".desktop"), []byte(entry), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("XDG_DATA_DIRS", "")
	applications, err := ListExternalApplications()
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, application := range applications {
		found[application.ID] = application.IconPath
	}
	for id, command := range map[string]string{"vscode": "code", "vscodium": "codium", "pycharm": "pycharm-community"} {
		if want := filepath.Join(bin, command); found[id] != want {
			t.Errorf("%s: got %q, want %q", id, found[id], want)
		}
	}
}
