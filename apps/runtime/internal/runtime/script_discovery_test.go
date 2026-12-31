package runtime

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Discovery must return launchers with the correct Worktree-relative ownership,
// without evaluating project scripts or shell expressions during inspection.
func TestScriptDiscoveryKeepsCommandsAsData(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	files := map[string]string{
		"package.json":              `{"packageManager":"bun@1.3.0","workspaces":["packages/*"],"scripts":{"build":"touch MUST_NOT_RUN"}}`,
		"packages/app/package.json": `{"scripts":{"test":"touch MUST_NOT_RUN"}}`,
		"go.mod":                    "module example.com/test\n",
	}
	for name, contents := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := DiscoverScriptCommands(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, candidate := range result.Candidates {
		seen[candidate.WorkingDirectory+":"+candidate.Command] = true
	}
	for _, key := range []string{".:bun run build", "packages/app:bun run test", ".:go build ./...", ".:go test ./...", ".:go vet ./..."} {
		if !seen[key] {
			t.Fatalf("wrong launcher or cwd for %q: %#v", key, result)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "MUST_NOT_RUN")); !os.IsNotExist(err) {
		t.Fatal("discovery executed project code")
	}
}

// A project cannot use configuration discovery to read outside its Worktree or
// expand XML entities; overlarge documents must be reported rather than parsed.
func TestScriptDiscoveryPreservesReadBoundaries(t *testing.T) {
	t.Parallel()
	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "package.json"), []byte(`{"scripts":{"outside":"echo secret"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"package.json": "{broken", "pom.xml": `<!DOCTYPE x [<!ENTITY secret SYSTEM "file:///etc/passwd">]><project>&secret;</project>`, "pyproject.toml": strings.Repeat("x", 1024*1024+1)}
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	linked := os.Symlink(filepath.Join(outside, "package.json"), filepath.Join(root, "deno.json"))
	if linked != nil && runtime.GOOS != "windows" { // Windows needs Developer Mode for it.
		t.Fatal(linked)
	}
	result, err := DiscoverScriptCommands(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]int{}
	for _, diagnostic := range result.Diagnostics {
		codes[diagnostic.Code]++
	}
	if len(result.Candidates) != 0 || !result.Truncated || linked == nil && codes["outside"] == 0 || codes["parse"] != 2 {
		t.Fatalf("read boundary or failure reporting lost: %#v", result)
	}
}
