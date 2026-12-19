package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func simulatorBundleFiles(root, goarch, bin, resources string, required bool) ([]developmentFile, error) {
	if runtime.GOOS != "darwin" {
		return nil, nil
	}
	arch := "arm64"
	nativeArch := arch
	if goarch == "amd64" {
		arch, nativeArch = "x86_64", "x64"
	}
	source := filepath.Join(root, ".native", "simulator", nativeArch)
	helper := filepath.Join(source, "hearth-simulator")
	if _, err := os.Stat(helper); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read Simulator helper: %w", err)
		}
		if required {
			return nil, fmt.Errorf("macOS release requires the Simulator helper; run HEARTH_SIMULATOR_ARCH=%s node apps/desktop/native/simulator/build.cjs --from-source: %w", nativeArch, err)
		}
		return nil, nil
	}
	for _, name := range []string{"hearth-simulator", "SimulatorFrameworkBridge-iOS", "idb-LICENSE"} {
		path := filepath.Join(source, name)
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("read Simulator bundle input: %w", err)
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return nil, fmt.Errorf("invalid Simulator bundle input %s", path)
		}
	}
	folder := filepath.Join(resources, "Simulator")
	if err := os.MkdirAll(folder, 0755); err != nil {
		return nil, err
	}
	importsSource := filepath.Join(root, "apps", "desktop", "native", "simulator", "imports")
	importsApp := filepath.Join(source, "Hearth Imports.app")
	if err := os.MkdirAll(importsApp, 0755); err != nil {
		return nil, err
	}
	sdk, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").Output()
	if err != nil {
		return nil, err
	}
	if err := command(root, "xcrun", "--sdk", "iphonesimulator", "clang", "-target", arch+"-apple-ios15.0-simulator", "-isysroot", strings.TrimSpace(string(sdk)), "-framework", "UIKit", "-lobjc", filepath.Join(importsSource, "main.m"), "-o", filepath.Join(importsApp, "HearthImports")).Run(); err != nil {
		return nil, err
	}
	destApp := filepath.Join(folder, "Hearth Imports.app")
	if err := os.MkdirAll(destApp, 0755); err != nil {
		return nil, err
	}
	return []developmentFile{
		{source: helper, destination: filepath.Join(bin, "hearth-simulator"), sign: true},
		{source: filepath.Join(source, "SimulatorFrameworkBridge-iOS"), destination: filepath.Join(folder, "SimulatorFrameworkBridge-iOS")},
		{source: filepath.Join(source, "idb-LICENSE"), destination: filepath.Join(folder, "idb-LICENSE")},
		{source: filepath.Join(importsSource, "Info.plist"), destination: filepath.Join(destApp, "Info.plist")},
		{source: filepath.Join(importsApp, "HearthImports"), destination: filepath.Join(destApp, "HearthImports")},
	}, nil
}
