package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const cefDistribution = "cef_binary_156.0.28+g57389f0+chromium-156.0.8078.88_macosarm64_minimal"
const cefDigest = "840d05646fc88d986c3ce9f8fe87e6388607239180fc3e14e221cefd05c12e87"
const cefFramework = "Chromium Embedded Framework.framework"

// packageCEF embeds the SDK used by the Objective-C++ bridge and signs nested helpers.
func packageCEF(root, contents, identity, identifier string) error {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		return nil
	}
	cache := filepath.Join(root, ".native", "cef")
	if err := os.MkdirAll(cache, 0755); err != nil {
		return err
	}
	sdk, build := filepath.Join(cache, cefDistribution), filepath.Join(cache, "build")
	marker := filepath.Join(sdk, ".hearth-verified")
	verified, _ := os.ReadFile(marker)
	if string(verified) != cefDigest {
		archive := sdk + ".tar.bz2"
		if _, err := os.Stat(archive); errors.Is(err, os.ErrNotExist) {
			if err := downloadVerified("https://cef-builds.spotifycdn.com/"+strings.ReplaceAll(url.PathEscape(cefDistribution), "+", "%2B")+".tar.bz2", archive, cefDigest); err != nil {
				return err
			}
		}
		if !verifiedFile(archive, cefDigest) {
			return fmt.Errorf("CEF checksum mismatch for %s", archive)
		}
		if err := command(root, "tar", "-xf", archive, "-C", cache).Run(); err != nil {
			return err
		}
		if err := os.WriteFile(marker, []byte(cefDigest), 0644); err != nil {
			return err
		}
	}
	source := filepath.Join(root, nativeDir, "internal/browser/cef")
	if err := command(root, "cmake", "-S", source, "-B", build, "-DCEF_ROOT="+sdk, "-DCMAKE_BUILD_TYPE=Release", "-DCMAKE_OSX_ARCHITECTURES=arm64", "-DCMAKE_OSX_DEPLOYMENT_TARGET=13.0").Run(); err != nil {
		return err
	}
	if err := command(root, "cmake", "--build", build, "--parallel", "8").Run(); err != nil {
		return err
	}
	frameworks := filepath.Join(contents, "Frameworks")
	packaged := filepath.Join(frameworks, cefFramework)
	if err := os.MkdirAll(frameworks, 0755); err != nil {
		return err
	}
	if err := command(root, "/usr/bin/ditto", filepath.Join(sdk, "Release", cefFramework), packaged).Run(); err != nil {
		return err
	}
	if err := copyFile(filepath.Join(sdk, "LICENSE.txt"), filepath.Join(contents, "Resources", "CEF-LICENSE.txt")); err != nil {
		return err
	}
	entitlements := filepath.Join(build, "helper-jit.plist")
	if err := writePlist(entitlements, "<key>com.apple.security.cs.allow-jit</key><true/>"); err != nil {
		return err
	}
	for _, role := range []string{"", "Alerts", "GPU", "Plugin", "Renderer"} {
		name, id := "hearth Helper", identifier+".helper"
		if role != "" {
			name += " (" + role + ")"
			id += "." + strings.ToLower(role)
		}
		helper := filepath.Join(frameworks, name+".app")
		helperContents := filepath.Join(helper, "Contents")
		bin := filepath.Join(helperContents, "MacOS")
		if err := os.MkdirAll(bin, 0755); err != nil {
			return err
		}
		if err := copyFile(filepath.Join(build, "hearth-cef-helper"), filepath.Join(bin, name)); err != nil {
			return err
		}
		body := plistStrings("CFBundleExecutable", name, "CFBundleIdentifier", id, "CFBundlePackageType", "APPL")
		if err := writePlist(filepath.Join(helperContents, "Info.plist"), body+"<key>LSUIElement</key><true/><key>NSHighResolutionCapable</key><true/>"); err != nil {
			return err
		}
		args := []string{"--force", "--sign", identity, "--options", "runtime"}
		if role == "" || role == "GPU" || role == "Renderer" {
			args = append(args, "--entitlements", entitlements)
		}
		if err := command(root, "/usr/bin/codesign", append(args, helper)...).Run(); err != nil {
			return err
		}
	}
	bridge := filepath.Join(frameworks, "libhearth-cef.dylib")
	if err := copyFile(filepath.Join(build, "libhearth-cef.dylib"), bridge); err != nil {
		return err
	}
	if err := command(root, "/usr/bin/codesign", "--force", "--sign", identity, bridge).Run(); err != nil {
		return err
	}
	libraries := filepath.Join(packaged, "Libraries")
	entries, err := os.ReadDir(libraries)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), ".dylib") {
			if err := command(root, "/usr/bin/codesign", "--force", "--sign", identity, filepath.Join(libraries, entry.Name())).Run(); err != nil {
				return err
			}
		}
	}
	return command(root, "/usr/bin/codesign", "--force", "--sign", identity, packaged).Run()
}
