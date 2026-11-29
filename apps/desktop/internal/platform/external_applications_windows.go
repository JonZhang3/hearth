//go:build windows

package platform

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows/registry"
)

func prepareExternalDiscoveryCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
func discoverExternalApplications() map[string]string {
	found := map[string]string{}
	allowed := map[string]bool{}
	for _, definition := range externalApplicationDefinitions {
		for _, name := range definition.WindowsExecutables {
			allowed[strings.ToLower(name)] = true
		}
	}
	for name := range allowed {
		for _, root := range []struct {
			key  registry.Key
			path string
		}{{registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\App Paths`}, {registry.LOCAL_MACHINE, `Software\Microsoft\Windows\CurrentVersion\App Paths`}, {registry.LOCAL_MACHINE, `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\App Paths`}} {
			key, err := registry.OpenKey(root.key, root.path+`\`+name, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			value, _, err := key.GetStringValue("")
			_ = key.Close()
			if err != nil {
				continue
			}
			value = windowsApplicationPath(value)
			if found[name] == "" && externalPathExists(value, true) {
				found[name] = externalRealPath(value)
			}
		}
	}
	links := []string{}
	for _, env := range []string{"APPDATA", "ProgramData"} {
		if root := os.Getenv(env); root != "" {
			links = append(links, collectExternalFiles(filepath.Join(root, "Microsoft", "Windows", "Start Menu", "Programs"), ".lnk", 0)...)
		}
		if len(links) >= 5000 {
			links = links[:5000]
			break
		}
	}
	for _, target := range readShortcutTargets(links) {
		name := strings.ToLower(filepath.Base(target))
		if allowed[name] && found[name] == "" && externalPathExists(target, true) {
			found[name] = externalRealPath(target)
		}
	}
	return found
}

var windowsEnvironmentReference = regexp.MustCompile(`%([^%]+)%`)

func windowsApplicationPath(value string) string {
	value = strings.Trim(strings.TrimSpace(value), `"`)
	return windowsEnvironmentReference.ReplaceAllStringFunc(value, func(reference string) string {
		key := reference[1 : len(reference)-1]
		if expanded, ok := os.LookupEnv(key); ok {
			return expanded
		}
		return reference
	})
}
func readShortcutTargets(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	// Shortcut paths are data on stdin; they are never interpolated into code.
	const script = `$ErrorActionPreference='Stop';[Console]::InputEncoding=[Text.Encoding]::UTF8;[Console]::OutputEncoding=[Text.Encoding]::UTF8;$paths=ConvertFrom-Json ([Console]::In.ReadToEnd());$shell=New-Object -ComObject WScript.Shell;$targets=@();foreach($path in $paths){try{$target=$shell.CreateShortcut($path).TargetPath;if($target){$targets+=$target}}catch{}};ConvertTo-Json -Compress -InputObject $targets`
	units := utf16.Encode([]rune(script))
	bytes := make([]byte, len(units)*2)
	for i, unit := range units {
		binary.LittleEndian.PutUint16(bytes[i*2:], unit)
	}
	system := os.Getenv("SystemRoot")
	if system == "" {
		system = `C:\Windows`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(system, "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(bytes))
	raw, _ := json.Marshal(paths)
	cmd.Stdin = strings.NewReader(string(raw))
	prepareExternalDiscoveryCommand(cmd)
	output, err := cmd.Output()
	if err != nil {
		return nil
	}
	var targets []string
	_ = json.Unmarshal(output, &targets)
	return targets
}
