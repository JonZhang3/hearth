package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// MyGo installs Debian resources under /opt/hearth. Register the CEF profile
// on hosts enforcing AppArmor's user-namespace restriction. The profile is
// scoped to the root-owned binary and follows package upgrades via the link.
func registerDebianCEFProfile(root, out, version string) error {
	dir := filepath.Join(out, "linux-"+runtime.GOARCH)
	name := "hearth_" + version + "_" + runtime.GOARCH + ".deb"
	pkg := filepath.Join(dir, name)
	temp, err := os.MkdirTemp(filepath.Dir(out), "cef-debian-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(temp) }()
	tree := filepath.Join(temp, "package")
	if err = command(root, "dpkg-deb", "--raw-extract", pkg, tree).Run(); err != nil {
		return err
	}
	control := filepath.Join(tree, "DEBIAN")
	scripts := map[string]string{
		"postinst": `#!/bin/sh
set -eu
profile=/etc/apparmor.d/hearth-cef
source=/opt/hearth/cef/hearth-cef.apparmor
if [ "$1" = configure ] && [ "$(cat /proc/sys/kernel/apparmor_restrict_unprivileged_userns 2>/dev/null || true)" = 1 ] && command -v apparmor_parser >/dev/null; then
  if [ ! -e "$profile" ] && [ ! -L "$profile" ]; then ln -s "$source" "$profile"; fi
  if [ "$(readlink "$profile" || true)" = "$source" ] && [ ! -e /etc/apparmor.d/disable/hearth-cef ]; then apparmor_parser -r "$profile"; fi
fi
`,
		"prerm": `#!/bin/sh
set -eu
profile=/etc/apparmor.d/hearth-cef
if [ "$1" = remove ] && [ "$(readlink "$profile" || true)" = /opt/hearth/cef/hearth-cef.apparmor ]; then
  if command -v apparmor_parser >/dev/null; then apparmor_parser -R "$profile" 2>/dev/null || true; fi
  rm "$profile"
fi
`,
	}
	for name, body := range scripts {
		// Do not discard maintainer actions if a future MyGo version adds any.
		f, err := os.OpenFile(filepath.Join(control, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0755)
		if err != nil {
			return err
		}
		_, err = f.WriteString(body)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	next := filepath.Join(temp, name)
	if err = command(root, "dpkg-deb", "--root-owner-group", "-Zgzip", "-z1", "--build", tree, next).Run(); err != nil {
		return err
	}
	digest, _, err := fileDigest(next)
	if err != nil {
		return err
	}
	path := filepath.Join(out, "SHA256SUMS")
	sums, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(sums), "\n")
	for i, line := range lines {
		_, file, ok := strings.Cut(line, "  ")
		if ok && file == name {
			lines[i] = digest + "  " + name
			if err = os.Rename(next, pkg); err != nil {
				return err
			}
			return writeAtomic(path, strings.NewReader(strings.Join(lines, "\n")), 0644)
		}
	}
	return fmt.Errorf("MyGo checksums missing %s", name)
}
