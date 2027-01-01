// Command scripts builds and maintains the desktop application.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const desktopDir = "apps/desktop"

// runtimeDir holds the Runtime and the helper programs that ship with it.
const runtimeDir = "apps/runtime"

const (
	bluetoothUsageDescriptionKey    = "NSBluetoothAlwaysUsageDescription"
	bluetoothUsageDescription       = "Hearth’s built-in browser may use Bluetooth for website features such as signing in with a nearby device."
	localNetworkUsageDescriptionKey = "NSLocalNetworkUsageDescription"
	localNetworkUsageDescription    = "Hearth uses the local network to connect to your other computers, and its built-in browser to open sites on your network."
)

// desktopCommandPackage maps a packaged executable name to its Go command.
func desktopCommandPackage(executableName string) string {
	if executableName == "hearth" {
		return "./" + desktopDir + "/cmd/workbench"
	}
	return "./" + runtimeDir + "/cmd/" + strings.TrimPrefix(executableName, "hearth-")
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: go run ./apps/desktop/scripts {dev|release|publish|relay|validate-updates}")
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	for {
		if _, err := os.Stat(filepath.Join(root, desktopDir, "README.md")); err == nil {
			break
		}
		parent := filepath.Dir(root)
		if parent == root {
			return errors.New("start inside the Hearth repository")
		}
		root = parent
	}
	if err := loadEnvironment(root); err != nil {
		return err
	}
	switch args[0] {
	case "dev":
		return runDevelopment(root, args[1:])
	case "release":
		return runRelease(root, args[1:])
	case "publish":
		return runPublish(root, args[1:])
	case "relay":
		return runRelay(root, args[1:])
	case "rehearse-release":
		if !windowTestsEnabled() {
			return nil
		}
		if len(args) != 4 || !stableVersion.MatchString(args[1]) || !filepath.IsAbs(args[2]) {
			return errors.New("usage: rehearse-release <version> <absolute output directory> <loopback feed>")
		}
		feed, err := url.Parse(args[3])
		if err != nil || feed.Scheme != "http" || feed.Hostname() != "127.0.0.1" || feed.Port() == "" || feed.User != nil || feed.Path != "" || feed.RawQuery != "" || feed.Fragment != "" {
			return errors.New("expected an HTTP feed on the loopback address")
		}
		return buildRelease(root, releaseBuild{version: args[1], out: args[2], arch: runtime.GOARCH, localFeed: args[3], publicKey: os.Getenv("HEARTH_UPDATE_PUBLIC_KEY")})
	case "validate-updates":
		if len(args) != 1 {
			return errors.New("validate-updates takes no arguments")
		}
		return validateUpdates(root)
	default:
		return fmt.Errorf("unknown desktop command %q", args[0])
	}
}

func command(dir, name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = dir, os.Stdin, os.Stdout, os.Stderr
	return cmd
}

func readJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

func jsonBytes(value any, indent string) ([]byte, error) {
	var data strings.Builder
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", indent)
	err := encoder.Encode(value)
	return []byte(data.String()), err
}

func writeJSON(path string, value any, indent string) error {
	data, err := jsonBytes(value, indent)
	if err != nil {
		return err
	}
	return writeAtomic(path, bytes.NewReader(data), 0644)
}

func copyFile(source, destination string) error {
	return copyFileUsing(source, destination, os.Rename)
}

func copyFileUsing(source, destination string, replace func(string, string) error) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	return writeAtomicUsing(destination, input, info.Mode().Perm(), replace)
}

func writeAtomic(destination string, input io.Reader, mode os.FileMode) error {
	return writeAtomicUsing(destination, input, mode, os.Rename)
}

func writeAtomicUsing(destination string, input io.Reader, mode os.FileMode, replace func(string, string) error) error {
	target, err := os.CreateTemp(filepath.Dir(destination), ".hearth-write-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(target.Name()) }()
	_, copyErr := io.Copy(target, input)
	if err := errors.Join(copyErr, target.Chmod(mode), target.Close()); err != nil {
		return err
	}
	return replace(target.Name(), destination)
}

func fileDigest(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	return hex.EncodeToString(hash.Sum(nil)), size, err
}

func verifiedFile(path, expected string) bool {
	digest, _, err := fileDigest(path)
	return err == nil && digest == expected
}

func downloadVerified(url, destination, expected string) error {
	client := &http.Client{Timeout: 15 * time.Minute}
	response, err := client.Get(url)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", url, response.Status)
	}
	file, err := os.CreateTemp(filepath.Dir(destination), ".hearth-download-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	hash := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(file, hash), response.Body)
	if err := errors.Join(copyErr, file.Chmod(0644), file.Close()); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != expected {
		return fmt.Errorf("checksum mismatch for %s", destination)
	}
	return os.Rename(file.Name(), destination)
}
