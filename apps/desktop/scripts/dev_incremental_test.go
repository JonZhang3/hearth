package main

import (
	"debug/buildinfo"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMacOSReleaseRequiresSimulatorAssets(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Simulator assets are bundled on macOS only")
	}
	root := t.TempDir()
	bin, resources := filepath.Join(root, "bin"), filepath.Join(root, "resources")
	if files, err := simulatorBundleFiles(root, runtime.GOARCH, bin, resources, false); err != nil || len(files) != 0 {
		t.Fatalf("development cannot omit the Simulator helper: files=%v, err=%v", files, err)
	}
	if _, err := simulatorBundleFiles(root, runtime.GOARCH, bin, resources, true); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("macOS release did not reject a missing Simulator helper: %v", err)
	}
	arch := "arm64"
	if runtime.GOARCH == "amd64" {
		arch = "x64"
	}
	source := filepath.Join(root, ".native", "simulator", arch)
	if err := os.MkdirAll(source, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "hearth-simulator"), []byte("helper"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := simulatorBundleFiles(root, runtime.GOARCH, bin, resources, true); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("macOS release accepted a helper without its guest bridge: %v", err)
	}
}

func TestDevelopmentGoBuildReusesOnlyUnchangedCommands(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	host, err := exec.Command("go", "env", "GOHOSTARCH").Output()
	if err != nil {
		t.Fatal(err)
	}
	hostArch := strings.TrimSpace(string(host))
	t.Setenv("GOOS", runtime.GOOS)
	t.Setenv("GOARCH", hostArch)
	t.Setenv("CGO_ENABLED", "0")
	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module dev-test\n\ngo 1.24\n")
	write("apps/desktop/cmd/workbench/main.go", `package main
import _ "embed"
//go:embed reply.txt
var reply string
func main() { print(reply) }
`)
	write("apps/desktop/cmd/workbench/reply.txt", "first")
	write("apps/desktop/cmd/runtime/main.go", "package main\nfunc main() {}\n")
	write("apps/desktop/cmd/ssh-askpass/main.go", "package main\nfunc main() {}\n")
	goBin := filepath.Join(root, "go-bin")
	build := func() {
		t.Helper()
		if err := installDevelopmentGo(root, goBin, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	info := func(name string) os.FileInfo {
		t.Helper()
		f, err := os.Stat(filepath.Join(goBin, executable(name)))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}

	build()
	workbench, runtimeBin, askpass := info("workbench"), info("runtime"), info("ssh-askpass")
	build()
	if !os.SameFile(workbench, info("workbench")) {
		t.Fatal("an unchanged desktop executable was replaced")
	}
	write("apps/desktop/cmd/workbench/reply.txt", "changed")
	build()
	if !os.SameFile(runtimeBin, info("runtime")) || !os.SameFile(askpass, info("ssh-askpass")) {
		t.Fatal("a desktop-only input replaced a Runtime or SSH askpass executable")
	}
	got, err := exec.Command(filepath.Join(goBin, executable("workbench"))).CombinedOutput()
	if err != nil || string(got) != "changed" {
		t.Fatalf("desktop executable did not pick up changed embedded input: %q, %v", got, err)
	}
	crossArch := "amd64"
	if hostArch == crossArch {
		crossArch = "arm64"
	}
	t.Setenv("GOARCH", crossArch)
	build()
	for _, name := range []string{"workbench", "runtime", "ssh-askpass"} {
		info, err := buildinfo.ReadFile(filepath.Join(goBin, executable(name)))
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, entry := range info.Settings {
			if entry.Key == "GOARCH" {
				got = entry.Value
			}
		}
		if got != crossArch {
			t.Fatalf("%s built for %q, want %q", name, got, crossArch)
		}
	}
}

func TestReplaceRunningExecutablePreservesLastBuildOnFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		dir := t.TempDir()
		source := filepath.Join(dir, "staged.exe")
		destination := filepath.Join(dir, "hearth.exe")
		for path, text := range map[string]string{source: "new", destination: "old"} {
			if err := os.WriteFile(path, []byte(text), 0755); err != nil {
				t.Fatal(err)
			}
		}
		rename := func(from, to string) error {
			if from == source && to == destination {
				if _, err := os.Stat(to); err == nil {
					return errors.New("the running executable cannot be overwritten")
				}
				if fail {
					return errors.New("publish failed")
				}
			}
			return os.Rename(from, to)
		}
		err := replaceRunningExecutable(source, destination, rename)
		want := "new"
		if fail {
			want = "old"
		}
		got, readErr := os.ReadFile(destination)
		if (err != nil) != fail || readErr != nil || string(got) != want {
			t.Fatalf("publish error=%v, read error=%v, got %q, want %q", err, readErr, got, want)
		}
	}
}

func TestDevelopmentFilesAdoptUnchangedUnsignedDLLWithoutBuildState(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "cached-ghostty-vt.dll")
	destination := filepath.Join(dir, "ghostty-vt.dll")
	for _, path := range []string{source, destination} {
		if err := os.WriteFile(path, []byte("Ghostty library"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.Stat(destination)
	if err != nil {
		t.Fatal(err)
	}
	next := developmentBuildState{Files: make(map[string]developmentArtifact)}
	changed, err := stageDevelopmentFiles(dir, []developmentFile{{source: source, destination: destination, sign: true}}, developmentBuildState{}, &next)
	if err != nil || changed {
		t.Fatalf("staging an unchanged DLL without build state: changed=%v, error=%v", changed, err)
	}
	after, err := os.Stat(destination)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("the DLL was replaced: %v", err)
	}
	if record := next.Files[destination]; record.Input == "" || record.Output != record.Input {
		t.Fatalf("the existing DLL was not recorded: %+v", record)
	}
}
