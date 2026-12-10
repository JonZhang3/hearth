package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Screenshots and recordings saved where Simulator saves its own take
// Simulator's file name, dated to the second: a capture named as one
// already there must be saved beside it, never over it.
func TestSimulatorCapturesNeverReplaceSavedFiles(t *testing.T) {
	folder := t.TempDir()
	base := "Simulator Screen Recording - iPhone 17 - 2026-12-10 at 11.28.27"
	existing := filepath.Join(folder, base+".mp4")
	if err := os.WriteFile(existing, []byte("earlier"), 0o644); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(t.TempDir(), "capture.mp4")
	if err := os.WriteFile(staged, []byte("later"), 0o644); err != nil {
		t.Fatal(err)
	}
	path, err := placeNewFile(staged, folder, base, ".mp4")
	if err != nil {
		t.Fatal(err)
	}
	if path == existing {
		t.Fatalf("the new capture took the name of the saved one: %s", path)
	}
	for file, want := range map[string]string{existing: "earlier", path: "later"} {
		if data, err := os.ReadFile(file); err != nil || string(data) != want {
			t.Fatalf("%s holds %q, %v; want %q", file, data, err, want)
		}
	}
}

// A recording the user chose to save as MP4 that could not be converted
// is saved as the movie Simulator recorded, beside the file chosen, rather
// than lost.
func TestSimulatorRecordingKeepsMovieWhenMP4ConversionFails(t *testing.T) {
	folder := t.TempDir()
	movie := filepath.Join(t.TempDir(), "capture.mov")
	if err := os.WriteFile(movie, []byte("movie"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := &simulatorRecording{target: filepath.Join(folder, "Checkout flow.mp4")}
	path, err := r.place(movie, ".mov")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(folder, "Checkout flow.mov"); path != want {
		t.Fatalf("saved at %s, want %s", path, want)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "movie" {
		t.Fatalf("saved movie holds %q, %v", data, err)
	}
}

// A foldable's recording that turned between its screens, whose movies
// could not be joined, keeps every screen's movie rather than one.
func TestSimulatorRecordingKeepsEachDisplayWhenJoiningFails(t *testing.T) {
	folder, dir, start := t.TempDir(), t.TempDir(), time.Now()
	var segments []*simulatorSegment
	for i, name := range []string{"cover", "inner"} {
		path := filepath.Join(dir, name+".mov")
		if err := os.WriteFile(path, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		g := &simulatorSegment{path: path, display: name}
		g.startedAt.Store(start.Add(time.Duration(i) * time.Second).UnixNano())
		segments = append(segments, g)
	}
	r := &simulatorRecording{target: filepath.Join(folder, "Unfold.mov"), dir: dir, helper: "/usr/bin/false"}
	path, err := r.save(segments, start.Add(2*time.Second), ".mov")
	if err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{path: "cover", filepath.Join(folder, "Unfold 2.mov"): "inner"} {
		if data, err := os.ReadFile(file); err != nil || string(data) != want {
			t.Fatalf("%s holds %q, %v; want %q", file, data, err, want)
		}
	}
}

// A user who quits without waiting for a recording to be joined keeps
// what was recorded: the Runtime ends the join and keeps each screen's
// movie, in time for its exit.
func TestSimulatorRecordingQuitDuringJoinKeepsEachDisplay(t *testing.T) {
	folder, dir, start := t.TempDir(), t.TempDir(), time.Now()
	helper := filepath.Join(t.TempDir(), "slow-helper")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var segments []*simulatorSegment
	for i, name := range []string{"cover", "inner"} {
		path := filepath.Join(dir, name+".mov")
		if err := os.WriteFile(path, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		g := &simulatorSegment{path: path, display: name}
		g.startedAt.Store(start.Add(time.Duration(i) * time.Second).UnixNano())
		segments = append(segments, g)
	}
	exports, quit := context.WithCancel(context.Background())
	r := &simulatorRecording{target: filepath.Join(folder, "Unfold.mov"), dir: dir, helper: helper, exports: exports}
	time.AfterFunc(200*time.Millisecond, quit)
	began := time.Now()
	path, err := r.save(segments, start.Add(2*time.Second), ".mov")
	if err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(began); waited > 3*time.Second {
		t.Fatalf("saving took %v after the quit", waited)
	}
	for file, want := range map[string]string{path: "cover", filepath.Join(folder, "Unfold 2.mov"): "inner"} {
		if data, err := os.ReadFile(file); err != nil || string(data) != want {
			t.Fatalf("%s holds %q, %v; want %q", file, data, err, want)
		}
	}
}

func TestSimulatorPreviewBackpressureDoesNotBlockDeviceControl(t *testing.T) {
	var output bytes.Buffer
	frame := func(types ...byte) []byte {
		data := binary.LittleEndian.AppendUint32(nil, 0)
		for _, kind := range types {
			data = append(data, 0, 0, 0, 1, kind, 0xff)
		}
		return data
	}
	for _, data := range [][]byte{frame(7, 8, 5), frame(1), frame(1)} {
		if err := writeSimulatorFrame(&output, 3, data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeSimulatorFrame(&output, 1, []byte(`{"requestId":"release"}`)); err != nil {
		t.Fatal(err)
	}
	touch := make(chan []byte, 1)
	if err := writeSimulatorFrame(&output, 7, []byte(`{"gesture":"drag","status":"partial","written":1}`)); err != nil {
		t.Fatal(err)
	}
	reply := make(chan simulatorHelperResult, 1)
	h := &simulatorHelper{
		output: bufio.NewReader(&output), done: make(chan struct{}),
		replies: map[string]chan simulatorHelperResult{"release": reply}, touches: touch,
	}
	video := make(chan []byte, 1)
	// The presentation side stops draining frames during a layout change.
	// Device control must still receive the acknowledgement for releasing touch.
	h.read(video)
	select {
	case result := <-reply:
		if result.ID != "release" {
			t.Fatalf("received unexpected control response %q", result.ID)
		}
	default:
		t.Fatal("a full video queue prevented release of the touch")
	}
	select {
	case result := <-touch:
		if !bytes.Contains(result, []byte(`"status":"partial"`)) {
			t.Fatalf("received unexpected touch result %s", result)
		}
	default:
		t.Fatal("a full video queue hid the partial touch delivery")
	}
	if !simulatorRecoveryFrame(frame(7, 8, 5)) || simulatorRecoveryFrame(frame(7, 5)) {
		t.Fatal("video would resume without a complete decoder configuration")
	}
}
