package runtime

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"testing"
)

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
