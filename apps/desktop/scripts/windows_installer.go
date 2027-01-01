package main

import (
	"os"
	"path/filepath"
)

// windowsInstallerInclude writes the script that MyGo's installer includes and
// returns its path. The uninstaller stops programs in the install folder by
// itself, but leaves the entry that starts Hearth at login.
func windowsInstallerInclude(directory, appID string) (string, error) {
	path := filepath.Join(directory, "installer.nsh")
	const body = "!macro customUnInstall\n" +
		"  DeleteRegValue HKCU \"Software\\Microsoft\\Windows\\CurrentVersion\\Run\" \""
	return path, os.WriteFile(path, []byte(body+appID+"\"\n!macroend\n"), 0644)
}
