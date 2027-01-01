package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// buildServerPackage adds what a Linux computer without a desktop needs to the
// files of a release: an archive with the Runtime and the script that installs
// it. Their names have no version, so that the newest ones have fixed addresses.
func buildServerPackage(root, out, version string, target deployment) error {
	name := runtime.GOOS + "-" + runtime.GOARCH
	staging, err := os.MkdirTemp(filepath.Dir(out), "server-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(staging) }()
	files := filepath.Join(staging, "hearth-server")
	if err := os.Mkdir(files, 0755); err != nil {
		return err
	}
	id, err := relayBuildID(root, target.ldflags())
	if err != nil {
		return err
	}
	build := command(root, "go", "build", "-trimpath", "-ldflags=-s -w -X main.buildID="+id+" -X main.version="+version+" "+target.ldflags(),
		"-o", filepath.Join(files, "hearth"), "./"+runtimeDir+"/cmd/runtime")
	// Without cgo it runs on every distribution.
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if err := build.Run(); err != nil {
		return err
	}
	library, err := terminalLibrary(root, name)
	if err != nil {
		return err
	}
	for source, destination := range map[string]string{library: filepath.Base(library), filepath.Join(root, "LICENSE"): "LICENSE"} {
		if err := copyFile(source, filepath.Join(files, destination)); err != nil {
			return err
		}
	}
	directory := filepath.Join(out, name)
	archive, script := filepath.Join(directory, "hearth-server-"+name+".tar.gz"), filepath.Join(directory, "install-server.sh")
	if err := command(staging, "tar", "--owner=0", "--group=0", "-czf", archive, "hearth-server").Run(); err != nil {
		return err
	}
	source, err := os.ReadFile(filepath.Join(root, runtimeDir, "package", "install-server.sh"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(script, []byte(strings.Replace(string(source), "@REPOSITORY@", target.repository, 1)), 0755); err != nil {
		return err
	}
	sums, err := os.OpenFile(filepath.Join(out, "SHA256SUMS"), os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer func() { _ = sums.Close() }()
	for _, path := range []string{archive, script} {
		digest, _, err := fileDigest(path)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(sums, "%s  %s\n", digest, filepath.Base(path)); err != nil {
			return err
		}
	}
	return nil
}
