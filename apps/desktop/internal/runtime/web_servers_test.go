package runtime

import "testing"

// A Worktree offers only servers its own processes run: a server started
// from another Worktree's Terminal belongs to that Worktree even when it
// works in this one, a nested checkout owns servers working inside it, and
// Hearth's own processes are never offered.
func TestWebServersBelongToTheWorktreeThatOwnsThem(t *testing.T) {
	t.Parallel()
	worktrees := map[string]string{"outer": "/code/app", "nested": "/code/app/.worktrees/feature"}
	if got := containingWorktree("/code/app/.worktrees/feature/web", worktrees); got != "nested" {
		t.Fatalf("a server inside the nested checkout was offered in %q", got)
	}
	if got := containingWorktree("/code/application", worktrees); got != "" {
		t.Fatalf("a sibling directory sharing the path prefix was offered in %q", got)
	}
	rows := map[int]processRow{
		10: {pid: 10, ppid: 1},
		11: {pid: 11, ppid: 10},
		12: {pid: 12, ppid: 11, exe: "/usr/local/bin/node"},
	}
	roots := map[int]*worktreeProcess{10: {worktree: "outer", kind: "terminal"}}
	if got := launchingWorktree(12, rows, roots, 1); got != "outer" {
		t.Fatalf("a server started from a Terminal was offered in %q", got)
	}
	shared := map[int]*worktreeProcess{10: {kind: "provider"}}
	if got := launchingWorktree(12, rows, shared, 1); got != "" {
		t.Fatalf("a process without a Worktree claimed the server for %q", got)
	}
	// The desktop (2) runs the Runtime (3) and its browser helper (4); the
	// Runtime runs a Terminal (5) whose framework Python (6) serves a page.
	hearth := map[int]processRow{
		2: {pid: 2, ppid: 1}, 3: {pid: 3, ppid: 2}, 4: {pid: 4, ppid: 2},
		5: {pid: 5, ppid: 3}, 6: {pid: 6, ppid: 5, exe: "/opt/homebrew/Frameworks/Python.framework/Versions/3.13/Resources/Python.app/Contents/MacOS/Python"},
	}
	if !hearthInternalProcess(4, hearth, 3, 2) || !hearthInternalProcess(3, hearth, 3, 2) {
		t.Fatal("Hearth's own process would be offered as a project page")
	}
	if hearthInternalProcess(6, hearth, 3, 2) {
		t.Fatal("a server run from a Terminal was taken for Hearth's own")
	}
}
