//go:build (windows || darwin) && hearth_cef_smoke

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/runtime/runtimeclient"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// Restoring a Browser tab must launch the CEF shipped with the desktop.
// The loopback page reports success only if the restored 200% preview keeps
// the full CSS viewport and the device's media-query breakpoint.
func TestPackagedDesktopRestoresBrowser(t *testing.T) {
	if os.Getenv("HEARTH_RUN_WINDOW_TESTS") != "1" {
		t.Skip("requires a packaged desktop and a visible window")
	}
	dir := os.Getenv("HEARTH_CEF_PACKAGE_DIR")
	if !filepath.IsAbs(dir) {
		t.Fatal("set HEARTH_CEF_PACKAGE_DIR to the absolute directory containing the packaged desktop executable")
	}
	permission := make(chan string, 1)
	callback := "/" + uuid.NewString()
	mux := http.NewServeMux()
	mux.HandleFunc(callback, func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("hearth_probe")
		if err != nil || cookie.Value != "isolated-cookie" {
			t.Error("the test browser did not return its profile cookie")
		}
		select {
		case permission <- r.URL.Query().Get("notifications"):
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		http.SetCookie(w, &http.Cookie{Name: "hearth_probe", Value: "isolated-cookie", MaxAge: 3600, Path: "/"})
		fmt.Fprintf(w, `<body>Hearth<script>
let stableSince;
function check() {
  const keepsLayout = devicePixelRatio === 1 && innerWidth === 768 && innerHeight === 1024 && matchMedia('(min-width: 700px)').matches;
  if (!keepsLayout || document.visibilityState !== 'visible') {
    stableSince = undefined;
    setTimeout(check, 100);
    return;
  }
  stableSince ??= performance.now();
  if (performance.now() - stableSince < 3500) {
    setTimeout(check, 100);
    return;
  }
  const permission = typeof Notification === 'undefined' ? 'unavailable' : Notification.permission;
  fetch(%q + '?notifications=' + encodeURIComponent(permission));
}
check();
</script>`, callback)
	})
	site := httptest.NewServer(mux)
	t.Cleanup(site.Close)

	root := t.TempDir()
	args := []string{"--data-root", filepath.Join(root, "data"), "--work-root", filepath.Join(root, "work")}
	seedBrowserSession(t, dir, root, site.URL)
	desktop := exec.Command(filepath.Join(dir, packagedExecutable("hearth")), args...)
	if runtime.GOOS == "darwin" {
		// PrepareDataRoot resolves symlinks before the desktop initializes CEF.
		dir, err := filepath.EvalSymlinks(root)
		if err != nil {
			t.Fatal(err)
		}
		desktop.Env = append(desktop.Environ(), "HEARTH_CEF_TEST_PROFILE_ROOT="+filepath.Join(dir, "data", "browser"))
	}
	desktop.Stdout, desktop.Stderr = os.Stdout, os.Stderr
	if err := desktop.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = desktop.Wait(); close(exited) }()
	t.Cleanup(func() {
		select {
		case <-exited:
			return
		default:
			if runtime.GOOS == "windows" {
				_ = exec.Command("taskkill", "/PID", fmt.Sprint(desktop.Process.Pid), "/T", "/F").Run()
			} else {
				_ = desktop.Process.Signal(syscall.SIGTERM)
			}
			<-exited
		}
	})
	select {
	case state := <-permission:
		if state != "unavailable" && state != "denied" {
			t.Fatalf("embedded page can request system notifications: %q", state)
		}
	case <-exited:
		t.Fatalf("desktop exited before rendering the restored tab: %v", desktop.ProcessState)
	case <-time.After(90 * time.Second):
		t.Fatal("no JavaScript callback from the visible Browser tab")
	}
}

func seedBrowserSession(t *testing.T, dir, root, url string) {
	t.Helper()
	rt, err := runtimeclient.Connect(runtimeclient.Options{
		Executable: filepath.Join(dir, packagedExecutable("hearth-runtime")),
		DataRoot:   filepath.Join(root, "data"), Arguments: []string{"--work-root", filepath.Join(root, "work")},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	_, model, err := app.NewProjectActivation(rt).Add(ctx, c.ProjectAddInput{Path: t.TempDir(), Mode: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	if model == nil || model.Session == nil {
		t.Fatal("the test project has no active worktree")
	}
	tab := &c.BrowserTab{
		ViewTabBase: c.ViewTabBase{ID: uuid.NewString(), Kind: "browser", Title: "CEF verification", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
		WorktreeID:  model.Session.WorktreeID, URL: url, ProfileID: "default",
		Viewport: c.BrowserViewport{Mode: c.BrowserViewportModeDevice, Width: 768, Height: 1024, PresetID: "ipad-mini", ScalePercent: 200}, Zoom: 1, ColorScheme: "system",
	}
	session, err := core.InsertViewSidebarTab(model.Session, tab)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.UpdateChatView(ctx, session); err != nil {
		t.Fatal(err)
	}
}

func packagedExecutable(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}
