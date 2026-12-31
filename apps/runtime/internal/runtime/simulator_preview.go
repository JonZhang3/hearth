package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type simulatorPreview struct {
	fps           int
	scale         float64
	device, owner string
	dir           string
	listener      net.Listener
	ctx           context.Context
	cancel        context.CancelFunc
	done          chan struct{}
	helper        *simulatorHelper
}

type simulatorHelper struct {
	keyFrame     chan struct{}
	fixedCadence chan struct{}
	geometry     chan []byte
	hinge        chan []byte
	touches      chan []byte
	wire         sync.Mutex
	cmd          *exec.Cmd
	input        io.WriteCloser
	output       *bufio.Reader
	// request admits one control call at a time and is released by it.
	request chan struct{}
	replyMu sync.Mutex
	replies map[string]chan simulatorHelperResult
	done    chan struct{}
}

type simulatorHelperResult struct {
	Value c.SimulatorResult `json:"result"`
	Error string            `json:"error"`
	ID    string            `json:"requestId"`
}

func (s *SimulatorService) startPreview(requestContext context.Context, input c.SimulatorInput) (c.SimulatorResult, error) {
	if _, err := uuid.Parse(input.Owner); err != nil {
		return c.SimulatorResult{}, errors.New("Invalid simulator preview owner")
	}
	helper := simulatorPreviewHelper()
	if helper == "" {
		return c.SimulatorResult{}, errors.New("Simulator preview is unavailable")
	}
	s.previewStart.Lock()
	defer s.previewStart.Unlock()
	s.mu.Lock()
	previous := s.preview
	s.mu.Unlock()
	if previous != nil {
		previous.cancel()
		// Wait for the previous capture and HID connection to release the device.
		select {
		case <-previous.done:
		case <-requestContext.Done():
			return c.SimulatorResult{}, requestContext.Err()
		}
	}
	if err := requestContext.Err(); err != nil {
		return c.SimulatorResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return c.SimulatorResult{}, errors.New("Simulator service is closing")
	}
	dir, err := os.MkdirTemp("/tmp", "hearth-sim-")
	if err != nil {
		return c.SimulatorResult{}, err
	}
	path := filepath.Join(dir, "preview")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		_ = os.RemoveAll(dir)
		return c.SimulatorResult{}, err
	}
	_ = listener.SetDeadline(time.Now().Add(10 * time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	if input.FPS == 0 {
		input.FPS = 60
	}
	if input.StreamScale == 0 {
		input.StreamScale = 1
	}
	if (input.FPS != 30 && input.FPS != 60) || !validSimulatorStreamScale(input.StreamScale) {
		_ = listener.Close()
		cancel()
		_ = os.RemoveAll(dir)
		return c.SimulatorResult{}, errors.New("Invalid simulator preview settings")
	}
	preview := &simulatorPreview{fps: input.FPS, scale: input.StreamScale, device: input.Device, owner: input.Owner, dir: dir, listener: listener, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	s.preview = preview
	go s.serveSimulatorPreview(preview, helper)
	return c.SimulatorResult{Value: path, Helper: true}, nil
}

func (s *SimulatorService) serveSimulatorPreview(preview *simulatorPreview, path string) {
	defer close(preview.done)
	defer func() { _ = os.RemoveAll(preview.dir) }()
	defer preview.cancel()
	defer func() {
		s.mu.Lock()
		if s.preview == preview {
			s.preview = nil
		}
		s.mu.Unlock()
	}()
	stop := context.AfterFunc(preview.ctx, func() { _ = preview.listener.Close() })
	defer stop()
	conn, err := preview.listener.Accept()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	_ = preview.listener.Close()
	stopConn := context.AfterFunc(preview.ctx, func() { _ = conn.Close() })
	defer stopConn()
	helper, err := startSimulatorHelper(path)
	if err != nil {
		log.Printf("Start simulator preview helper for %s: %v", preview.device, err)
		return
	}
	defer helper.close()
	video := make(chan []byte, 4)
	go helper.read(video)
	stream := uuid.NewString()
	rescale := make(chan float64, 1)
	// Encoder restarts run apart from delivery so frames, touch results and
	// heartbeats keep flowing while the helper reconfigures the stream.
	go func() {
		fixed, scale := false, preview.scale
		for {
			select {
			case <-preview.ctx.Done():
				return
			case <-helper.fixedCadence:
				fixed = true
			case next := <-rescale:
				if next == scale {
					continue
				}
				scale = next
			}
			action := "startStream"
			if fixed {
				action = "startFixedStream"
			}
			_, err := helper.call(preview.ctx, 8*time.Second, preview.device, c.SimulatorInput{Action: action, Value: stream, FPS: preview.fps, StreamScale: scale})
			if err != nil {
				if preview.ctx.Err() == nil {
					log.Printf("Restart simulator video for %s: %v", preview.device, err)
				}
				preview.cancel()
				return
			}
		}
	}()
	go func() {
		heartbeat := time.NewTicker(3 * time.Second)
		defer heartbeat.Stop()
		for {
			select {
			case <-helper.keyFrame:
				if helper.write([]byte(`{"requestId":"","operation":"keyFrame"}`)) != nil {
					preview.cancel()
					return
				}
			case <-heartbeat.C:
				if writeSimulatorFrame(conn, 5, []byte{0}) != nil {
					preview.cancel()
					return
				}
			case <-preview.ctx.Done():
				return
			case angle := <-helper.hinge:
				if writeSimulatorFrame(conn, 8, angle) != nil {
					preview.cancel()
					return
				}
			case frame := <-helper.geometry:
				if writeSimulatorFrame(conn, 4, frame) != nil {
					preview.cancel()
					return
				}
			case frame := <-video:
				if writeSimulatorFrame(conn, 3, frame) != nil {
					preview.cancel()
					return
				}
			case result := <-helper.touches:
				if writeSimulatorFrame(conn, 7, result) != nil {
					preview.cancel()
					return
				}
			}
		}
	}()
	// Capture can start before display activity settles. The helper sends
	// geometry updates independently as soon as the active display is known.
	_, err = helper.call(preview.ctx, 8*time.Second, preview.device, c.SimulatorInput{Action: "startStream", Value: stream, FPS: preview.fps, StreamScale: preview.scale})
	if err != nil {
		if preview.ctx.Err() == nil {
			log.Printf("Start simulator video for %s: %v", preview.device, err)
		}
		return
	}
	s.mu.Lock()
	preview.helper = helper
	s.mu.Unlock()
	ready, _ := json.Marshal(map[string]string{"requestId": "", "udid": preview.device, "operation": "touchReady"})
	if helper.write(ready) != nil {
		return
	}
	go func() {
		defer preview.cancel()
		for {
			kind, data, err := readSimulatorFrame(conn)
			if err != nil || preview.ctx.Err() != nil || len(data) > 1024 {
				return
			}
			if kind == 8 && bytes.Equal(data, []byte{0}) {
				helper.requestKeyFrame()
				continue
			}
			if kind == 9 {
				// The desktop asks for the encoded size that matches what it shows.
				scale, err := strconv.ParseFloat(string(data), 64)
				if err != nil || !validSimulatorStreamScale(scale) {
					return
				}
				select {
				case <-rescale:
				default:
				}
				rescale <- scale
				continue
			}
			if kind != 6 {
				return
			}
			var input c.SimulatorInput
			if json.Unmarshal(data, &input) != nil {
				return
			}
			switch input.Value {
			case "down", "move", "up", "cancel":
			default:
				return
			}
			payload, err := json.Marshal(map[string]any{
				"requestId": "", "udid": preview.device, "operation": "touchStream",
				"phase": input.Value, "gesture": input.Gesture, "contacts": input.Contacts,
				"width": input.Width, "height": input.Height,
			})
			if err != nil || helper.write(payload) != nil {
				return
			}
		}
	}()
	select {
	case <-preview.ctx.Done():
	case <-helper.done:
	}
}

func validSimulatorStreamScale(scale float64) bool {
	return scale == .25 || scale == .5 || scale == 1
}

func startSimulatorHelper(path string) (*simulatorHelper, error) {
	cmd := exec.Command(path)
	cmd.Stderr = os.Stderr
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = input.Close()
		_ = output.Close()
		return nil, err
	}
	return &simulatorHelper{
		cmd: cmd, input: input, output: bufio.NewReader(output), replies: make(map[string]chan simulatorHelperResult),
		keyFrame: make(chan struct{}, 1), fixedCadence: make(chan struct{}, 1), geometry: make(chan []byte, 1), hinge: make(chan []byte, 1), touches: make(chan []byte, 32), done: make(chan struct{}), request: make(chan struct{}, 1),
	}, nil
}

func (h *simulatorHelper) close() {
	_ = h.input.Close()
	timer := time.AfterFunc(time.Second, func() { _ = h.cmd.Process.Kill() })
	defer timer.Stop()
	<-h.done
	_ = h.cmd.Wait()
}

func (h *simulatorHelper) read(video chan []byte) {
	defer close(h.done)
	waitingForIDR := make(map[string]bool, 2)
	fixed := false
	for {
		kind, data, err := readSimulatorFrame(h.output)
		if err != nil {
			return
		}
		switch kind {
		case 1:
			var result simulatorHelperResult
			if json.Unmarshal(data, &result) != nil {
				return
			}
			h.replyMu.Lock()
			reply := h.replies[result.ID]
			delete(h.replies, result.ID)
			h.replyMu.Unlock()
			if reply != nil {
				reply <- result
			}
		case 3:
			feed := simulatorEncodedFeed(data)
			// Record every feed seen, so a dropped backlog resets each one.
			waiting, seen := waitingForIDR[feed]
			if !seen {
				waitingForIDR[feed] = false
			}
			if !simulatorCompleteFrame(data) {
				// A lost boundary makes delta frames unsafe until the next IDR.
				waitingForIDR[feed] = true
				if feed == "" && !fixed {
					fixed = true
					select {
					case h.fixedCadence <- struct{}{}:
					default:
					}
				} else {
					h.requestKeyFrame()
				}
				continue
			}
			if waiting && !simulatorRecoveryFrame(data) {
				continue
			}
			select {
			case video <- data:
				waitingForIDR[feed] = false
			default:
				// Drop the backlog together: dependent frames are unusable until the next IDR.
				drainSimulatorVideo(video)
				for feed := range waitingForIDR {
					waitingForIDR[feed] = true
				}
				h.requestKeyFrame()
			}
		case 7:
			// A stalled preview writer must not end the helper. Keep the newest
			// results: each one reports its own gesture boundary.
			for {
				select {
				case h.touches <- data:
				default:
					select {
					case <-h.touches:
					default:
					}
					continue
				}
				break
			}
		case 4, 8:
			latest := h.geometry
			if kind == 8 {
				latest = h.hinge
			}
			select {
			case <-latest:
			default:
			}
			select {
			case latest <- data:
			default:
			}
		}
	}
}

func simulatorEncodedFeed(frame []byte) string {
	if len(frame) < 4 {
		return ""
	}
	offset := uint64(binary.LittleEndian.Uint32(frame)) + 4
	if offset >= uint64(len(frame)) {
		return ""
	}
	metadata := frame[4:offset]
	// Every packet passes through here. A single-display stream carries no
	// feed, and the helper writes a dual feed as a plain compact string, so
	// only unusual metadata needs a full decode.
	if key := bytes.Index(metadata, simulatorFeedKey); key >= 0 {
		value := metadata[key+len(simulatorFeedKey):]
		if end := bytes.IndexAny(value, `"\`); end >= 0 && value[end] == '"' {
			return string(value[:end])
		}
	} else if !bytes.Contains(metadata, simulatorFeedKey[:6]) {
		return ""
	}
	var header struct {
		Feed string `json:"feed"`
	}
	_ = json.Unmarshal(metadata, &header)
	return header.Feed
}

var simulatorFeedKey = []byte(`"feed":"`)

func (h *simulatorHelper) requestKeyFrame() {
	select {
	case h.keyFrame <- struct{}{}:
	default:
	}
}

func (h *simulatorHelper) write(payload []byte) error {
	h.wire.Lock()
	defer h.wire.Unlock()
	return writeSimulatorFrame(h.input, 1, payload)
}

// errSimulatorHelperStalled reports a helper that took a request and did not
// answer within its timeout. Time spent waiting behind other calls is not
// counted: that wait says nothing about the helper's health.
var errSimulatorHelperStalled = errors.New("The simulator helper stopped responding")

// call sends one control request once earlier ones finish. The timeout starts
// when the request is written; ctx bounds the whole call.
func (h *simulatorHelper) call(ctx context.Context, timeout time.Duration, device string, input c.SimulatorInput) (c.SimulatorResult, error) {
	select {
	case h.request <- struct{}{}:
		defer func() { <-h.request }()
	case <-ctx.Done():
		return c.SimulatorResult{}, ctx.Err()
	case <-h.done:
		return c.SimulatorResult{}, errors.New("The simulator helper disconnected")
	}
	id := uuid.NewString()
	payload, err := json.Marshal(map[string]any{
		"requestId": id, "udid": device, "operation": input.Action,
		"streamId": input.Value, "key": input.Value, "button": input.Value,
		"text": input.Value, "value": input.Value, "fps": input.FPS, "streamScale": input.StreamScale,
	})
	if err != nil {
		return c.SimulatorResult{}, err
	}
	reply := make(chan simulatorHelperResult, 1)
	h.replyMu.Lock()
	h.replies[id] = reply
	h.replyMu.Unlock()
	defer func() {
		h.replyMu.Lock()
		delete(h.replies, id)
		h.replyMu.Unlock()
	}()
	if err := h.write(payload); err != nil {
		return c.SimulatorResult{}, err
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	select {
	case <-ctx.Done():
		return c.SimulatorResult{}, ctx.Err()
	case <-deadline.C:
		return c.SimulatorResult{}, errSimulatorHelperStalled
	case <-h.done:
		return c.SimulatorResult{}, errors.New("The simulator helper disconnected")
	case result := <-reply:
		if result.Error != "" {
			return c.SimulatorResult{}, errors.New(result.Error)
		}
		return result.Value, nil
	}
}

func (s *SimulatorService) sendInput(ctx context.Context, input c.SimulatorInput) (c.SimulatorResult, error) {
	s.mu.Lock()
	var helper *simulatorHelper
	if p := s.preview; p != nil && p.owner == input.Owner && p.device == input.Device && p.ctx.Err() == nil {
		helper = p.helper
	}
	s.mu.Unlock()
	if helper == nil {
		return c.SimulatorResult{}, errors.New("Simulator input is unavailable")
	}
	if input.Action == "pasteClipboard" {
		if len(input.Value) > 1<<20 {
			return c.SimulatorResult{}, errors.New("The clipboard text exceeds 1 MiB")
		}
		if err := copySimulatorText(ctx, input.Device, input.Value); err != nil {
			return c.SimulatorResult{}, err
		}
		input.Action, input.Value = "key", "paste"
	}
	timeout := 2 * time.Second
	if input.Action == "rotate" {
		timeout = 8 * time.Second
	} else if input.Action == "text" && strings.IndexFunc(input.Value, func(r rune) bool { return r < ' ' || r > '~' }) >= 0 {
		// Committed Unicode text may require a temporary device pasteboard
		// transfer and restoration before the helper acknowledges the input.
		timeout = 35 * time.Second
	}
	switch input.Action {
	case "key", "text", "button", "rotate", "hinge", "softwareKeyboard", "slowAnimations", "settings":
		result, err := helper.call(ctx, timeout, input.Device, input)
		// Restart only a helper that missed its own deadline.
		if errors.Is(err, errSimulatorHelperStalled) && input.Action != "hinge" {
			_ = helper.cmd.Process.Kill()
		}
		return result, err
	default:
		return c.SimulatorResult{}, errors.New("Invalid simulator input action")
	}
}

func writeSimulatorFrame(w io.Writer, kind byte, data []byte) error {
	if w == nil {
		return net.ErrClosed
	}
	if conn, ok := w.(net.Conn); ok {
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	}
	header := [5]byte{4: kind}
	binary.LittleEndian.PutUint32(header[:4], uint32(len(data)))
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

func readSimulatorFrame(r io.Reader) (byte, []byte, error) {
	var header [5]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil, err
	}
	length := binary.LittleEndian.Uint32(header[:4])
	if length == 0 || length > 32<<20 {
		return 0, nil, errors.New("Invalid simulator frame size")
	}
	body := make([]byte, length)
	_, err := io.ReadFull(r, body)
	return header[4], body, err
}

func simulatorEncodedPayload(frame []byte) []byte {
	if len(frame) < 4 {
		return nil
	}
	offset := uint64(binary.LittleEndian.Uint32(frame)) + 4
	if offset >= uint64(len(frame)) {
		return nil
	}
	return frame[offset:]
}

// The helper frames each encoder write as one access unit, so the frame
// length alone closes a picture, even when a static screen sends no next one.
// A write that does not start and end on unit boundaries lost its framing.
func simulatorCompleteFrame(frame []byte) bool {
	data := simulatorEncodedPayload(frame)
	start := bytes.HasPrefix(data, []byte{0, 0, 1}) || bytes.HasPrefix(data, []byte{0, 0, 0, 1})
	return start && len(data) >= 5 && data[len(data)-1] != 0
}

func drainSimulatorVideo(video chan []byte) {
	for {
		select {
		case <-video:
		default:
			return
		}
	}
}

// simulatorRecoveryFrame requires an IDR preceded by both configuration units.
func simulatorRecoveryFrame(frame []byte) bool {
	data := simulatorEncodedPayload(frame)
	var sps, pps bool
	for i := 2; i+1 < len(data); i++ {
		if data[i-2] != 0 || data[i-1] != 0 || data[i] != 1 {
			continue
		}
		switch data[i+1] & 31 {
		case 7:
			sps = true
		case 8:
			pps = true
		case 5:
			return sps && pps
		}
	}
	return false
}
