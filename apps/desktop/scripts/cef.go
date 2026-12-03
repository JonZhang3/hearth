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

const cefVersion = "156.0.28+g57389f0+chromium-156.0.8078.88"
const cefFramework = "Chromium Embedded Framework.framework"

var macCEFHelperRoles = []string{"", "Alerts", "GPU", "Plugin", "Renderer"}

type cefBuild struct {
	sdk, directory, sdkDigest string
}

// packageCEF builds the guest against the SDK shipped for the target host.
func packageCEF(root, contents, identity, identifier string) error {
	build, err := buildCEF(root)
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		return packageMacCEF(root, contents, identity, identifier, build)
	}
	destination := filepath.Join(contents, "cef")
	if err := command(root, "cmake", "--install", build.directory, "--config", "Release", "--prefix", destination).Run(); err != nil {
		return err
	}
	if runtime.GOOS == "linux" {
		// Linux SDKs include debug symbols, sometimes several GiB per file.
		return command(root, "strip", "--strip-unneeded", filepath.Join(destination, "libcef.so"), filepath.Join(destination, "libvk_swiftshader.so")).Run()
	}
	return nil
}

func buildCEF(root string) (cefBuild, error) {
	type sdkTarget struct{ platform, architecture, digest string }
	targets := map[string]sdkTarget{
		"darwin/arm64":  {"macosarm64", "arm64", "840d05646fc88d986c3ce9f8fe87e6388607239180fc3e14e221cefd05c12e87"},
		"darwin/amd64":  {"macosx64", "x86_64", "29df7be4b887799158450a50ae723d885657ebf84724fb46094af86f83ef1bfd"},
		"windows/amd64": {"windows64", "x86_64", "ea72adb3a1de39289f3c928dc7b1820070f58bb9a2b0551435ae092c42562af7"},
		"windows/arm64": {"windowsarm64", "arm64", "2df3fd8a875d4045117ce18260a7daa2af00b49261239bea574247832fc4a248"},
		"linux/amd64":   {"linux64", "x86_64", "7b53123d0628fce62c755c090b0ae52b454431d98b53b8d99fb505757f48f43a"},
		"linux/arm64":   {"linuxarm64", "arm64", "495bed96b81b798adad35f1f8ca442c4081bb3aca22f410209e7f28504256abc"},
	}
	t, ok := targets[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return cefBuild{}, fmt.Errorf("unsupported CEF target %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	platform, architecture, cefDigest := t.platform, t.architecture, t.digest
	cefDistribution := "cef_binary_" + cefVersion + "_" + platform + "_minimal"
	cache := filepath.Join(root, ".build", "cef")
	if err := os.MkdirAll(cache, 0755); err != nil {
		return cefBuild{}, err
	}
	sdk, build := filepath.Join(cache, cefDistribution), filepath.Join(cache, "build-"+platform)
	marker := filepath.Join(sdk, ".hearth-verified")
	verified, _ := os.ReadFile(marker)
	if string(verified) != cefDigest {
		archive := sdk + ".tar.bz2"
		if _, err := os.Stat(archive); errors.Is(err, os.ErrNotExist) {
			if err := downloadVerified("https://cef-builds.spotifycdn.com/"+strings.ReplaceAll(url.PathEscape(cefDistribution), "+", "%2B")+".tar.bz2", archive, cefDigest); err != nil {
				return cefBuild{}, err
			}
		}
		if !verifiedFile(archive, cefDigest) {
			return cefBuild{}, fmt.Errorf("CEF checksum mismatch for %s", archive)
		}
		if err := command(cache, "cmake", "-E", "tar", "xf", filepath.Base(archive)).Run(); err != nil {
			return cefBuild{}, err
		}
		if err := os.WriteFile(marker, []byte(cefDigest), 0644); err != nil {
			return cefBuild{}, err
		}
	}
	source := filepath.Join(root, desktopDir, "internal/browser/cef")
	args := []string{"-S", source, "-B", build, "-DCEF_ROOT:PATH=" + filepath.ToSlash(sdk), "-DCMAKE_BUILD_TYPE=Release", "-DPROJECT_ARCH=" + architecture}
	if runtime.GOOS == "darwin" {
		args = append(args, "-DCMAKE_OSX_ARCHITECTURES="+architecture, "-DCMAKE_OSX_DEPLOYMENT_TARGET=13.0")
	}
	if runtime.GOOS == "windows" {
		generatorArch := "x64"
		if runtime.GOARCH == "arm64" {
			generatorArch = "ARM64"
		}
		args = append(args, "-A", generatorArch)
	}
	if err := command(root, "cmake", args...).Run(); err != nil {
		return cefBuild{}, err
	}
	if err := command(root, "cmake", "--build", build, "--config", "Release", "--parallel", "8").Run(); err != nil {
		return cefBuild{}, err
	}
	return cefBuild{sdk: sdk, directory: build, sdkDigest: cefDigest}, nil
}

func macCEFHelperName(role string) string {
	if role == "" {
		return "hearth Helper"
	}
	return "hearth Helper (" + role + ")"
}

func packageMacCEF(root, contents, identity, identifier string, build cefBuild) error {
	frameworks := filepath.Join(contents, "Frameworks")
	packaged := filepath.Join(frameworks, cefFramework)
	if err := os.MkdirAll(frameworks, 0755); err != nil {
		return err
	}
	if err := command(root, "/usr/bin/ditto", filepath.Join(build.sdk, "Release", cefFramework), packaged).Run(); err != nil {
		return err
	}
	if err := copyFile(filepath.Join(build.sdk, "LICENSE.txt"), filepath.Join(contents, "Resources", "CEF-LICENSE.txt")); err != nil {
		return err
	}
	entitlements := filepath.Join(build.directory, "helper-jit.plist")
	if err := writePlist(entitlements, "<key>com.apple.security.cs.allow-jit</key><true/>"); err != nil {
		return err
	}
	// The final application signature seals these signatures in place.
	sign := func(path string, entitlements string) error {
		args := []string{"--force", "--sign", identity, "--options", "runtime"}
		if identity != "-" {
			args = append(args, "--timestamp")
		}
		if entitlements != "" {
			args = append(args, "--entitlements", entitlements)
		}
		return command(root, "/usr/bin/codesign", append(args, path)...).Run()
	}
	for _, role := range macCEFHelperRoles {
		name, id := macCEFHelperName(role), identifier+".helper"
		if role != "" {
			id += "." + strings.ToLower(role)
		}
		helper := filepath.Join(frameworks, name+".app")
		helperContents := filepath.Join(helper, "Contents")
		bin := filepath.Join(helperContents, "MacOS")
		if err := os.MkdirAll(bin, 0755); err != nil {
			return err
		}
		if err := copyFile(filepath.Join(build.directory, "hearth-cef-helper"), filepath.Join(bin, name)); err != nil {
			return err
		}
		body := plistStrings("CFBundleExecutable", name, "CFBundleIdentifier", id, "CFBundlePackageType", "APPL")
		if err := writePlist(filepath.Join(helperContents, "Info.plist"), body+"<key>LSUIElement</key><true/><key>NSHighResolutionCapable</key><true/>"); err != nil {
			return err
		}
		helperEntitlements := ""
		if role == "" || role == "GPU" || role == "Renderer" {
			helperEntitlements = entitlements
		}
		if err := sign(helper, helperEntitlements); err != nil {
			return err
		}
	}
	bridge := filepath.Join(frameworks, "libhearth-cef.dylib")
	if err := copyFile(filepath.Join(build.directory, "libhearth-cef.dylib"), bridge); err != nil {
		return err
	}
	if err := sign(bridge, ""); err != nil {
		return err
	}
	libraries := filepath.Join(packaged, "Libraries")
	entries, err := os.ReadDir(libraries)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), ".dylib") {
			if err := sign(filepath.Join(libraries, entry.Name()), ""); err != nil {
				return err
			}
		}
	}
	return sign(packaged, "")
}
