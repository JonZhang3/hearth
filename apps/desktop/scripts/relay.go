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
	// Library names the file on the host, beside the Runtime that loads it. It is
	// empty for the Runtime itself.
	Library string `json:"library,omitempty"`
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

// relayBuildID names the sources and the linker flags of a build.
func relayBuildID(root, flags string) (string, error) {
	hash := sha256.New()
	_, _ = io.WriteString(hash, flags+"\x00")
	for _, source := range []string{"internal", runtimeDir + "/internal", runtimeDir + "/runtimeclient", runtimeDir + "/cmd/runtime", desktopDir + "/scripts/relay.go", "go.mod", "go.sum"} {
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
	target, err := readDeployment(true)
	if err != nil {
		return "", relayManifest{}, err
	}
	flags := target.ldflags()
	id, err := relayBuildID(root, flags)
	if err != nil {
		return "", relayManifest{}, err
	}
	if out == "" {
		out = filepath.Join(os.TempDir(), "hearth-relay-assets", id)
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
	record := func(target, file, library, built string) error {
		digest, size, err := fileDigest(built)
		if err != nil {
			return err
		}
		if err := os.Rename(built, filepath.Join(out, file)); err != nil {
			return err
		}
		platform, arch, _ := strings.Cut(target, "-")
		if platform == "windows" {
			platform = "win32"
		}
		if arch == "amd64" {
			arch = "x64"
		}
		artifact := relayArtifact{Platform: platform, Arch: arch, File: file, SHA256: digest, Size: size, Library: library}
		for i, previous := range manifest.Artifacts {
			if previous.File == file {
				manifest.Artifacts[i] = artifact
				return nil
			}
		}
		manifest.Artifacts = append(manifest.Artifacts, artifact)
		return nil
	}
	current := func(file string) bool {
		artifact := cache[file]
		if artifact.SHA256 == "" {
			return false
		}
		digest, size, err := fileDigest(filepath.Join(out, file))
		return err == nil && digest == artifact.SHA256 && size == artifact.Size
	}
	for _, target := range targets {
		// A host may not reach the internet, so its terminal library ships too.
		library, err := terminalLibrary(root, target)
		if err != nil {
			return "", manifest, err
		}
		name := filepath.Base(library)
		if file := "terminal-" + target + filepath.Ext(name); !current(file) {
			staged := filepath.Join(out, ".terminal-"+target)
			err := copyFile(library, staged)
			if err == nil {
				err = record(target, file, name, staged)
			}
			if err != nil {
				return "", manifest, err
			}
		}
		platform, arch, _ := strings.Cut(target, "-")
		file := "hearth-runtime-" + target
		if platform == "windows" {
			file += ".exe"
		}
		if current(file) {
			continue
		}
		staging, err := os.MkdirTemp(out, ".relay-*")
		if err != nil {
			return "", manifest, err
		}
		err = func() error {
			defer func() { _ = os.RemoveAll(staging) }()
			temporary := filepath.Join(staging, file)
			cmd := command(root, "go", "build", "-trimpath", "-ldflags", "-s -w -X main.buildID="+id+" "+flags, "-o", temporary, "./"+runtimeDir+"/cmd/runtime")
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+platform, "GOARCH="+arch)
			cmd.Stdout = os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("build Runtime for %s: %w", target, err)
			}
			return record(target, file, "", temporary)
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
