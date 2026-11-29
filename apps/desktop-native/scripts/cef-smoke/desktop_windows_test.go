//go:build windows && hearth_cef_smoke

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtimeclient"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// Restoring a Browser tab must launch the CEF shipped with the desktop.
// The loopback page reports success only after JavaScript sees a visible viewport.
func TestPackagedDesktopRestoresBrowser(t *testing.T) {
	if os.Getenv("HEARTH_RUN_WINDOW_TESTS") != "1" {
		t.Skip("requires a packaged desktop and a visible window")
	}
	dir := os.Getenv("HEARTH_CEF_PACKAGE_DIR")
	if !filepath.IsAbs(dir) {
		t.Fatal("set HEARTH_CEF_PACKAGE_DIR to the absolute Windows package directory")
	}
	rendered := make(chan struct{}, 1)
	callback := "/" + uuid.NewString()
	mux := http.NewServeMux()
	mux.HandleFunc(callback, func(w http.ResponseWriter, _ *http.Request) {
		select {
		case rendered <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<body>Hearth<script>function check(){if(innerWidth>100 && innerHeight>100 && document.visibilityState==='visible'){fetch(%q)}else{requestAnimationFrame(check)}}requestAnimationFrame(check)</script>`, callback)
	})
	site := httptest.NewServer(mux)
	t.Cleanup(site.Close)

	root := t.TempDir()
	args := []string{"--data-root", filepath.Join(root, "data"), "--work-root", filepath.Join(root, "work")}
	seedBrowserSession(t, dir, args, site.URL)
	desktop := exec.Command(filepath.Join(dir, "hearth.exe"), args...)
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
			_ = exec.Command("taskkill", "/PID", fmt.Sprint(desktop.Process.Pid), "/T", "/F").Run()
			<-exited
		}
	})
	select {
	case <-rendered:
	case <-exited:
		t.Fatalf("desktop exited before rendering the restored tab: %v", desktop.ProcessState)
	case <-time.After(90 * time.Second):
		t.Fatal("no JavaScript callback from the visible Browser tab")
	}
}

func seedBrowserSession(t *testing.T, dir string, args []string, url string) {
	t.Helper()
	rt, err := runtimeclient.Start(filepath.Join(dir, "hearth-runtime.exe"), args...)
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
		WorktreeTabBase: c.WorktreeTabBase{ID: uuid.NewString(), Kind: "browser", Title: "CEF verification", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
		WorktreeID:      model.Session.WorktreeID, URL: url, ProfileID: "default",
		Viewport: c.BrowserViewport{Mode: "fill"}, Zoom: 1, ColorScheme: "system",
	}
	session, err := core.InsertWorktreeSidebarTab(model.Session, tab)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.UpdateWorktreeSession(ctx, session); err != nil {
		t.Fatal(err)
	}
}
