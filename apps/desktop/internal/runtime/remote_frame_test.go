package runtime

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"testing"
)

// SSH may split a frame anywhere or coalesce several frames. Binary preview
// bytes and message boundaries must survive both without JSON marker confusion.
func TestRemoteFramesPreserveMessagesAndBinaryResults(t *testing.T) {
	t.Parallel()
	data := RemoteBytes{0, 255, 128, 10, 34}
	first, err := EncodeRemoteFrame(data)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := EncodeRemoteFrame(map[string]any{"kind": "record", "text": "中文 <>&"})
	stream := append(append([]byte{}, first...), second...)
	for split := 0; split <= len(stream); split++ {
		var frames []json.RawMessage
		decoder := NewRemoteFrameDecoder(func(raw json.RawMessage) error { frames = append(frames, raw); return nil })
		if err := decoder.Feed(stream[:split]); err != nil {
			t.Fatal(err)
		}
		if err := decoder.Feed(stream[split:]); err != nil {
			t.Fatal(err)
		}
		if err := decoder.End(); err != nil {
			t.Fatal(err)
		}
		if len(frames) != 2 {
			t.Fatal("lost message boundary")
		}
		decoded, err := DecodeRemoteBytes(frames[0])
		if err != nil || !bytes.Equal(decoded, data) {
			t.Fatal("binary result corrupted", err)
		}
		var value map[string]any
		if json.Unmarshal(frames[1], &value) != nil || value["text"] != "中文 <>&" {
			t.Fatal("text result corrupted")
		}
	}
	for _, raw := range []string{`{"kind":"relay.bytes","base64":"Zh=="}`, `{"kind":"relay.bytes","base64":"Zg==\n"}`, `{"kind":"relay.bytes","base64":"Zg==","extra":1}`} {
		if _, err := DecodeRemoteBytes([]byte(raw)); err == nil {
			t.Fatal("noncanonical binary result accepted")
		}
	}
}

// Malformed framing cannot be skipped: treating a later valid frame as a new
// response could attribute shell output or truncated messages to an operation.
func TestRemoteFrameFailurePoisonsChannel(t *testing.T) {
	t.Parallel()
	oversized := make([]byte, 4)
	binary.BigEndian.PutUint32(oversized, MaxRemoteFrameBytes+1)
	cases := [][]byte{{0, 0, 0, 0}, oversized, []byte("welcome"), {0, 0, 0, 1, 0xff}, {0, 0, 0, 1, 'x'}}
	valid, _ := EncodeRemoteFrame(map[string]bool{"ok": true})
	for _, input := range cases {
		received := false
		decoder := NewRemoteFrameDecoder(func(json.RawMessage) error { received = true; return nil })
		if decoder.Feed(input) == nil {
			t.Fatal("malformed frame accepted")
		}
		if decoder.Feed(valid) == nil || received {
			t.Fatal("poisoned channel resumed")
		}
	}
	for _, input := range [][]byte{{0}, {0, 0, 0, 2, '{'}} {
		decoder := NewRemoteFrameDecoder(func(json.RawMessage) error { return nil })
		if decoder.Feed(input) != nil || decoder.End() == nil || decoder.Feed(valid) == nil {
			t.Fatal("truncated frame was recoverable")
		}
	}
	decoder := NewRemoteFrameDecoder(func(json.RawMessage) error { return errors.New("invalid protocol message") })
	if decoder.Feed(valid) == nil {
		t.Fatal("protocol rejection was accepted")
	}
	if decoder.Feed(valid) == nil {
		t.Fatal("rejected channel resumed")
	}
}
