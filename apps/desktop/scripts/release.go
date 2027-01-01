package main

import (
	"compress/gzip"
	"debug/buildinfo"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
)

// releaseBuild also builds both installations used by the loopback rehearsal.
// Only the rehearsal sets localFeed and uses an ephemeral signing key.
type releaseBuild struct {
	version, arch, out, publicKey, localFeed string
}

// macReleaseArchitectures are the Macs a release covers. Either kind of Mac
// builds both.
var macReleaseArchitectures = []string{"arm64", "amd64"}

// macMinimumVersion is the oldest macOS a release runs on.
const macMinimumVersion = "13.0"

func runRelease(root string, args []string) error {
	arch := runtime.GOARCH
	if runtime.GOOS == "darwin" && len(args) == 1 && slices.Contains(macReleaseArchitectures, args[0]) {
		arch = args[0]
	} else if len(args) != 0 {
		return errors.New("usage: release [arm64|amd64], with an architecture only on macOS")
	}
	version, err := desktopVersion(root)
	if err != nil {
		return err
	}
	return buildRelease(root, releaseBuild{version: version, arch: arch, out: filepath.Join(root, ".build", "release"), publicKey: os.Getenv("HEARTH_UPDATE_PUBLIC_KEY")})
}

func buildRelease(root string, r releaseBuild) error {
	target, err := readDeployment(false)
	if err != nil {
		return err
	}
	key, err := base64.StdEncoding.DecodeString(r.publicKey)
	if err != nil || len(key) != 32 || os.Getenv("MYGO_UPDATER_PRIVATE_KEY") == "" {
		return errors.New("set HEARTH_UPDATE_PUBLIC_KEY and MYGO_UPDATER_PRIVATE_KEY to the MyGo update signing pair")
	}
	parent := filepath.Join(root, ".build")
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	project, err := os.MkdirTemp(parent, "release-project-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(project) }()
	resources := filepath.Join(project, "resources")
	if err := os.MkdirAll(resources, 0755); err != nil {
		return err
	}
	if runtime.GOOS != "darwin" {
		if err := packageCEF(root, r.arch, resources, "", ""); err != nil {
			return err
		}
	}
	err = stageDesktopResources(root, resources, r.localFeed != "")
	if err != nil {
		return err
	}
	updates := map[string]any{"github": target.repository, "tagPrefix": "v", "publicKey": r.publicKey}
	if r.localFeed != "" {
		target.appID += ".rehearsal"
		updates = map[string]any{"url": r.localFeed, "publicKey": r.publicKey}
	}
	config := map[string]any{
		"name": "Hearth", "slug": "hearth", "identifier": target.appID, "version": r.version,
		"license": "Apache-2.0", "main": "../../apps/desktop/cmd/workbench",
		"out": r.out, "updates": updates,
		"icon": filepath.Join(root, desktopDir, "internal/assets/app-icon/Hearth.png"),
	}
	// Every platform writes the same install.sh, which names the command, so the
	// Linux settings are set on all of them. Otherwise the files of the platforms
	// differ and cannot be assembled into one release. The command is how a
	// terminal reaches the Runtime, as in "hearth status".
	config["linux"] = map[string]any{"command": "hearth", "depends": map[string][]string{
		"deb":  {"libnss3", "libgbm1", "libasound2t64 | libasound2", "libcups2t64 | libcups2", "libayatana-appindicator3-1"},
		"rpm":  {"nss", "mesa-libgbm", "alsa-lib", "cups-libs", "libayatana-appindicator3.so.1()(64bit)"},
		"arch": {"nss", "mesa", "alsa-lib", "libcups", "libayatana-appindicator"},
	}}
	var identity string
	bin := resources
	if runtime.GOOS == "darwin" {
		identity = os.Getenv("HEARTH_SIGN_IDENTITY")
		mac := map[string]any{
			"minimumSystemVersion": macMinimumVersion,
			"icon":                 filepath.Join(root, appIconDir, "Hearth.icns"),
			"infoPlist": map[string]any{
				"CFBundleLocalizations":         []string{"en", "ja", "zh-Hans", "zh-Hant"},
				bluetoothUsageDescriptionKey:    bluetoothUsageDescription,
				localNetworkUsageDescriptionKey: localNetworkUsageDescription,
			},
		}
		if r.localFeed != "" {
			// A local rehearsal can exercise Developer ID signing without notarization.
			if identity == "" {
				identity = "-"
			}
		} else {
			profile := os.Getenv("HEARTH_NOTARY_PROFILE")
			if identity == "" || (identity != "-" && profile == "") {
				return errors.New("release requires a Developer ID signing identity and HEARTH_NOTARY_PROFILE")
			}
			// "-" asks for an ad-hoc signature, to check packaging without
			// credentials. Apple notarizes only Developer ID signatures.
			if identity != "-" {
				mac["notarize"] = map[string]string{"keychainProfile": profile, "keychain": os.Getenv("HEARTH_MAC_KEYCHAIN")}
			}
		}
		mac["signingIdentity"] = identity
		contents := filepath.Join(project, "Contents")
		bin = filepath.Join(contents, "MacOS")
		if err := os.MkdirAll(bin, 0755); err != nil {
			return err
		}
		// packageCEF also writes the SDK license into Contents/Resources.
		if err := os.MkdirAll(filepath.Join(contents, "Resources"), 0755); err != nil {
			return err
		}
		if err := packageCEF(root, r.arch, contents, identity, target.appID); err != nil {
			return err
		}
		dirs := map[string]string{"MacOS": bin}
		dirs["Frameworks"] = filepath.Join(contents, "Frameworks")
		if err := copyFile(filepath.Join(contents, "Resources", "CEF-LICENSE.txt"), filepath.Join(resources, "CEF-LICENSE.txt")); err != nil {
			return err
		}
		mac["codeDirectories"] = dirs
		config["macos"] = mac
	}
	if runtime.GOOS == "windows" {
		include, err := windowsInstallerInclude(project, target.appID)
		if err != nil {
			return err
		}
		windows := map[string]string{"installerInclude": include}
		config["windows"] = windows
		if cert := os.Getenv("HEARTH_WINDOWS_CERTIFICATE"); cert != "" {
			windows["certificate"] = cert
		} else {
			fmt.Fprintln(os.Stderr, "HEARTH_WINDOWS_CERTIFICATE is not set: the Windows installer is unsigned and SmartScreen warns about it.")
		}
		// The executable and installer icons fill their canvas. MyGo renders them
		// from this PNG: a .syso with Hearth.ico would replace its manifest and
		// the version strings that identify the application.
		config["icon"] = filepath.Join(root, desktopDir, "internal/assets/app-icon/windows/Hearth.png")
	}
	if err := packReleaseRelays(filepath.Join(resources, "relay"), identity); err != nil {
		return err
	}
	for _, name := range []string{"hearth-runtime", "hearth-ssh-askpass"} {
		path := filepath.Join(bin, executable(name))
		build := command(root, "go", "build", "-trimpath", "-ldflags=-s -w -X main.version="+r.version+" "+target.ldflags(), "-o", path, desktopCommandPackage(name))
		build.Env = append(os.Environ(), "GOARCH="+r.arch)
		if runtime.GOOS == "darwin" {
			// Go turns cgo off when it builds for another architecture.
			build.Env = append(build.Env, "CGO_ENABLED=1")
		}
		if err := build.Run(); err != nil {
			return err
		}
		if runtime.GOOS == "darwin" {
			if err := command(root, "codesign", "--force", "--sign", identity, "--options", "runtime", path).Run(); err != nil {
				return err
			}
		}
	}
	if runtime.GOOS == "darwin" {
		files, err := simulatorBundleFiles(root, r.arch, bin, resources, true)
		if err != nil {
			return err
		}
		for _, file := range files {
			if err := copyFile(file.source, file.destination); err != nil {
				return err
			}
			if file.sign {
				if err := command(root, "codesign", "--force", "--sign", identity, "--options", "runtime", file.destination).Run(); err != nil {
					return err
				}
			}
		}
	}

	if err := writeJSON(filepath.Join(project, "mygo.json"), config, "  "); err != nil {
		return err
	}
	args := []string{"tool", "mygo", "build", "-platform", runtime.GOOS + "/" + r.arch}
	if r.localFeed != "" {
		args = append(args, "-skip-dmg")
	}
	args = append(args, project)
	cmd := command(root, "go", args...)
	cmd.Env = append(os.Environ(), "MYGO_LDFLAGS="+target.ldflags())
	if runtime.GOOS == "darwin" {
		// MyGo builds without cgo by default, which would swap the Simulator
		// decoder, notifications, and the MCP keychain vault for stubs.
		// Without a target version, the C linker marks the executable as made for
		// the macOS that builds it.
		flags := "-g -O2 -mmacosx-version-min=" + macMinimumVersion
		cmd.Env = append(cmd.Env, "CGO_ENABLED=1", "CGO_CFLAGS="+flags, "CGO_LDFLAGS="+flags)
	}
	if r.localFeed != "" {
		cmd.Env = append(cmd.Env, "GOFLAGS=-tags=hearth_update_rehearsal")
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("MyGo release: %w", err)
	}
	if runtime.GOOS == "darwin" {
		if err := verifyCgoDesktop(filepath.Join(r.out, "darwin-"+r.arch, "Hearth.app", "Contents", "MacOS", "Hearth")); err != nil {
			return err
		}
	}
	if runtime.GOOS == "linux" {
		if err := finishDebianPackage(root, r.out, r.version); err != nil {
			return err
		}
		return buildServerPackage(root, r.out, r.version, target)
	}
	return nil
}

// verifyCgoDesktop rejects a macOS desktop executable built without cgo,
// which compiles but silently loses its native platform features.
func verifyCgoDesktop(path string) error {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read desktop build info: %w", err)
	}
	for _, setting := range info.Settings {
		if setting.Key == "CGO_ENABLED" && setting.Value == "1" {
			return nil
		}
	}
	return fmt.Errorf("desktop executable %s was built without cgo", path)
}

// Package remote executables as data so platform signing does not rewrite the
// bytes covered by the SSH deployment manifest.
func packReleaseRelays(dir, identity string) error {
	var manifest relayManifest
	path := filepath.Join(dir, "manifest.json")
	if err := readJSON(path, &manifest); err != nil {
		return err
	}
	for i, a := range manifest.Artifacts {
		source := filepath.Join(dir, a.File)
		// Notarization inspects Mach-O files inside gzip archives. Hash the
		// signed executable because SSH deployment verifies it after extraction.
		if a.Platform == "darwin" && identity != "" && identity != "-" {
			if err := command(dir, "codesign", "--force", "--sign", identity, "--timestamp", "--options", "runtime", source).Run(); err != nil {
				return err
			}
			digest, size, err := fileDigest(source)
			if err != nil {
				return err
			}
			manifest.Artifacts[i].SHA256, manifest.Artifacts[i].Size = digest, size
		}
		if err := gzipRelay(source); err != nil {
			return err
		}
		manifest.Artifacts[i].File += ".gz"
		if err := os.Remove(source); err != nil {
			return err
		}
	}
	return writeJSON(path, manifest, "  ")
}

func gzipRelay(source string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()
	output, err := os.Create(source + ".gz")
	if err != nil {
		return err
	}
	writer := gzip.NewWriter(output)
	_, err = io.Copy(writer, input)
	return errors.Join(err, writer.Close(), output.Close())
}
