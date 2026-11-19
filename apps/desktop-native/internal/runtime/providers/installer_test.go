package providers

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestProviderInstallerChild(t *testing.T) {
	marker := -1
	for i, arg := range os.Args {
		if arg == "provider-installer-child" {
			marker = i
			break
		}
	}
	if marker < 0 {
		return
	}
	mode := os.Args[marker+1]
	if mode == "parent" {
		binary, _ := os.Executable()
		child := exec.Command(binary, "-test.run=^TestProviderInstallerChild$", "--", "provider-installer-child", "descendant", os.Args[marker+2])
		child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(3)
		}
		fmt.Print("parent")
		os.Exit(0)
	}
	if mode == "descendant" {
		gate := os.Args[marker+2]
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(gate); err == nil {
				fmt.Print("late")
				_ = os.WriteFile(gate+".done", []byte("done"), 0600)
				os.Exit(0)
			}
			time.Sleep(5 * time.Millisecond)
		}
		_ = os.WriteFile(gate+".done", []byte("timeout"), 0600)
		os.Exit(2)
	}
	if mode == "timeout" {
		time.Sleep(5 * time.Second)
		os.Exit(0)
	}
	body, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(4)
	}
	if mode == "failure" {
		_, _ = os.Stdout.WriteString("not returned on failure")
		_, _ = os.Stderr.Write(body)
		os.Exit(7)
	}
	_, _ = os.Stdout.Write(body)
	os.Exit(0)
}

// Installer noise must retain final diagnostics without killing the installer;
// stdin is delivered intact and the retained budget counts UTF-16, not UTF-8 bytes.
func TestInstallerCommandRetainsTailAndFailureDiagnostics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows installer adapter remains pending")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	run := func(mode, body string, timeout time.Duration) (CommandOutput, error) {
		return RunInstallerCommand(binary, []string{"-test.run=^TestProviderInstallerChild$", "--", "provider-installer-child", mode}, []byte(body), CommandOptions{Cwd: t.TempDir(), Timeout: timeout, MaxBuffer: 13})
	}
	body := "discard prefix" + strings.Repeat("🙂", 20) + "终"
	output, err := run("echo", body, 5*time.Second)
	if err != nil || output.Stdout != strings.Repeat("🙂", 6)+"终" {
		t.Fatal("installer tail or input corrupted", output, err)
	}
	output, err = run("failure", body, 5*time.Second)
	if err == nil || err.Error() != "Installer exited with 7." || output.Stdout != "" || output.Stderr != strings.Repeat("🙂", 6)+"终" {
		t.Fatal("installer failure lost final diagnostic", output, err)
	}
	_, err = run("timeout", "", 100*time.Millisecond)
	if err == nil || err.Error() != "Installer exited with -1." {
		t.Fatal("installer timeout misreported completion", err)
	}
}

// A background service inheriting installer stdout cannot keep maintenance
// pending, and its pipe must remain usable after the installer result returns.
func TestInstallerCompletionDoesNotWaitForDescendantPipes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows installer adapter remains pending")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	gate := filepath.Join(root, "release-descendant")
	defer func() { _ = os.WriteFile(gate, []byte("release"), 0600) }()
	output, err := RunInstallerCommand(binary, []string{"-test.run=^TestProviderInstallerChild$", "--", "provider-installer-child", "parent", gate}, nil, CommandOptions{Cwd: root, Timeout: 5 * time.Second, MaxBuffer: 10240})
	if err != nil || output.Stdout != "parent" {
		t.Fatal("installer result lost exit-time output", output, err)
	}
	if _, err = os.Stat(gate + ".done"); !os.IsNotExist(err) {
		t.Fatal("completion waited for descendant instead of parent", err)
	}
	if err = os.WriteFile(gate, []byte("release"), 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if body, err := os.ReadFile(gate + ".done"); err == nil {
			if string(body) != "done" {
				t.Fatal("descendant timed out", string(body))
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("descendant could not finish after inherited pipe handoff")
}
