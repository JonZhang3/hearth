package providers

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An installer script must run in Git's bash even when WSL's comes first on
// PATH, which would install the Linux program inside the Linux system. Without
// Git the script must not run at all.
func TestInstallerShellIsNeverWSL(t *testing.T) {
	root := t.TempDir()
	write := func(path string) string {
		t.Helper()
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fixture"), 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	wsl := filepath.Dir(write(`System32\bash.exe`))
	if shell, found := InstallerShell(root, []string{"PATH=" + wsl}); found {
		t.Fatalf("chose %s without Git", shell)
	}
	write(`Git\git-bash.exe`)
	want := write(`Git\bin\bash.exe`)
	for _, git := range []string{`Git\cmd\git.exe`, `Git\mingw64\bin\git.exe`} {
		path := wsl + ";" + filepath.Dir(write(git))
		if shell, found := InstallerShell(root, []string{"PATH=" + path}); !found || shell != want {
			t.Fatalf("with %s chose %q, want %q", git, shell, want)
		}
	}
	if shell, found := InstallerShell(root, []string{"PATH=" + wsl, "ProgramFiles=" + root}); !found || shell != want {
		t.Fatalf("with Git off PATH chose %q, want %q", shell, want)
	}
}

// A failed or stuck installer must never count as done, and what it printed
// last is what tells the person why. A stuck one ends with what it started.
func TestInstallerFailureAndTimeoutAreReported(t *testing.T) {
	shell, found := InstallerShell(t.TempDir(), os.Environ())
	if !found {
		t.Skip("Git for Windows is not installed")
	}
	options := CommandOptions{Cwd: t.TempDir(), Env: os.Environ(), MaxBuffer: 6, Timeout: 30 * time.Second}
	output, err := RunInstallerCommand(shell, []string{"-s"}, []byte("printf 'some progress, reason' >&2\nexit 3\n"), options)
	if err == nil || err.Error() != "Installer exited with 3." || output.Stderr != "reason" {
		t.Fatalf("failed installer: %+v %v", output, err)
	}
	options.Timeout = 2 * time.Second
	start := time.Now()
	if _, err = RunInstallerCommand(shell, []string{"-s"}, []byte("sleep 60\n"), options); err == nil {
		t.Fatal("a stuck installer reported success")
	}
	if waited := time.Since(start); waited > 20*time.Second {
		t.Fatalf("a stuck installer held the update for %s", waited)
	}
}
