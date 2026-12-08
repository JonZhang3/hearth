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
	"regexp"
	"runtime"
	"strings"
)

// releaseBuild also builds both installations used by the loopback rehearsal.
// Only the rehearsal sets localFeed and uses an ephemeral signing key.
type releaseBuild struct {
	version, out, publicKey, localFeed string
	profile                            bool
}

func runRelease(root string, args []string) error {
	profile := len(args) == 1 && args[0] == "--profile"
	if len(args) != 0 && !profile {
		return errors.New("usage: release [--profile]")
	}
	version, err := desktopVersion(root)
	if err != nil {
		return err
	}
	out := "release"
	if profile {
		out = "release-profile"
	}
	return buildRelease(root, releaseBuild{version: version, out: filepath.Join(root, ".build", out), publicKey: os.Getenv("HEARTH_UPDATE_PUBLIC_KEY"), profile: profile})
}

func buildRelease(root string, r releaseBuild) error {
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
		if err := packageCEF(root, resources, "", ""); err != nil {
			return err
		}
	}
	err = stageDesktopResources(root, resources, r.localFeed != "")
	if err != nil {
		return err
	}
	repository := os.Getenv("HEARTH_RELEASE_REPOSITORY")
	if repository == "" {
		repository = "JonZhang3/hearth"
	}
	if !regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9_.-]+$`).MatchString(repository) || strings.HasSuffix(repository, "/.") || strings.HasSuffix(repository, "/..") {
		return errors.New("HEARTH_RELEASE_REPOSITORY must be a GitHub owner/repository")
	}
	updates := map[string]any{"github": repository, "tagPrefix": "v", "publicKey": r.publicKey}
	identifier := "dev.ifhearth"
	if r.localFeed != "" {
		identifier += ".rehearsal"
		updates = map[string]any{"url": r.localFeed, "publicKey": r.publicKey}
	}
	config := map[string]any{
		"name": "Hearth", "slug": "hearth", "identifier": identifier, "version": r.version,
		"license": "Apache-2.0", "main": "../../apps/desktop/cmd/workbench",
		"out": r.out, "updates": updates,
		"icon": filepath.Join(root, desktopDir, "internal/assets/app-icon/Hearth.png"),
	}
	if runtime.GOOS == "linux" {
		config["linux"] = map[string]any{"depends": map[string][]string{
			"deb":  {"libnss3", "libgbm1", "libasound2t64 | libasound2", "libcups2t64 | libcups2"},
			"rpm":  {"nss", "mesa-libgbm", "alsa-lib", "cups-libs"},
			"arch": {"nss", "mesa", "alsa-lib", "libcups"},
		}}
	}
	var identity string
	bin := resources
	if runtime.GOOS == "darwin" {
		identity = os.Getenv("HEARTH_SIGN_IDENTITY")
		mac := map[string]any{
			"minimumSystemVersion": "13.0",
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
			if identity == "" || identity == "-" || profile == "" {
				return errors.New("release requires a Developer ID signing identity and HEARTH_NOTARY_PROFILE")
			}
			mac["notarize"] = map[string]string{"keychainProfile": profile, "keychain": os.Getenv("HEARTH_MAC_KEYCHAIN")}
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
		if err := packageCEF(root, contents, identity, identifier); err != nil {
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
		cert := os.Getenv("HEARTH_WINDOWS_CERTIFICATE")
		if cert == "" {
			return errors.New("set HEARTH_WINDOWS_CERTIFICATE to the release signing certificate path")
		}
		config["windows"] = map[string]string{"certificate": cert}
	}
	if err := packReleaseRelays(filepath.Join(resources, "relay"), identity); err != nil {
		return err
	}
	const profileFlag = " -X github.com/JonZhang3/hearth/apps/desktop/internal/perfprofile.enabledByDefault=1"
	for _, name := range []string{"hearth-runtime", "hearth-ssh-askpass"} {
		path := filepath.Join(bin, executable(name))
		ldflags := "-s -w"
		if r.profile && name == "hearth-runtime" {
			ldflags += profileFlag
		}
		if err := command(root, "go", "build", "-trimpath", "-ldflags="+ldflags, "-o", path, desktopCommandPackage(name)).Run(); err != nil {
			return err
		}
		if runtime.GOOS == "darwin" {
			if err := command(root, "codesign", "--force", "--sign", identity, "--options", "runtime", path).Run(); err != nil {
				return err
			}
		}
	}
	if runtime.GOOS == "darwin" {
		files, err := simulatorBundleFiles(root, bin, resources, true)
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
	args := []string{"tool", "mygo", "build"}
	if r.localFeed != "" {
		args = append(args, "-skip-dmg")
	}
	args = append(args, project)
	cmd := command(root, "go", args...)
	ldflags := "-X github.com/JonZhang3/hearth/apps/desktop/internal/platform.releaseRepository=" + repository
	if r.profile {
		ldflags += profileFlag
	}
	cmd.Env = append(os.Environ(), "MYGO_LDFLAGS="+ldflags)
	if runtime.GOOS == "darwin" {
		// MyGo builds without cgo by default, which would swap the Simulator
		// decoder, notifications, and the MCP keychain vault for stubs.
		cmd.Env = append(cmd.Env, "CGO_ENABLED=1")
	}
	if r.localFeed != "" {
		cmd.Env = append(cmd.Env, "GOFLAGS=-tags=hearth_update_rehearsal")
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("MyGo release: %w", err)
	}
	if runtime.GOOS == "darwin" {
		if err := verifyCgoDesktop(filepath.Join(r.out, "darwin-"+runtime.GOARCH, "Hearth.app", "Contents", "MacOS", "Hearth")); err != nil {
			return err
		}
	}
	if runtime.GOOS == "linux" {
		return registerDebianCEFProfile(root, r.out, r.version)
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
