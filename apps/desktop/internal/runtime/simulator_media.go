package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type simulatorRecording struct {
	owner, target, dir string
	cmd                *exec.Cmd
	started            chan struct{}
	done               chan struct{}
	err                error
	finishOnce         sync.Once
	finishErr          error
}

func simulatorDestination(path, ext string) (string, error) {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ext) {
		return "", fmt.Errorf("Choose an absolute %s file destination", ext)
	}
	return os.MkdirTemp(filepath.Dir(path), ".hearth-capture-")
}

// saveSimulatorScreenshot writes the device's screen as a PNG at path and
// returns where it went. With byDefault it saves where Simulator saves its
// own screenshots instead, under Simulator's file name for the device
// name, without replacing a file.
func saveSimulatorScreenshot(ctx context.Context, device, name string, byDefault bool, path string) (string, error) {
	chosen := !byDefault
	if byDefault {
		folder, err := simulatorScreenshotDirectory(ctx)
		if err != nil {
			return "", err
		}
		path = filepath.Join(folder, "capture.png")
	}
	dir, err := simulatorDestination(path, ".png")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	staged := filepath.Join(dir, "capture.png")
	if _, err := simctl(ctx, nil, "io", device, "screenshot", "--type=png", staged); err != nil {
		return "", err
	}
	if chosen {
		return path, os.Rename(staged, path)
	}
	if name == "" {
		name = "Simulator"
		if devices, err := readSimulatorDevices(ctx, false); err == nil {
			for _, item := range devices {
				if item.ID == device {
					name = item.Name
					break
				}
			}
		}
	}
	base := fmt.Sprintf("Simulator Screenshot - %s - %s", strings.NewReplacer("/", "-", ":", "-").Replace(name), time.Now().Format("2006-01-02 at 15.04.05"))
	for attempt := 1; attempt < 100; attempt++ {
		target := filepath.Join(filepath.Dir(path), base+".png")
		if attempt > 1 {
			target = filepath.Join(filepath.Dir(path), fmt.Sprintf("%s %d.png", base, attempt))
		}
		// Neither a link nor an exclusive create replaces an existing
		// screenshot of the same second. Volumes without hard links, as
		// exFAT and SMB shares, take a copy.
		err := os.Link(staged, target)
		if err != nil && !errors.Is(err, os.ErrExist) {
			err = copyNewFile(staged, target)
		}
		if err == nil {
			return target, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("Choose another screenshot location")
}

// copyNewFile copies from to a file at to that must not exist yet.
func copyNewFile(from, to string) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	dst, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err = io.Copy(dst, src); err == nil {
		err = dst.Close()
	} else {
		_ = dst.Close()
	}
	if err != nil {
		_ = os.Remove(to)
	}
	return err
}

// simulatorScreenshotDirectory is the folder Simulator saves screenshots to:
// the location chosen in Simulator, else the Desktop.
func simulatorScreenshotDirectory(ctx context.Context) (string, error) {
	home, homeErr := os.UserHomeDir()
	if runtime.GOOS == "darwin" {
		read, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(read, "defaults", "read", "com.apple.iphonesimulator", "ScreenShotSaveLocation").Output()
		location := strings.TrimSpace(string(out))
		if rest, ok := strings.CutPrefix(location, "~"); ok && homeErr == nil {
			location = home + rest
		}
		if err == nil && filepath.IsAbs(location) {
			if info, err := os.Stat(location); err == nil && info.IsDir() {
				return location, nil
			}
		}
	}
	if homeErr != nil || !filepath.IsAbs(home) {
		return "", errors.New("Could not find the Desktop folder to save the screenshot in")
	}
	return filepath.Join(home, "Desktop"), nil
}

func (s *SimulatorService) startRecording(ctx context.Context, input c.SimulatorInput) error {
	recording, err := s.launchRecording(input)
	if err != nil {
		return err
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-recording.started:
		return nil
	case <-recording.done:
		_ = s.stopRecording(input.Device, input.Owner)
		return recording.err
	case <-ctx.Done():
		_ = s.stopRecording(input.Device, input.Owner)
		return ctx.Err()
	case <-timer.C:
		_ = s.stopRecording(input.Device, input.Owner)
		return errors.New("The simulator did not start recording")
	}
}

func (s *SimulatorService) launchRecording(input c.SimulatorInput) (*simulatorRecording, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("Simulator service is closing")
	}
	if s.shuttingDown[input.Device] {
		return nil, errors.New("This simulator is shutting down")
	}
	if s.media[input.Device] != nil {
		return nil, errors.New("This simulator is already recording")
	}
	dir, err := simulatorDestination(input.Path, ".mp4")
	if err != nil {
		return nil, err
	}
	helper := simulatorPreviewHelper()
	if helper == "" {
		_ = os.RemoveAll(dir)
		return nil, errors.New("The native recording exporter is unavailable")
	}
	recording := &simulatorRecording{owner: input.Owner, target: input.Path, dir: dir, started: make(chan struct{}), done: make(chan struct{})}
	staged := filepath.Join(dir, "capture.mov")
	recording.cmd = exec.Command("/usr/bin/xcrun", "simctl", "io", input.Device, "recordVideo", "--codec=h264", staged)
	// Start detection reads simctl's English progress text.
	recording.cmd.Env = append(os.Environ(), "LC_ALL=en_US.UTF-8")
	recording.cmd.Stderr = &recordingProgress{output: os.Stderr, started: recording.started}
	if err := recording.cmd.Start(); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	if s.media == nil {
		s.media = make(map[string]*simulatorRecording)
	}
	s.media[input.Device] = recording
	go func() {
		defer close(recording.done)
		defer func() { _ = os.RemoveAll(dir) }()
		if err := recording.cmd.Wait(); err != nil {
			recording.err = err
			return
		}
		if info, err := os.Stat(staged); err != nil || info.Size() == 0 {
			recording.err = errors.New("The simulator did not produce a video")
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		exported := filepath.Join(dir, "capture.mp4")
		export := exec.CommandContext(ctx, helper, "--export-mp4", staged, exported)
		if output, err := export.CombinedOutput(); err != nil {
			recording.err = fmt.Errorf("export simulator recording: %w: %s", err, output)
			return
		}
		recording.err = os.Rename(exported, input.Path)
	}()
	return recording, nil
}

type recordingProgress struct {
	output  io.Writer
	started chan struct{}
	tail    string
}

func (p *recordingProgress) Write(value []byte) (int, error) {
	if p.started != nil {
		text := p.tail + string(value)
		if strings.Contains(text, "Recording started") {
			close(p.started)
			p.started = nil
		}
		p.tail = text[max(0, len(text)-64):]
	}
	return p.output.Write(value)
}

func (s *SimulatorService) stopRecording(device, owner string) error {
	s.mu.Lock()
	r := s.media[device]
	if r == nil || r.owner != owner {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	return s.finishRecording(device, r)
}

func (s *SimulatorService) finishRecording(device string, r *simulatorRecording) error {
	err := r.finish()
	s.mu.Lock()
	if s.media[device] == r {
		delete(s.media, device)
	}
	s.mu.Unlock()
	return err
}

func (r *simulatorRecording) finish() error {
	r.finishOnce.Do(func() { r.finishErr = r.interruptAndWait() })
	return r.finishErr
}

func (r *simulatorRecording) interruptAndWait() error {
	startTimer := time.NewTimer(3 * time.Second)
	defer startTimer.Stop()
	select {
	case <-r.done:
		return r.err
	case <-r.started:
	case <-startTimer.C:
	}
	_ = r.cmd.Process.Signal(os.Interrupt)
	timer := time.NewTimer(18 * time.Second)
	defer timer.Stop()
	select {
	case <-r.done:
		return r.err
	case <-timer.C:
		_ = r.cmd.Process.Kill()
		<-r.done
		return errors.New("Simulator recording did not finish")
	}
}

func importSimulatorFile(ctx context.Context, input c.SimulatorInput) error {
	if !filepath.IsAbs(input.Path) {
		return errors.New("Select a local file to import")
	}
	source, err := os.Open(input.Path)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	info, err := source.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("Select a regular file to import")
	}
	switch strings.ToLower(filepath.Ext(input.Path)) {
	case ".png", ".jpg", ".jpeg", ".heic", ".heif", ".gif", ".tiff", ".mov", ".mp4", ".m4v":
		_, err := simctl(ctx, nil, "addmedia", input.Device, input.Path)
		return err
	}
	const bundleID = "com.hearth.simulator-imports"
	query := []string{"get_app_container", input.Device, bundleID, "data"}
	result, err := simctl(ctx, nil, query...)
	if err != nil {
		bundle := simulatorAsset("Hearth Imports.app", "HEARTH_SIMULATOR_IMPORTS")
		if bundle == "" {
			return errors.New("The Hearth Imports companion is missing from this build")
		}
		if _, err := simctl(ctx, nil, "install", input.Device, bundle); err != nil {
			return err
		}
		result, err = simctl(ctx, nil, query...)
		if err != nil {
			return err
		}
	}
	container := strings.TrimSpace(string(result))
	if !filepath.IsAbs(container) {
		return errors.New("The simulator did not return a valid app container")
	}
	dir := filepath.Join(container, "Documents")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	staged, err := os.CreateTemp(dir, ".hearth-import-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(staged.Name()) }()
	_, copyErr := io.Copy(staged, source)
	if err := errors.Join(copyErr, staged.Close()); err != nil {
		return err
	}
	name := filepath.Base(input.Path)
	ext := filepath.Ext(name)
	for index := 1; ; index++ {
		err := os.Link(staged.Name(), filepath.Join(dir, name))
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		name = fmt.Sprintf("%s %d%s", strings.TrimSuffix(filepath.Base(input.Path), ext), index+1, ext)
	}
}

// Close stops Hearth-owned processes, leaving the simulator devices running.
func (s *SimulatorService) Close() {
	if runtime.GOOS != "darwin" {
		return
	}
	s.mu.Lock()
	s.closed = true
	preview := s.preview
	recordings := s.media
	s.media = nil
	s.mu.Unlock()
	if preview != nil {
		preview.cancel()
		<-preview.done
	}
	for _, recording := range recordings {
		if err := recording.finish(); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
}
