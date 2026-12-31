package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type developmentBuildState struct {
	Identity string
	Files    map[string]developmentArtifact
}

type developmentArtifact struct {
	Input, Output string
}

type developmentFile struct {
	source, destination string
	sign                bool
}

func installDevelopmentGo(root, goBin, ldflags, runtimeFlags string) error {
	cmd := command(root, "go", "env", "-json", "GOHOSTOS", "GOHOSTARCH", "GOOS", "GOARCH")
	cmd.Stdout = nil
	data, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("read Go build target: %w", err)
	}
	var target struct{ GOHOSTOS, GOHOSTARCH, GOOS, GOARCH string }
	if err := json.Unmarshal(data, &target); err != nil {
		return fmt.Errorf("decode Go build target: %w", err)
	}
	if target.GOOS != target.GOHOSTOS || target.GOARCH != target.GOHOSTARCH {
		// Go refuses to install cross-compiled commands into an explicit GOBIN.
		if err := os.MkdirAll(goBin, 0755); err != nil {
			return err
		}
		for _, name := range []string{"hearth-ssh-askpass", "hearth-runtime", "hearth"} {
			pkg := desktopCommandPackage(name)
			output := filepath.Base(pkg)
			if target.GOOS == "windows" {
				output += ".exe"
			}
			flags := runtimeFlags
			if name == "hearth" {
				flags = ldflags
			}
			args := []string{"build", "-buildvcs=false", "-ldflags", flags, "-o", filepath.Join(goBin, output)}
			if err := command(root, "go", append(args, pkg)...).Run(); err != nil {
				return fmt.Errorf("cross-build %s: %w", name, err)
			}
		}
		return nil
	}
	// Leave Go's installed executables unsigned so it can compare their
	// link action IDs on the next run. VCS metadata would invalidate
	// otherwise identical commands after unrelated working-tree changes.
	install := func(args ...string) error {
		cmd := command(root, "go", append([]string{"install", "-buildvcs=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GOBIN="+goBin)
		return cmd.Run()
	}
	if err := install("-ldflags", runtimeFlags, desktopCommandPackage("hearth-ssh-askpass"), desktopCommandPackage("hearth-runtime")); err != nil {
		return fmt.Errorf("build Runtime and SSH askpass: %w", err)
	}
	if err := install("-ldflags", ldflags, desktopCommandPackage("hearth")); err != nil {
		return fmt.Errorf("build Hearth desktop: %w", err)
	}
	return nil
}

func stageDevelopmentFiles(root string, files []developmentFile, prev developmentBuildState, next *developmentBuildState) (bool, error) {
	changed := prev.Identity != next.Identity
	for _, file := range files {
		source, err := os.Stat(file.source)
		if err != nil {
			return false, err
		}
		if !source.Mode().IsRegular() {
			return false, fmt.Errorf("development build input is not a regular file: %s", file.source)
		}
		input, _, err := fileDigest(file.source)
		if err != nil {
			return false, err
		}
		record := prev.Files[file.destination]
		if next.Identity == "" {
			// Unsigned files can be adopted without a cache record. In
			// particular, Windows may have an unchanged Terminal DLL loaded.
			record = developmentArtifact{Input: input, Output: input}
		}
		if (next.Identity == "" || prev.Identity == next.Identity) && record.Input == input {
			if info, err := os.Stat(file.destination); err == nil && info.Mode().IsRegular() && info.Mode().Perm() == source.Mode().Perm() &&
				verifiedFile(file.destination, record.Output) {
				next.Files[file.destination] = record
				continue
			}
		}
		changed = true
		replace := os.Rename
		if runtime.GOOS == "windows" && strings.EqualFold(filepath.Ext(file.destination), ".exe") {
			replace = func(source, destination string) error {
				return replaceRunningExecutable(source, destination, os.Rename)
			}
		}
		if err := copyFileUsing(file.source, file.destination, replace); err != nil {
			return false, err
		}
		output := input
		if file.sign && next.Identity != "" {
			if err := command(root, "/usr/bin/codesign", "--force", "--sign", next.Identity, file.destination).Run(); err != nil {
				return false, err
			}
			output, _, err = fileDigest(file.destination)
			if err != nil {
				return false, err
			}
		}
		next.Files[file.destination] = developmentArtifact{Input: input, Output: output}
	}
	return changed, nil
}

// Windows can move a running executable aside even when it cannot overwrite it.
func replaceRunningExecutable(source, destination string, rename func(string, string) error) error {
	backup := destination + "~"
	if info, err := os.Lstat(backup); err == nil && info.Mode().IsRegular() {
		_ = os.Remove(backup) // A previous executable may have exited since the last build.
	}
	err := rename(source, destination)
	if err == nil {
		return nil
	}
	if info, statErr := os.Lstat(destination); statErr != nil || !info.Mode().IsRegular() {
		return err
	}
	if moveErr := rename(destination, backup); moveErr != nil {
		return errors.Join(err, moveErr)
	}
	if publishErr := rename(source, destination); publishErr != nil {
		return errors.Join(publishErr, rename(backup, destination))
	}
	_ = os.Remove(backup) // Windows may keep it locked until the old process exits.
	return nil
}

// stageDevelopmentCEF reports whether the existing bundle was verified whole.
func stageDevelopmentCEF(root, bundle, identity, identifier, statePath string, bundleChanged bool) (bool, error) {
	contents := filepath.Join(bundle, "Contents")
	build, err := buildCEF(root, runtime.GOARCH)
	if err != nil {
		return false, err
	}
	// CMake tracks the native source and compiler dependencies. The SDK
	// checksum covers the framework and the script covers signing policy.
	license := filepath.Join(build.sdk, "LICENSE.txt")
	licenseDigest, _, err := fileDigest(license)
	if err != nil {
		return false, err
	}
	parts := []string{build.sdkDigest, identity, identifier, licenseDigest}
	for _, path := range []string{
		filepath.Join(build.directory, "hearth-cef-helper"),
		filepath.Join(build.directory, "libhearth-cef.dylib"),
		filepath.Join(root, desktopDir, "scripts", "cef.go"),
	} {
		digest, _, err := fileDigest(path)
		if err != nil {
			return false, err
		}
		parts = append(parts, digest)
	}
	key := strings.Join(parts, "\n")
	paths := []string{
		filepath.Join(contents, "Frameworks", cefFramework),
		filepath.Join(contents, "Frameworks", "libhearth-cef.dylib"),
	}
	for _, role := range macCEFHelperRoles {
		paths = append(paths, filepath.Join(contents, "Frameworks", macCEFHelperName(role)+".app"))
	}
	previousKey, _ := os.ReadFile(statePath)
	if key == string(previousKey) && verifiedFile(filepath.Join(contents, "Resources", "CEF-LICENSE.txt"), licenseDigest) {
		complete := true
		for _, path := range paths {
			if _, err := os.Stat(path); err != nil {
				complete = false
				break
			}
		}
		if complete {
			// A successful deep verification covers the CEF code too.
			bundleVerified := !bundleChanged && verifyDevelopmentCode(root, true, bundle) == nil
			if bundleVerified || verifyDevelopmentCode(root, true, paths...) == nil {
				fmt.Println("Reused signed CEF")
				return bundleVerified, nil
			}
		}
	}
	// Invalidate before replacing signed files. An interrupted package
	// must not be mistaken for the previous build if its inputs revert.
	if err := os.Remove(statePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	for _, path := range paths {
		if err := os.RemoveAll(path); err != nil {
			return false, err
		}
	}
	if err := packageMacCEF(root, contents, identity, identifier, build); err != nil {
		return false, err
	}
	return false, writeAtomic(statePath, strings.NewReader(key), 0644)
}

func sealDevelopmentBundle(root, bundle, identity, identifier string) error {
	sign := []string{"--force", "--sign", identity}
	if identity != "-" {
		sign = append(sign, "--options", "runtime")
	}
	if err := command(root, "/usr/bin/codesign", append(sign, "--identifier", identifier, bundle)...).Run(); err != nil {
		return err
	}
	return verifyDevelopmentCode(root, false, bundle)
}

func verifyDevelopmentCode(root string, quiet bool, paths ...string) error {
	cmd := command(root, "/usr/bin/codesign", append([]string{"--verify", "--deep", "--strict"}, paths...)...)
	if quiet {
		cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	}
	return cmd.Run()
}
