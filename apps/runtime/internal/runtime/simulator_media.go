package runtime

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type simulatorRecording struct {
	owner, target, dir string
	device             string
	// folder and base place the video where Simulator saves its own,
	// under its file name, when target is empty; path is where the
	// video went once done.
	folder, base string
	path         string
	// helper is the native helper that converts and joins movies: empty
	// when the build has none. exports ends with the Runtime, which keeps
	// a video it had no time to convert as the movies simctl wrote.
	helper  string
	exports context.Context
	started chan struct{}
	// stop closes to end the recording; displays takes the screen it
	// turns to. recorded closes as simctl has written every movie, which
	// frees the device to record again; done once the video is converted,
	// if it is to be, and saved.
	stop       chan struct{}
	displays   chan string
	recorded   chan struct{}
	done       chan struct{}
	err        error
	finishOnce sync.Once
}

// simulatorSegment is one simctl movie of a recording. simctl records one
// display of a device at a time, so a foldable's recording takes a movie
// of each screen that faces the user in turn.
type simulatorSegment struct {
	cmd              *exec.Cmd
	path, display    string
	started, written chan struct{}
	err              error
	// startedAt is when simctl began recording, in Unix nanoseconds:
	// the time of the start of its movie.
	startedAt atomic.Int64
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
func saveSimulatorScreenshot(ctx context.Context, device, display, name string, byDefault bool, path string) (string, error) {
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
	args := append([]string{"io", device, "screenshot", "--type=png"}, simulatorDisplayArgs(display)...)
	if _, err := simctl(ctx, nil, append(args, staged)...); err != nil {
		return "", err
	}
	if chosen {
		return path, os.Rename(staged, path)
	}
	base := fmt.Sprintf("Simulator Screenshot - %s - %s", simulatorFileDevice(ctx, device, name), time.Now().Format(simulatorFileTime))
	return placeNewFile(staged, filepath.Dir(path), base, ".png")
}

// simulatorDisplayArgs chooses the screen simctl captures: a device of
// more than one display, as a foldable, needs one named.
func simulatorDisplayArgs(display string) []string {
	if display == "" {
		return nil
	}
	return []string{"--display=" + display}
}

// simulatorFileTime is how Simulator dates the files it names.
const simulatorFileTime = "2006-01-02 at 15.04.05"

// simulatorFileDevice is the device's name as Simulator puts it in a file
// name: name, else the device's own.
func simulatorFileDevice(ctx context.Context, device, name string) string {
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
	return strings.NewReplacer("/", "-", ":", "-").Replace(name)
}

// placeNewFile puts staged in folder as base and ext, numbered after base
// when a file of that name exists, without replacing one, and returns
// where it went.
func placeNewFile(staged, folder, base, ext string) (string, error) {
	for attempt := 1; attempt < 100; attempt++ {
		target := filepath.Join(folder, base+ext)
		if attempt > 1 {
			target = filepath.Join(folder, fmt.Sprintf("%s %d%s", base, attempt, ext))
		}
		// Neither a link nor an exclusive create replaces an existing
		// capture of the same second. Volumes without hard links, as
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
	return "", errors.New("Choose another location to save to")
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

// startRecording starts recording the device's screen into a video for
// input.Path, or with no path where Simulator saves its own recordings,
// under Simulator's file name for the device name in input.Value.
func (s *SimulatorService) startRecording(ctx context.Context, input c.SimulatorInput) error {
	var folder, base string
	if input.Path == "" {
		var err error
		if folder, err = simulatorScreenshotDirectory(ctx); err != nil {
			return err
		}
		// Simulator dates a recording by when it started.
		base = fmt.Sprintf("Simulator Screen Recording - %s - %s", simulatorFileDevice(ctx, input.Device, input.Value), time.Now().Format(simulatorFileTime))
	}
	recording, err := s.launchRecording(input, folder, base)
	if err != nil {
		return err
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-recording.started:
		return nil
	case <-recording.done:
		_, _ = s.stopRecording(input.Device, input.Owner)
		return recording.err
	case <-ctx.Done():
		_, _ = s.stopRecording(input.Device, input.Owner)
		return ctx.Err()
	case <-timer.C:
		_, _ = s.stopRecording(input.Device, input.Owner)
		return errors.New("The simulator did not start recording")
	}
}

func (s *SimulatorService) launchRecording(input c.SimulatorInput, folder, base string) (*simulatorRecording, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("Simulator service is closing")
	}
	if s.shuttingDown[input.Device] {
		return nil, errors.New("This simulator is shutting down")
	}
	if last := s.media[input.Device]; last != nil {
		select {
		case <-last.recorded:
			// It ended on its own, as simctl did: its owner collects it.
			s.retireRecording(input.Device, last)
		default:
			return nil, errors.New("This simulator is already recording")
		}
	}
	destination := input.Path
	if destination == "" {
		destination = filepath.Join(folder, "capture.mov")
	}
	ext := strings.ToLower(filepath.Ext(destination))
	if ext != ".mov" && ext != ".mp4" {
		return nil, errors.New("Choose a .mov or .mp4 file destination")
	}
	dir, err := simulatorDestination(destination, ext)
	if err != nil {
		return nil, err
	}
	// simctl writes a QuickTime movie whatever its file is named: only an
	// MP4 chosen by the user is converted.
	helper := simulatorPreviewHelper()
	if ext == ".mp4" && helper == "" {
		_ = os.RemoveAll(dir)
		return nil, errors.New("The native recording exporter is unavailable")
	}
	first, err := startSimulatorSegment(input.Device, input.Display, filepath.Join(dir, "capture-1.mov"))
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	if s.exports == nil {
		s.exports, s.cancelExports = context.WithCancel(context.Background())
	}
	recording := &simulatorRecording{owner: input.Owner, target: input.Path, device: input.Device, folder: folder, base: base, dir: dir, helper: helper, exports: s.exports,
		started: first.started, stop: make(chan struct{}), displays: make(chan string, 1), recorded: make(chan struct{}), done: make(chan struct{})}
	if s.media == nil {
		s.media = make(map[string]*simulatorRecording)
	}
	s.media[input.Device] = recording
	go func() {
		defer close(recording.done)
		defer func() { _ = os.RemoveAll(dir) }()
		segments, ended := recording.record(first)
		close(recording.recorded)
		recording.path, recording.err = recording.save(segments, ended, ext)
	}()
	return recording, nil
}

func startSimulatorSegment(device, display, path string) (*simulatorSegment, error) {
	g := &simulatorSegment{path: path, display: display, started: make(chan struct{}), written: make(chan struct{})}
	args := append([]string{"simctl", "io", device, "recordVideo", "--codec=h264"}, simulatorDisplayArgs(display)...)
	g.cmd = exec.Command("/usr/bin/xcrun", append(args, path)...)
	// Start detection reads simctl's English progress text.
	g.cmd.Env = append(os.Environ(), "LC_ALL=en_US.UTF-8")
	g.cmd.Stderr = &recordingProgress{output: os.Stderr, started: g.started, at: &g.startedAt}
	if err := g.cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		g.err = g.cmd.Wait()
		close(g.written)
	}()
	return g, nil
}

// end asks simctl to write the segment's movie and waits until it has.
func (g *simulatorSegment) end() {
	startTimer := time.NewTimer(3 * time.Second)
	defer startTimer.Stop()
	select {
	case <-g.written:
		return
	case <-g.started:
	case <-startTimer.C:
	}
	_ = g.cmd.Process.Signal(os.Interrupt)
	timer := time.NewTimer(18 * time.Second)
	defer timer.Stop()
	select {
	case <-g.written:
	case <-timer.C:
		_ = g.cmd.Process.Kill()
		<-g.written
		g.err = errors.New("Simulator recording did not finish")
	}
}

// record runs the recording from its first segment until it is stopped,
// or simctl ends on its own, and returns its segments in order and when it
// ended. A device records one display at a time: a turn to another ends
// the segment before the next starts.
func (r *simulatorRecording) record(g *simulatorSegment) ([]*simulatorSegment, time.Time) {
	segments := []*simulatorSegment{g}
	for {
		select {
		case <-g.written:
			return segments, time.Now()
		case <-r.stop:
			ended := time.Now()
			g.end()
			return segments, ended
		case display := <-r.displays:
			if display == g.display {
				continue
			}
			if r.helper == "" {
				log.Printf("Simulator recording stays on its display: the native helper that joins displays is unavailable")
				continue
			}
			g.end()
			next, err := startSimulatorSegment(r.device, display, filepath.Join(r.dir, fmt.Sprintf("capture-%d.mov", len(segments)+1)))
			if err != nil {
				log.Printf("Simulator recording could not follow display %s: %v", display, err)
				return segments, time.Now()
			}
			segments = append(segments, next)
			g = next
		}
	}
}

// save makes one video of ext from the segments' movies, joined when the
// recording turned between displays, and puts it where it belongs.
func (r *simulatorRecording) save(segments []*simulatorSegment, ended time.Time, ext string) (string, error) {
	var movies []string
	var pieces []simulatorPiece
	var size int64
	var failed error
	for i, g := range segments {
		// A display that showed nothing leaves an empty movie.
		info, err := os.Stat(g.path)
		if g.err != nil || err != nil || info.Size() == 0 {
			failed = cmp.Or(failed, g.err)
			continue
		}
		movies = append(movies, g.path)
		size += info.Size()
		// simctl writes a picture only as the screen changes, so a movie
		// ends at its last change: its piece lasts until the next display
		// took over, as the screen showed it all that time.
		piece := simulatorPiece{movie: g.path}
		if started := g.startedAt.Load(); started != 0 {
			until := ended
			if i+1 < len(segments) {
				if next := segments[i+1].startedAt.Load(); next != 0 {
					until = time.Unix(0, next)
				}
			}
			piece.length = max(0, until.Sub(time.Unix(0, started)))
		}
		pieces = append(pieces, piece)
	}
	if len(movies) == 0 {
		return "", cmp.Or(failed, errors.New("The simulator did not produce a video"))
	}
	video, videoExt := movies[0], ".mov"
	if len(movies) > 1 {
		args := []string{filepath.Join(r.dir, "joined"+ext)}
		for _, piece := range pieces {
			args = append(args, piece.movie, simulatorSeconds(piece.offset), simulatorSeconds(piece.length))
		}
		err := runSimulatorExport(r.exports, r.helper, size, "--join", args...)
		if err == nil {
			return r.place(args[0], ext)
		}
		// Each screen's movie is kept: the first where the video goes,
		// the rest numbered beside it.
		log.Printf("Simulator recording kept as separate movies: %v", err)
		return r.placeEach(movies)
	}
	if ext == ".mp4" {
		exported := filepath.Join(r.dir, "capture.mp4")
		if err := runSimulatorExport(r.exports, r.helper, size, "--export-mp4", video, exported); err != nil {
			// The movie stays: it is saved beside the MP4 chosen.
			log.Printf("Simulator recording kept as a movie: %v", err)
		} else {
			video, videoExt = exported, ".mp4"
		}
	}
	return r.place(video, videoExt)
}

// simulatorPiece is a part of a joined video: the movie of a display from
// offset, into it, for length.
type simulatorPiece struct {
	movie          string
	offset, length time.Duration
}

func simulatorSeconds(d time.Duration) string {
	return strconv.FormatFloat(d.Seconds(), 'f', 3, 64)
}

// placeEach keeps each movie: the first where the video goes, the rest
// numbered beside it.
func (r *simulatorRecording) placeEach(movies []string) (string, error) {
	path, err := r.place(movies[0], ".mov")
	folder, stem := r.folder, r.base
	if r.target != "" {
		folder, stem = filepath.Dir(r.target), strings.TrimSuffix(filepath.Base(r.target), filepath.Ext(r.target))
	}
	for _, movie := range movies[1:] {
		if _, placeErr := placeNewFile(movie, folder, stem, ".mov"); placeErr != nil {
			err = cmp.Or(err, placeErr)
		}
	}
	return path, err
}

// place puts the finished video, a file of ext, where it belongs: at the
// target chosen, beside it under its name when it could not be made what
// the target names, or where Simulator saves its own.
func (r *simulatorRecording) place(video, ext string) (string, error) {
	if r.target == "" {
		return placeNewFile(video, r.folder, r.base, ext)
	}
	if strings.EqualFold(filepath.Ext(r.target), ext) {
		if err := os.Rename(video, r.target); err != nil {
			return "", err
		}
		return r.target, nil
	}
	return placeNewFile(video, filepath.Dir(r.target), strings.TrimSuffix(filepath.Base(r.target), filepath.Ext(r.target)), ext)
}

// runSimulatorExport runs the helper's operation on movies of size
// bytes: an MP4 repackaged from a movie, or movies joined. The time it
// takes grows with the files, so it is given time to match, within a
// bound.
func runSimulatorExport(parent context.Context, helper string, size int64, operation string, args ...string) error {
	timeout := min(10*time.Second+time.Duration(size/(100<<20))*5*time.Second, simulatorExportLimit)
	if operation == "--join" {
		// Joining encodes the pictures again.
		timeout = min(2*timeout, simulatorExportLimit)
	}
	ctx, cancel := context.WithTimeout(cmp.Or(parent, context.Background()), timeout)
	defer cancel()
	if output, err := exec.CommandContext(ctx, helper, append([]string{operation}, args...)...).CombinedOutput(); err != nil {
		return fmt.Errorf("export simulator recording: %w: %s", err, output)
	}
	return nil
}

// simulatorExportLimit bounds converting or joining a recording.
const simulatorExportLimit = 5 * time.Minute

type recordingProgress struct {
	output  io.Writer
	started chan struct{}
	// at, when set, takes the time recording started.
	at   *atomic.Int64
	tail string
}

func (p *recordingProgress) Write(value []byte) (int, error) {
	if p.started != nil {
		text := p.tail + string(value)
		if strings.Contains(text, "Recording started") {
			if p.at != nil {
				p.at.Store(time.Now().UnixNano())
			}
			close(p.started)
			p.started = nil
		}
		p.tail = text[max(0, len(text)-64):]
	}
	return p.output.Write(value)
}

// stopRecording stops the owner's recording of the device and returns
// where its video went: empty when the owner was not recording it. A
// recording finished another way, as its device shut down, still gives
// its owner the video it saved, even once another owner records the device.
func (s *SimulatorService) stopRecording(device, owner string) (string, error) {
	key := simulatorRecordingKey(device, owner)
	s.mu.Lock()
	r := s.media[device]
	if r == nil || r.owner != owner {
		r = s.finished[key]
	}
	s.mu.Unlock()
	if r == nil {
		return "", nil
	}
	err := s.finishRecording(device, r)
	s.mu.Lock()
	if s.finished[key] == r {
		delete(s.finished, key)
	}
	s.mu.Unlock()
	return r.path, err
}

func simulatorRecordingKey(device, owner string) string {
	return device + "\x00" + owner
}

// finishRecording stops r and waits for its video.
func (s *SimulatorService) finishRecording(device string, r *simulatorRecording) error {
	s.endRecording(device, r)
	// Each segment's end and the export are bounded by their own time.
	<-r.done
	return r.err
}

// endRecording stops r and keeps it, under its owner, until the owner asks
// for its video. The device may record again, or shut down, as soon as
// simctl has written r's movies: converting or joining them can take
// minutes.
func (s *SimulatorService) endRecording(device string, r *simulatorRecording) {
	r.finishOnce.Do(func() { close(r.stop) })
	<-r.recorded
	s.mu.Lock()
	s.retireRecording(device, r)
	s.mu.Unlock()
}

// retireRecording moves r, which has stopped recording the device, to
// its owner's finished recordings. The caller holds s.mu.
func (s *SimulatorService) retireRecording(device string, r *simulatorRecording) {
	if s.media[device] != r {
		return
	}
	delete(s.media, device)
	if s.finished == nil {
		s.finished = make(map[string]*simulatorRecording)
	}
	s.finished[simulatorRecordingKey(device, r.owner)] = r
}

// moveRecording turns the owner's recording of the device to display, the
// screen of a foldable that now faces the user. A recording not the
// owner's, or already ending, stays as it is.
func (s *SimulatorService) moveRecording(device, owner, display string) error {
	if display == "" {
		return errors.New("Choose a display to record")
	}
	s.mu.Lock()
	r := s.media[device]
	s.mu.Unlock()
	if r == nil || r.owner != owner {
		return nil
	}
	// Only the latest display counts.
	select {
	case <-r.displays:
	default:
	}
	select {
	case r.displays <- display:
	default:
	}
	return nil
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
	recordings := slices.Collect(maps.Values(s.media))
	finished := slices.Collect(maps.Values(s.finished))
	s.media = nil
	cancelExports := s.cancelExports
	s.mu.Unlock()
	// The desktop waited for the videos it wanted converted: the rest
	// are kept as the movies simctl wrote.
	if cancelExports != nil {
		cancelExports()
	}
	if preview != nil {
		preview.cancel()
		<-preview.done
	}
	for _, recording := range recordings {
		recording.finishOnce.Do(func() { close(recording.stop) })
	}
	// Every video is saved before the Runtime exits.
	for _, recording := range append(recordings, finished...) {
		<-recording.done
		if recording.err != nil {
			fmt.Fprintln(os.Stderr, recording.err)
		}
	}
}
