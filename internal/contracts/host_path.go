package contracts

import (
	"path"
	"path/filepath"
	"strings"
)

// The paths of a remote host follow its system, not the one Hearth runs on, which
// path/filepath assumes. These functions tell the system by the path itself.

// windowsPath reports whether p is an absolute Windows path: one with a drive, or a
// share. A backslash alone says nothing, as names elsewhere may contain one.
func windowsPath(p string) bool {
	if strings.HasPrefix(p, `\\`) {
		return true
	}
	return len(p) > 2 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') && (p[0]|0x20 >= 'a' && p[0]|0x20 <= 'z')
}

// HostPathName is the last part of a path of any computer.
func HostPathName(p string) string {
	if windowsPath(p) {
		return path.Base(strings.ReplaceAll(p, `\`, "/"))
	}
	return filepath.Base(p)
}

// JoinHostPath is the path of relative, which has slashes, in a folder of any host.
func JoinHostPath(folder, relative string) string {
	if relative == "" {
		return folder
	}
	if windowsPath(folder) {
		return strings.TrimRight(folder, `/\`) + `\` + strings.ReplaceAll(relative, "/", `\`)
	}
	return strings.TrimRight(folder, "/") + "/" + relative
}

// RelativeHostPath is the path of p from folder, with slashes. It is false if p is not
// in folder. Windows does not tell capital letters from small ones.
func RelativeHostPath(folder, p string) (string, bool) {
	same := func(a, b string) bool { return a == b }
	if windowsPath(folder) {
		folder, p = strings.ReplaceAll(folder, `\`, "/"), strings.ReplaceAll(p, `\`, "/")
		same = strings.EqualFold
	}
	folder = strings.TrimRight(folder, "/") + "/"
	if len(p) <= len(folder) || !same(p[:len(folder)], folder) {
		return "", false
	}
	return p[len(folder):], true
}
