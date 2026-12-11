package runtime

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

// A Worktree offers only servers its own processes run: a server started
// from another Worktree's Terminal belongs to that Worktree even when it
// works in this one, a nested checkout owns servers working inside it, and
// Hearth's own processes are never offered.
func TestWebServersBelongToTheWorktreeThatOwnsThem(t *testing.T) {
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
	if got := webServerName(hearth[6].exe, []string{hearth[6].exe, "manage.py", "runserver"}); got != "manage" {
		t.Fatalf("framework Python serving manage.py was named %q", got)
	}
}

// Only servers answering with an HTML page are offered, including those
// that do not serve HEAD or serve over TLS; JSON APIs and non-HTTP services
// are not, and a server that has not answered yet is not ruled out.
func TestWebServerProbeOffersOnlyPages(t *testing.T) {
	serve := func(handler http.HandlerFunc) (string, int) {
		t.Helper()
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		host, port, _ := net.SplitHostPort(server.Listener.Addr().String())
		number, _ := strconv.Atoi(port)
		return host, number
	}
	page := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
	}
	api := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
	}
	headless := func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		page(w, r)
	}
	for name, test := range map[string]struct {
		handler http.HandlerFunc
		html    bool
	}{"page": {page, true}, "api": {api, false}, "page without HEAD": {headless, true}} {
		host, port := serve(test.handler)
		if got := probeWebPage(context.Background(), host, port); got.html != test.html || got.retry {
			t.Errorf("%s: offered=%v retry=%v, want offered=%v", name, got.html, got.retry, test.html)
		}
	}
	secure := httptest.NewTLSServer(http.HandlerFunc(page))
	defer secure.Close()
	host, port, _ := net.SplitHostPort(secure.Listener.Addr().String())
	number, _ := strconv.Atoi(port)
	if got := probeWebPage(context.Background(), host, number); !got.html || got.scheme != "https" {
		t.Fatalf("an HTTPS page was offered=%v over %q", got.html, got.scheme)
	}
	// A server still starting drops connections; it is asked again later.
	starting, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = starting.Close() }()
	go func() {
		for {
			conn, err := starting.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	if got := probeWebPage(context.Background(), "127.0.0.1", starting.Addr().(*net.TCPAddr).Port); !got.retry {
		t.Fatal("a server still starting was ruled out for good")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("-ERR unknown command\r\n"))
			_ = conn.Close()
		}
	}()
	if got := probeWebPage(context.Background(), "127.0.0.1", listener.Addr().(*net.TCPAddr).Port); got.html || got.retry {
		t.Fatal("a non-HTTP service was offered as a page")
	}
}
