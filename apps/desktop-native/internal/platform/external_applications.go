package platform

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ExternalApplication carries a host-only icon location beside the public DTO.
// Paths are not persisted as a user's default choice.
type ExternalApplication struct {
	c.AvailableExternalApplication
	IconPath string
}

// ListExternalApplications resolves only the original desktop allowlist, in its
// source order. Command shims alone never qualify as installed GUI applications.
func ListExternalApplications() ([]ExternalApplication, error) {
	discovered := discoverExternalApplications()
	applications := []ExternalApplication{}
	for _, item := range externalApplicationDefinitions {
		names := item.Commands
		switch runtime.GOOS {
		case "darwin":
			names = item.MacBundleNames
		case "windows":
			names = item.WindowsExecutables
		}
		installed := ""
		for _, name := range names {
			if candidate := discovered[strings.ToLower(strings.TrimSpace(name))]; candidate != "" {
				installed = candidate
				break
			}
		}
		label := item.Label
		if item.ID == "file-manager" {
			switch runtime.GOOS {
			case "darwin":
				label = "Finder"
				if externalPathExists("/System/Library/CoreServices/Finder.app", false) {
					installed = "/System/Library/CoreServices/Finder.app"
				}
			case "windows":
				label = "Explorer"
				system := os.Getenv("SystemRoot")
				if system == "" {
					system = os.Getenv("WINDIR")
				}
				if system == "" {
					system = `C:\Windows`
				}
				candidate := filepath.Join(system, "explorer.exe")
				if externalPathExists(candidate, true) {
					installed = candidate
				}
			case "linux":
				label = "Files"
				installed = externalCommand("xdg-open")
			}
		}
		if installed == "" {
			continue
		}
		applications = append(applications, ExternalApplication{AvailableExternalApplication: c.AvailableExternalApplication{ID: item.ID, Label: label, Category: item.Category}, IconPath: installed})
	}
	return applications, nil
}
func externalPathExists(path string, executable bool) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	if executable {
		return info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode().Perm()&0111 != 0)
	}
	return info.Mode().IsRegular() || info.IsDir()
}
func externalRealPath(path string) string {
	absolute, err := filepath.Abs(path)
	if err == nil {
		if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
			return resolved
		}
	}
	return path
}
func externalCommand(command string) string {
	if strings.ContainsAny(command, "/\\") {
		if externalPathExists(command, true) {
			return externalRealPath(command)
		}
		return ""
	}
	extensions := []string{""}
	if runtime.GOOS == "windows" && filepath.Ext(command) == "" {
		value, ok := os.LookupEnv("PATHEXT")
		if !ok {
			value = ".COM;.EXE;.BAT;.CMD"
		}
		extensions = nil
		for _, extension := range strings.Split(value, ";") {
			if extension != "" {
				extensions = append(extensions, extension)
			}
		}
	}
	for _, directory := range strings.Split(os.Getenv("PATH"), string(os.PathListSeparator)) {
		directory = strings.Trim(strings.TrimSpace(directory), `"`)
		if directory == "" {
			continue
		}
		for _, extension := range extensions {
			candidate := filepath.Join(directory, command+extension)
			if externalPathExists(candidate, true) {
				return externalRealPath(candidate)
			}
		}
	}
	return ""
}

// OpenFileWith uses only a freshly discovered allowlisted desktop installation.
// The caller must resolve the file through its owning Workspace runtime first.
func OpenFileWith(ctx context.Context, path, id string) error {
	applications, err := ListExternalApplications()
	if err != nil {
		return err
	}
	for _, app := range applications {
		if app.ID != id {
			continue
		}
		var command *exec.Cmd
		if runtime.GOOS == "darwin" {
			command = exec.CommandContext(ctx, "/usr/bin/open", "-a", app.IconPath, "--", path)
		} else {
			args := []string{}
			for _, definition := range externalApplicationDefinitions {
				if definition.ID == id {
					args = append(args, definition.BaseArgs...)
				}
			}
			args = append(args, path)
			command = exec.CommandContext(ctx, app.IconPath, args...)
		}
		prepareExternalDiscoveryCommand(command)
		return command.Run()
	}
	return os.ErrNotExist
}
