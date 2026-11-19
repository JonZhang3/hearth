package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

func windowTestsEnabled() bool {
	if os.Getenv("HEARTH_RUN_WINDOW_TESTS") == "1" {
		return true
	}
	fmt.Println("SKIPPED: visible window automation is opt-in. Set HEARTH_RUN_WINDOW_TESTS=1 to run this entry.")
	return false
}

func validateUpdates(root string) error {
	if !windowTestsEnabled() {
		return nil
	}
	if runtime.GOOS != "darwin" {
		return errors.New("this manual installation scenario requires macOS")
	}
	current, err := desktopVersion(root)
	if err != nil {
		return err
	}
	prefix, patch, _ := strings.Cut(current, ".")
	minor, patch, _ := strings.Cut(patch, ".")
	revision, err := strconv.Atoi(patch)
	if err != nil || revision == int(^uint(0)>>1) {
		return errors.New("invalid application patch version")
	}
	next := fmt.Sprintf("%s.%s.%d", prefix, minor, revision+1)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dataRoot, err := os.MkdirTemp("", "hearth-update-parity-")
	if err != nil {
		return err
	}
	ready := false
	defer func() {
		if !ready {
			_ = os.RemoveAll(dataRoot)
		}
	}()
	preferences := []byte(`{"language":"zh-CN","theme":"system","notifications":{"timing":"never","sound":"system","soundVolume":0}}`)
	if err := os.WriteFile(filepath.Join(dataRoot, "preferences.json"), preferences, 0600); err != nil {
		return err
	}
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		return err
	}
	key := base64.StdEncoding.EncodeToString(public)
	base := "http://" + listener.Addr().String()
	feed := base + "/manifest.json"
	_, err = buildDevelopment(root, dataRoot, &updateBuild{next, feed, key, "next"})
	if err != nil {
		return err
	}
	bundle, err := buildDevelopment(root, dataRoot, &updateBuild{current, feed, key, "current"})
	if err != nil {
		return err
	}
	archive := filepath.Join(dataRoot, "archive.tar.gz")
	pack := command(root, "/usr/bin/tar", "-czf", archive, "-C", filepath.Join(root, ".native", "update-validation-next"), appName)
	pack.Env = append(os.Environ(), "COPYFILE_DISABLE=1")
	if err := pack.Run(); err != nil {
		return err
	}
	digest, size, err := fileDigest(archive)
	if err != nil {
		return err
	}
	signed, err := hex.DecodeString(digest)
	if err != nil {
		return err
	}
	manifest, err := jsonBytes(map[string]any{"version": next, "url": base + "/archive.tar.gz", "size": size,
		"signature": base64.StdEncoding.EncodeToString(ed25519.Sign(private, signed)), "notes": "Disposable native installation parity scenario"}, "")
	if err != nil {
		return err
	}
	result := map[string]any{"dataRoot": dataRoot, "currentVersion": current, "nextVersion": next, "bundle": bundle, "feed": feed}
	if err := writeJSON(filepath.Join(dataRoot, "scenario.json"), result, "  "); err != nil {
		return err
	}
	server := &http.Server{Handler: updateHandler(manifest, archive, size), ReadHeaderTimeout: 5 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	defer func() { _ = server.Close() }()
	result["ready"] = true
	output, err := jsonBytes(result, "")
	if err != nil {
		return err
	}
	ready = true
	fmt.Print(string(output))
	select {
	case <-ctx.Done():
		return nil
	case err := <-done:
		return err
	}
}

func updateHandler(manifest []byte, archive string, size int64) http.Handler {
	var checked, transferred atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("/manifest.json", func(w http.ResponseWriter, _ *http.Request) {
		if !checked.Swap(true) {
			http.Error(w, "Isolated check failure", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(manifest)
	})
	mux.HandleFunc("/archive.tar.gz", func(w http.ResponseWriter, request *http.Request) {
		if !transferred.Swap(true) {
			http.Error(w, "Isolated transfer failure", http.StatusServiceUnavailable)
			return
		}
		file, err := os.Open(archive)
		if err != nil {
			http.Error(w, "Archive unavailable", http.StatusInternalServerError)
			return
		}
		defer func() { _ = file.Close() }()
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		controller := http.NewResponseController(w)
		for remaining := size; remaining > 0; {
			select {
			case <-request.Context().Done():
				return
			case <-ticker.C:
				n, err := io.CopyN(w, file, min(remaining, 65536))
				if err != nil {
					return
				}
				remaining -= n
				if err := controller.Flush(); err != nil {
					return
				}
			}
		}
	})
	return mux
}
