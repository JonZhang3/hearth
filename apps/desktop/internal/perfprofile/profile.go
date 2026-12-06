// Package perfprofile captures opt-in profiles of local Hearth processes.
package perfprofile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"strings"
	"time"
)

const (
	requestInterval = 250 * time.Millisecond
	cpuDuration     = 15 * time.Second
)

// Set by the release packager for builds that start with profiling enabled.
var enabledByDefault string

// Start watches for local capture requests when profiling is enabled.
// The returned function stops the watcher and flushes an in-progress CPU capture.
func Start(process, dataRoot string) func() {
	parent := os.Getenv("HEARTH_PROFILE_DIR")
	if parent == "" {
		if enabledByDefault != "1" {
			return func() {}
		}
		parent = filepath.Join(dataRoot, "performance-profiles")
		if err := os.MkdirAll(parent, 0o700); err != nil {
			log.Printf("performance profiling unavailable: %v", err)
			return func() {}
		}
	}
	if !filepath.IsAbs(parent) {
		log.Print("performance profiling requires an absolute HEARTH_PROFILE_DIR")
		return func() {}
	}
	dir, err := os.MkdirTemp(parent, fmt.Sprintf("%s-%d-", process, os.Getpid()))
	if err != nil {
		log.Printf("performance profiling unavailable: %v", err)
		return func() {}
	}
	log.Printf("performance profiling enabled for %s in %s", process, dir)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		watch(ctx, dir)
	}()
	return func() {
		cancel()
		<-done
	}
}

func watch(ctx context.Context, dir string) {
	ticker := time.NewTicker(requestInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, kind := range []string{"heap", "gc", "release", "cpu"} {
				if ctx.Err() != nil {
					return
				}
				request := filepath.Join(dir, kind+".request")
				info, err := os.Lstat(request)
				if err != nil || !info.Mode().IsRegular() || os.Remove(request) != nil {
					continue
				}
				if err := capture(ctx, dir, kind); err != nil {
					log.Printf("performance profiling %s failed: %v", kind, err)
				}
			}
		}
	}
}

func capture(ctx context.Context, dir, kind string) error {
	started := time.Now().UTC()
	staging, err := os.MkdirTemp(dir, "."+started.Format("20060102T150405.000000000Z")+"-"+kind+"-")
	if err != nil {
		return err
	}
	defer func() {
		if err := os.RemoveAll(staging); err != nil {
			log.Printf("performance profiling could not remove %s: %v", staging, err)
		}
	}()
	if kind == "cpu" {
		err = writeFile(staging, "cpu.pprof", func(out io.Writer) error {
			if err := pprof.StartCPUProfile(out); err != nil {
				return err
			}
			timer := time.NewTimer(cpuDuration)
			defer timer.Stop()
			select {
			case <-ctx.Done():
			case <-timer.C:
			}
			pprof.StopCPUProfile()
			return nil
		})
	} else {
		err = captureHeap(staging, kind)
	}
	if err != nil {
		return err
	}
	// Publish the capture only after all its files have been closed.
	return os.Rename(staging, filepath.Join(dir, strings.TrimPrefix(filepath.Base(staging), ".")))
}

func captureHeap(dir, kind string) error {
	var stats struct {
		PID    int
		Time   time.Time
		Before runtime.MemStats
		After  runtime.MemStats
	}
	stats.PID = os.Getpid()
	stats.Time = time.Now().UTC()
	runtime.ReadMemStats(&stats.Before)
	switch kind {
	case "gc":
		runtime.GC()
	case "release":
		debug.FreeOSMemory()
	}
	runtime.ReadMemStats(&stats.After)
	if err := writeFile(dir, "heap.pprof", pprof.WriteHeapProfile); err != nil {
		return err
	}
	return writeFile(dir, "memstats.json", func(out io.Writer) error {
		return json.NewEncoder(out).Encode(stats)
	})
}

func writeFile(dir, name string, write func(io.Writer) error) error {
	out, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	return errors.Join(write(out), out.Close())
}
