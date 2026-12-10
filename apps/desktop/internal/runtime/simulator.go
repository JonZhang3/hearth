package runtime

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// SimulatorService owns the local toolchain, preview helper and recording processes.
type SimulatorService struct {
	previewStart    sync.Mutex
	deviceLifecycle sync.Mutex
	bootedByHearth  map[string]bool
	mu              sync.Mutex
	media           map[string]*simulatorRecording
	// finished keeps each owner's last recording of a device finished,
	// for the owner. exports bounds converting their videos by the
	// Runtime's life.
	finished      map[string]*simulatorRecording
	exports       context.Context
	cancelExports context.CancelFunc
	shuttingDown  map[string]bool
	preview       *simulatorPreview
	closed        bool
}

// simulatorDisplayID is a display's unique ID, or none.
var simulatorDisplayID = regexp.MustCompile(`^[A-Za-z0-9-]{0,64}$`)

func (s *SimulatorService) Handle(ctx context.Context, req c.Request) (any, error) {
	if goruntime.GOOS != "darwin" {
		return nil, errors.New("iOS Simulator requires macOS")
	}
	var input c.SimulatorInput
	if err := json.Unmarshal(req.Params, &input); err != nil {
		return nil, err
	}
	if !simulatorDisplayID.MatchString(input.Display) {
		return nil, errors.New("Invalid iOS Simulator display")
	}
	if req.Method == "simulator.list" {
		return listSimulatorDevices(ctx)
	}
	if req.Method == "simulator.environment" {
		return checkSimulatorEnvironment(ctx)
	}
	if req.Method == "simulator.hasOwnedDevices" {
		s.deviceLifecycle.Lock()
		defer s.deviceLifecycle.Unlock()
		return len(s.bootedByHearth) != 0, nil
	}
	if req.Method == "simulator.shutdownOwned" {
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		return c.SimulatorResult{}, s.shutdownOwnedDevices(ctx)
	}
	if _, err := uuid.Parse(input.Device); err != nil || len(input.Device) != 36 {
		return nil, errors.New("Invalid iOS Simulator device identifier")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	switch req.Method {
	case "simulator.boot":
		s.deviceLifecycle.Lock()
		defer s.deviceLifecycle.Unlock()
		settle := time.Now().Add(30 * time.Second)
		for {
			devices, err := readSimulatorDevices(ctx, true)
			if err != nil {
				return nil, err
			}
			index := slices.IndexFunc(devices, func(device c.SimulatorDevice) bool { return device.ID == input.Device })
			if index < 0 {
				return nil, errors.New("The iOS Simulator device is unavailable")
			}
			switch devices[index].State {
			case "Booted":
				return c.SimulatorResult{}, nil
			case "Shutdown":
				if _, err := simctl(ctx, nil, "boot", input.Device); err != nil {
					return nil, err
				}
				if s.bootedByHearth == nil {
					s.bootedByHearth = make(map[string]bool)
				}
				s.bootedByHearth[input.Device] = true
				continue
			case "Booting", "Shutting Down":
			default:
				return nil, fmt.Errorf("The iOS Simulator device cannot boot while it is %s", devices[index].State)
			}
			// Wait here for Booting to finish, or for a device that is still
			// stopping to reach Shutdown, so the desktop needs one answer.
			if time.Now().After(settle) {
				return nil, fmt.Errorf("The iOS Simulator device is still %s", devices[index].State)
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
		}
	case "simulator.shutdownDevice":
		s.deviceLifecycle.Lock()
		defer s.deviceLifecycle.Unlock()
		err := s.shutdownDevice(ctx, input.Device)
		if err == nil {
			delete(s.bootedByHearth, input.Device)
		}
		return c.SimulatorResult{}, err
	case "simulator.preview":
		return s.startPreview(ctx, input)
	case "simulator.input":
		return s.sendInput(ctx, input)
	case "simulator.appearance":
		args := []string{"ui", input.Device, "appearance"}
		if input.Value == "toggle" {
			current, err := simctl(ctx, nil, args...)
			if err != nil {
				return nil, err
			}
			switch strings.TrimSpace(string(current)) {
			case "dark":
				input.Value = "light"
			case "light":
				input.Value = "dark"
			default:
				return nil, errors.New("The simulator did not report its appearance")
			}
		}
		if input.Value != "" {
			if !slices.Contains([]string{"light", "dark"}, input.Value) {
				return nil, errors.New("Invalid simulator appearance")
			}
			if _, err := simctl(ctx, nil, append(slices.Clone(args), input.Value)...); err != nil {
				return nil, err
			}
		}
		result, err := simctl(ctx, nil, args...)
		return c.SimulatorResult{Value: strings.TrimSpace(string(result))}, err
	case "simulator.clipboard":
		if input.Action == "read" {
			value, err := simctl(ctx, nil, "pbpaste", input.Device)
			return c.SimulatorResult{Value: string(value)}, err
		}
		if len(input.Value) > 1<<20 {
			return nil, errors.New("Invalid clipboard operation")
		}
		if input.Action == "copyText" || input.Action == "write" {
			return c.SimulatorResult{}, copySimulatorText(ctx, input.Device, input.Value)
		}
		return nil, errors.New("Invalid clipboard operation")
	case "simulator.screenshot":
		if input.Action != "default" && input.Path == "" {
			return nil, errors.New("Choose where to save the screenshot")
		}
		path, err := saveSimulatorScreenshot(ctx, input.Device, input.Display, input.Value, input.Action == "default", input.Path)
		return c.SimulatorResult{Value: path}, err
	case "simulator.record":
		if input.Action == "stop" {
			path, err := s.stopRecording(input.Device, input.Owner)
			return c.SimulatorResult{Value: path}, err
		}
		if input.Action == "display" {
			return c.SimulatorResult{}, s.moveRecording(input.Device, input.Owner, input.Display)
		}
		if input.Action != "start" {
			return nil, errors.New("Invalid recording operation")
		}
		return c.SimulatorResult{}, s.startRecording(ctx, input)
	case "simulator.import":
		return c.SimulatorResult{}, importSimulatorFile(ctx, input)
	default:
		return nil, errors.New("Unknown iOS Simulator operation")
	}
}

func (s *SimulatorService) shutdownDevice(ctx context.Context, id string) error {
	devices, err := readSimulatorDevices(ctx, false)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(devices, func(device c.SimulatorDevice) bool { return device.ID == id })
	if index < 0 {
		return errors.New("The iOS Simulator device is unavailable")
	}
	s.mu.Lock()
	if s.shuttingDown[id] {
		s.mu.Unlock()
		return errors.New("This simulator is already shutting down")
	}
	if s.shuttingDown == nil {
		s.shuttingDown = make(map[string]bool)
	}
	s.shuttingDown[id] = true
	recording := s.media[id]
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.shuttingDown, id)
		s.mu.Unlock()
	}()
	if recording != nil {
		// Its owner's stop collects the video, and reports one that could
		// not be saved: the device shuts down as soon as simctl wrote it.
		s.endRecording(id, recording)
	}
	if devices[index].State == "Shutdown" {
		return nil
	}
	_, err = simctl(ctx, nil, "shutdown", id)
	return err
}

func simulatorNeedsShutdown(device c.SimulatorDevice) bool {
	return device.State == "Booted" || device.State == "Booting"
}

// Only devices successfully booted by this Runtime are eligible for quit cleanup.
func (s *SimulatorService) shutdownOwnedDevices(ctx context.Context) error {
	s.deviceLifecycle.Lock()
	defer s.deviceLifecycle.Unlock()
	if len(s.bootedByHearth) == 0 {
		return nil
	}
	devices, err := readSimulatorDevices(ctx, false)
	if err != nil {
		return err
	}
	var work sync.WaitGroup
	failures := make([]error, len(devices))
	for i, device := range devices {
		if !s.bootedByHearth[device.ID] || !simulatorNeedsShutdown(device) {
			continue
		}
		work.Go(func() {
			if _, err := simctl(ctx, nil, "shutdown", device.ID); err != nil {
				failures[i] = fmt.Errorf("%s (%s): %w", device.Name, device.ID, err)
			}
		})
	}
	work.Wait()
	failed := errors.Join(failures...)
	if failed == nil || ctx.Err() != nil {
		return failed
	}
	// A boot can fail or another client can stop the device after enumeration.
	current, err := readSimulatorDevices(ctx, false)
	if err != nil {
		return errors.Join(failed, err)
	}
	var remaining error
	for i, failure := range failures {
		if failure != nil && slices.ContainsFunc(current, func(device c.SimulatorDevice) bool {
			return device.ID == devices[i].ID && device.State != "Shutdown"
		}) {
			remaining = errors.Join(remaining, failure)
		}
	}
	return remaining
}

func listSimulatorDevices(ctx context.Context) (c.SimulatorResult, error) {
	devices, err := readSimulatorDevices(ctx, true)
	if err != nil {
		return c.SimulatorResult{}, err
	}
	// Profile resources are optional. Listing devices still works on older toolchains.
	profiles := simulatorDeviceProfiles(ctx)
	for i := range devices {
		devices[i].Profile = profiles[devices[i].TypeID]
	}
	return c.SimulatorResult{Devices: devices, Helper: simulatorPreviewHelper() != ""}, nil
}

func checkSimulatorEnvironment(ctx context.Context) (c.SimulatorResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	result, err := listSimulatorDevices(ctx)
	environment := &c.SimulatorEnvironment{Status: c.SimulatorEnvironmentReady}
	result.Environment = environment
	if err == nil && len(result.Devices) != 0 {
		return result, nil
	}

	environment.Status = c.SimulatorEnvironmentCheckFailed
	if err != nil {
		// Distinguish an unavailable toolchain from a device query that failed.
		_, lookupErr := exec.CommandContext(ctx, "/usr/bin/xcrun", "--find", "simctl").Output()
		var exitErr *exec.ExitError
		if ctx.Err() == nil && errors.As(lookupErr, &exitErr) {
			environment.Status = c.SimulatorEnvironmentUnavailable
		}
	} else if installed, runtimeErr := availableIOSRuntime(ctx); runtimeErr == nil {
		environment.Status = c.SimulatorEnvironmentNoRuntime
		if installed {
			environment.Status = c.SimulatorEnvironmentNoDevices
		}
	}
	if active, err := exec.CommandContext(ctx, "/usr/bin/xcode-select", "-p").Output(); err == nil {
		developer := filepath.Clean(strings.TrimSpace(string(active)))
		environment.XcodePath = simulatorApplication(filepath.Dir(filepath.Dir(developer)))
		environment.SimulatorPath = simulatorApplication(filepath.Join(developer, "Applications", "Simulator.app"))
	}
	return result, nil
}

func availableIOSRuntime(ctx context.Context) (bool, error) {
	raw, err := simctl(ctx, nil, "list", "runtimes", "--json")
	if err != nil {
		return false, err
	}
	var list struct {
		Runtimes []struct {
			Identifier  string
			IsAvailable bool
		}
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return false, err
	}
	for _, runtime := range list.Runtimes {
		if runtime.IsAvailable && strings.HasPrefix(runtime.Identifier, "com.apple.CoreSimulator.SimRuntime.iOS-") {
			return true, nil
		}
	}
	return false, nil
}

func simulatorApplication(path string) string {
	if filepath.IsAbs(path) && filepath.Ext(path) == ".app" {
		if _, err := os.Stat(filepath.Join(path, "Contents", "Info.plist")); err == nil {
			return path
		}
	}
	return ""
}

// simulatorProfileTTL bounds how long device type bundles are reused. They
// change only when Xcode or its runtimes change, and the device list is
// polled while a view offers devices.
const simulatorProfileTTL = 5 * time.Minute

var simulatorProfileCache struct {
	sync.Mutex
	paths map[string]string
	at    time.Time
}

func simulatorDeviceProfiles(ctx context.Context) map[string]string {
	cache := &simulatorProfileCache
	cache.Lock()
	defer cache.Unlock()
	if cache.paths != nil && time.Since(cache.at) < simulatorProfileTTL {
		return cache.paths
	}
	if paths := readSimulatorDeviceProfiles(ctx); paths != nil {
		cache.paths, cache.at = paths, time.Now()
		return paths
	}
	return cache.paths
}

func readSimulatorDeviceProfiles(ctx context.Context) map[string]string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	raw, err := simctl(ctx, nil, "list", "devicetypes", "--json")
	if err != nil {
		return nil
	}
	var result struct {
		DeviceTypes []struct{ Identifier, BundlePath string }
	}
	if json.Unmarshal(raw, &result) != nil {
		return nil
	}
	paths := make(map[string]string, len(result.DeviceTypes))
	for _, device := range result.DeviceTypes {
		if filepath.IsAbs(device.BundlePath) && filepath.Ext(device.BundlePath) == ".simdevicetype" {
			paths[device.Identifier] = device.BundlePath
		}
	}
	return paths
}

func readSimulatorDevices(ctx context.Context, availableOnly bool) ([]c.SimulatorDevice, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	args := []string{"list", "devices", "--json"}
	if availableOnly {
		args = append(args, "available")
	}
	result, err := simctl(ctx, nil, args...)
	if err != nil {
		return nil, err
	}
	var list struct {
		Devices map[string][]struct {
			UDID                 string
			Name                 string
			State                string
			IsAvailable          bool
			DeviceTypeIdentifier string
			LastUsedAt           string
			// Xcode releases before lastUsedAt reported lastBootedAt.
			LastBootedAt string
		}
	}
	if err := json.Unmarshal(result, &list); err != nil {
		return nil, err
	}
	devices := make([]c.SimulatorDevice, 0)
	for runtime, entries := range list.Devices {
		rawVersion, ok := strings.CutPrefix(runtime, "com.apple.CoreSimulator.SimRuntime.iOS-")
		if !ok {
			continue
		}
		parts := strings.Split(rawVersion, "-")
		// Device-specific runtime IDs append a model after the numeric version.
		for index, part := range parts {
			if part == "" || strings.Trim(part, "0123456789") != "" {
				parts = parts[:index]
				break
			}
		}
		version := strings.Join(parts, ".")
		for _, entry := range entries {
			if _, err := uuid.Parse(entry.UDID); err == nil && (!availableOnly || entry.IsAvailable) {
				devices = append(devices, c.SimulatorDevice{ID: entry.UDID, Name: entry.Name, OSVersion: version, State: entry.State, TypeID: entry.DeviceTypeIdentifier, LastUsedAt: cmp.Or(entry.LastUsedAt, entry.LastBootedAt)})
			}
		}
	}
	slices.SortFunc(devices, func(a, b c.SimulatorDevice) int {
		if a.Name != b.Name {
			return strings.Compare(a.Name, b.Name)
		}
		if a.OSVersion != b.OSVersion {
			return strings.Compare(a.OSVersion, b.OSVersion)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return devices, nil
}

func simctl(ctx context.Context, stdin io.Reader, args ...string) ([]byte, error) {
	return simulatorXcodeCommand(ctx, stdin, "simctl", args...)
}

// On newer runtimes simctl pbcopy can report success without changing the device pasteboard.
// Read back the result so a failed write cannot be acknowledged as a successful copy or sync.
func copySimulatorText(ctx context.Context, device, text string) error {
	if _, err := simctl(ctx, strings.NewReader(text), "pbcopy", device); err == nil {
		if read, err := simctl(ctx, nil, "pbpaste", device); err == nil && string(read) == text {
			return nil
		}
	}
	args := []string{"--device", device, "--quiet", "--timeout", "5"}
	if _, err := simulatorXcodeCommand(ctx, strings.NewReader(text), "devicectl", append([]string{"device", "pasteboard", "copy"}, args...)...); err != nil {
		return err
	}
	read, err := simulatorXcodeCommand(ctx, nil, "devicectl", append([]string{"device", "pasteboard", "paste"}, args...)...)
	if err != nil {
		return err
	}
	if string(read) != text {
		return errors.New("The simulator clipboard did not receive the complete text")
	}
	return nil
}

func simulatorXcodeCommand(ctx context.Context, stdin io.Reader, tool string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/xcrun", append([]string{tool}, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=en_US.UTF-8")
	cmd.Stdin = stdin
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%s %s: %w: %s", tool, args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// Keep this minimum aligned with the native helper deployment target.
var simulatorHostSupportsHelper = sync.OnceValue(func() bool {
	if goruntime.GOOS != "darwin" {
		return false
	}
	version, err := exec.Command("/usr/bin/sw_vers", "-productVersion").Output()
	major, _, _ := strings.Cut(strings.TrimSpace(string(version)), ".")
	number, _ := strconv.Atoi(major)
	return err == nil && number >= 15
})

func simulatorPreviewHelper() string {
	if !simulatorHostSupportsHelper() {
		return ""
	}
	return simulatorAsset("hearth-simulator", "HEARTH_SIMULATOR_HELPER")
}

func simulatorAsset(name, override string) string {
	path := os.Getenv(override)
	if path == "" {
		executable, err := os.Executable()
		if err != nil {
			return ""
		}
		path = filepath.Join(filepath.Dir(executable), name)
		if name == "Hearth Imports.app" {
			path = filepath.Join(filepath.Dir(filepath.Dir(executable)), "Resources", "Simulator", name)
		}
	}
	if _, err := os.Stat(path); err != nil || !filepath.IsAbs(path) {
		return ""
	}
	return path
}
