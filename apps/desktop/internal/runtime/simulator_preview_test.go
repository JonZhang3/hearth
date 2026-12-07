package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"path/filepath"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func TestSimulatorPreviewRequiresInteractiveHelper(t *testing.T) {
	t.Setenv("HEARTH_SIMULATOR_HELPER", filepath.Join(t.TempDir(), "missing-helper"))
	var service SimulatorService
	_, err := service.startPreview(context.Background(), c.SimulatorInput{
		Device: "00000000-0000-0000-0000-000000000001",
		Owner:  "00000000-0000-0000-0000-000000000002",
	})
	defer service.Close()
	if err == nil {
		t.Fatal("preview connected without the interactive helper")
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

func TestSimulatorStaticScreenReceivesLastPictureWithoutAnotherEncoderWrite(t *testing.T) {
	var output bytes.Buffer
	encoded := []byte{0, 0, 0, 0, 0, 0, 1, 0x41, 0xff}
	if err := writeSimulatorFrame(&output, 3, encoded); err != nil {
		t.Fatal(err)
	}
	h := &simulatorHelper{output: bufio.NewReader(&output), done: make(chan struct{})}
	video := make(chan []byte, 1)
	h.read(video)
	select {
	case frame := <-video:
		if !bytes.Equal(frame, append(bytes.Clone(encoded), c.SimulatorH264AUD...)) {
			t.Fatalf("picture boundary was lost: %x", frame)
		}
	default:
		t.Fatal("the last picture was held waiting for another encoder write")
	}
}

func TestSimulatorBrokenBoundaryWaitsForIndependentlyDecodablePicture(t *testing.T) {
	var output bytes.Buffer
	idr := []byte{0, 0, 0, 0, 0, 0, 1, 7, 0xff, 0, 0, 1, 8, 0xff, 0, 0, 1, 5, 0xff}
	for _, data := range [][]byte{
		{0, 0, 0, 0, 0, 0, 1},             // a partial start code
		{0, 0, 0, 0, 0, 0, 1, 0x41, 0xff}, // a delta from the interrupted stream
		idr,
	} {
		if err := writeSimulatorFrame(&output, 3, data); err != nil {
			t.Fatal(err)
		}
	}
	h := &simulatorHelper{output: bufio.NewReader(&output), fixedCadence: make(chan struct{}, 1), done: make(chan struct{})}
	video := make(chan []byte, 4)
	h.read(video)
	if len(h.fixedCadence) != 1 || len(video) != 1 || !simulatorRecoveryFrame(<-video) {
		t.Fatal("the interrupted stream did not restart cleanly at an independent picture")
	}
}
