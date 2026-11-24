package runtime

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/processes"
)

// A server kept between turns, unlike a CLI on a pipe, does not end when the
// Runtime does. Each one is recorded while it runs, so a Runtime that starts
// after a crash ends the servers the previous one left behind.

// keptServerDir is where the notes live; tests point it elsewhere.
var keptServerDir = func() string {
	root, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(root, "Hearth", "kept-servers")
}

// recordKeptServer notes a server this Runtime started, with its start time.
func recordKeptServer(pid int) {
	dir := keptServerDir()
	start, _ := processes.StartMicros(pid)
	if dir == "" || start == 0 || os.MkdirAll(dir, 0o700) != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, strconv.Itoa(pid)), []byte(strconv.FormatInt(start, 10)), 0o600)
}

// forgetKeptServer drops the note of a server this Runtime closed.
func forgetKeptServer(pid int) {
	if dir := keptServerDir(); dir != "" {
		_ = os.Remove(filepath.Join(dir, strconv.Itoa(pid)))
	}
}

// ReapKeptServers ends servers a previous Runtime left behind: still running
// with the recorded start time, so a reused PID is never touched, and adopted
// by init, so a server another running Runtime keeps is left alone.
func ReapKeptServers() {
	dir := keptServerDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 1 {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		raw, _ := os.ReadFile(path)
		recorded, _ := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
		start, parent := processes.StartMicros(pid)
		switch {
		case start == 0 || start != recorded:
			_ = os.Remove(path) // Gone, or the PID now names another process.
		case parent == 1:
			if terminateProcess(pid) == nil {
				_ = os.Remove(path)
			}
		}
	}
}
