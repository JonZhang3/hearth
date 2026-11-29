package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type relayArtifact struct {
	Platform string `json:"platform"`
	Arch     string `json:"arch"`
	File     string `json:"file"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
}

type relayManifest struct {
	BuildID   string          `json:"buildId"`
	Artifacts []relayArtifact `json:"artifacts"`
}

var relayTargets = []string{"darwin-arm64", "darwin-amd64", "linux-arm64", "linux-amd64", "windows-arm64", "windows-amd64"}

func runRelay(root string, args []string) error {
	var out string
	targets := []string{runtime.GOOS + "-" + runtime.GOARCH}
	for _, arg := range args {
		if arg == "--all" {
			targets = relayTargets
			continue
		}
		if strings.HasPrefix(arg, "-") || out != "" {
			return fmt.Errorf("usage: relay [output-directory] [--all]")
		}
		var err error
		out, err = filepath.Abs(arg)
		if err != nil {
			return err
		}
	}
	directory, _, err := buildRelay(root, out, targets)
	if err == nil {
		fmt.Println(directory)
	}
	return err
}

func relayBuildID(root string) (string, error) {
	hash := sha256.New()
	for _, source := range []string{"internal", nativeDir + "/internal/runtime", nativeDir + "/internal/plugins", nativeDir + "/cmd/hearth-relay", nativeDir + "/scripts/relay.go", "go.mod", "go.sum"} {
		err := filepath.WalkDir(filepath.Join(root, source), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			name, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			file, err := os.Open(path)
			if err != nil {
				return err
			}
			defer func() { _ = file.Close() }()
			_, _ = io.WriteString(hash, filepath.ToSlash(name)+"\x00")
			_, err = io.Copy(hash, file)
			return err
		})
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func buildRelay(root, out string, targets []string) (string, relayManifest, error) {
	id, err := relayBuildID(root)
	if err != nil {
		return "", relayManifest{}, err
	}
	if out == "" {
		out = filepath.Join(os.TempDir(), "hearth-native-relay-assets", id)
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		return "", relayManifest{}, err
	}
	path := filepath.Join(out, "manifest.json")
	var old relayManifest
	_ = readJSON(path, &old)
	manifest := relayManifest{BuildID: id}
	cache := make(map[string]relayArtifact)
	if old.BuildID == id {
		manifest.Artifacts = old.Artifacts
		for _, artifact := range old.Artifacts {
			cache[artifact.File] = artifact
		}
	}
	for _, target := range targets {
		platform, arch, _ := strings.Cut(target, "-")
		file := "hearth-relay-" + target
		if platform == "windows" {
			file += ".exe"
		}
		destination := filepath.Join(out, file)
		if artifact := cache[file]; artifact.SHA256 != "" {
			digest, size, err := fileDigest(destination)
			if err == nil && digest == artifact.SHA256 && size == artifact.Size {
				continue
			}
		}
		staging, err := os.MkdirTemp(out, ".relay-*")
		if err != nil {
			return "", manifest, err
		}
		err = func() error {
			defer func() { _ = os.RemoveAll(staging) }()
			temporary := filepath.Join(staging, file)
			cmd := command(root, "go", "build", "-trimpath", "-ldflags", "-s -w -X main.buildID="+id, "-o", temporary, "./"+nativeDir+"/cmd/hearth-relay")
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+platform, "GOARCH="+arch)
			cmd.Stdout = os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("build Relay for %s: %w", target, err)
			}
			digest, size, err := fileDigest(temporary)
			if err != nil {
				return err
			}
			if err := os.Rename(temporary, destination); err != nil {
				return err
			}
			if platform == "windows" {
				platform = "win32"
			}
			if arch == "amd64" {
				arch = "x64"
			}
			artifact := relayArtifact{Platform: platform, Arch: arch, File: file, SHA256: digest, Size: size}
			for i, previous := range manifest.Artifacts {
				if previous.File == file {
					manifest.Artifacts[i] = artifact
					return nil
				}
			}
			manifest.Artifacts = append(manifest.Artifacts, artifact)
			return nil
		}()
		if err != nil {
			return "", manifest, err
		}
	}
	if err := writeJSON(path, manifest, "  "); err != nil {
		return "", manifest, err
	}
	return out, manifest, nil
}
