package providers

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Installers such as Codex's put a junction on PATH that leads through another
// to the current release. The installed CLI must be found, not reported missing
// and offered for installation, and its real path must name the release, which
// decides how it is updated.
func TestExecutableSelectionFollowsJunctions(t *testing.T) {
	root := t.TempDir()
	release := filepath.Join(root, "releases", "1.0.0")
	binary := filepath.Join(release, "bin", "provider.exe")
	if err := os.MkdirAll(filepath.Dir(binary), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	current, onPath := filepath.Join(root, "current"), filepath.Join(root, "bin")
	for _, link := range [][2]string{{current, release}, {onPath, filepath.Join(current, "bin")}} {
		if output, err := exec.Command("cmd", "/c", "mklink", "/J", link[0], link[1]).CombinedOutput(); err != nil {
			t.Fatalf("create junction: %v %s", err, output)
		}
	}
	selected, err := ResolveExecutable("provider", root, []string{"PATH=" + onPath, "PATHEXT=.exe"})
	if err != nil || selected.Path != filepath.Join(onPath, "provider.exe") {
		t.Fatalf("CLI behind junctions: %+v %v", selected, err)
	}
	// The temporary directory itself can be spelled with a short name.
	want, err := filepath.EvalSymlinks(binary)
	if err != nil {
		t.Fatal(err)
	}
	if selected.RealPath != want {
		t.Fatalf("real path %s, want %s", selected.RealPath, want)
	}
}
