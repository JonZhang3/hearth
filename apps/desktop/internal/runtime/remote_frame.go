package runtime

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"unicode/utf8"
)

const MaxRemoteFrameBytes = 8 * 1024 * 1024

// relayEnvelopeBytes is left in a frame for what surrounds a result.
const relayEnvelopeBytes = 64 * 1024

// RemoteBytes is the explicit wire representation of a binary RPC result.
// Only binary-result methods decode it; ordinary JSON keeps its meaning.
type RemoteBytes []byte

func (value RemoteBytes) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind   string `json:"kind"`
		Base64 string `json:"base64"`
	}{"relay.bytes", base64.StdEncoding.EncodeToString(value)})
}
func DecodeRemoteBytes(raw []byte) ([]byte, error) {
	var object map[string]json.RawMessage
	invalid := errors.New("Invalid remote binary result.")
	if err := json.Unmarshal(raw, &object); err != nil || len(object) != 2 {
		return nil, invalid
	}
	var kind, encoded string
	if json.Unmarshal(object["kind"], &kind) != nil || kind != "relay.bytes" || json.Unmarshal(object["base64"], &encoded) != nil || len(encoded) > MaxRemoteFrameBytes {
		return nil, invalid
	}
	// Strict disallows non-zero padding bits. Re-encoding also rejects whitespace
	// that Go's decoder accepts but the original wire contract explicitly forbids.
	result, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || base64.StdEncoding.EncodeToString(result) != encoded {
		return nil, errors.New("Invalid remote binary encoding.")
	}
	return result, nil
}
func EncodeRemoteFrame(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	payload := bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'})
	if len(payload) == 0 || len(payload) > MaxRemoteFrameBytes {
		return nil, errors.New("Remote frame exceeds its size limit.")
	}
	frame := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(frame, uint32(len(payload)))
	copy(frame[4:], payload)
	return frame, nil
}

// RemoteFrameDecoder is single-reader owned. Invalid framing or a rejected
// callback permanently poisons this channel; later bytes cannot resynchronize it.
type RemoteFrameDecoder struct {
	header      [4]byte
	headerUsed  int
	payload     []byte
	payloadUsed int
	failed      bool
	onFrame     func(json.RawMessage) error
}

func NewRemoteFrameDecoder(onFrame func(json.RawMessage) error) *RemoteFrameDecoder {
	if onFrame == nil {
		panic("remote frame callback is required")
	}
	return &RemoteFrameDecoder{onFrame: onFrame}
}
func (d *RemoteFrameDecoder) Feed(input []byte) (err error) {
	if d.failed {
		return errors.New("Remote channel framing has failed.")
	}
	defer func() {
		if err != nil {
			d.failed = true
			d.payload = nil
		}
	}()
	for len(input) > 0 {
		if d.payload == nil {
			count := copy(d.header[d.headerUsed:], input)
			d.headerUsed += count
			input = input[count:]
			if d.headerUsed < 4 {
				continue
			}
			length := binary.BigEndian.Uint32(d.header[:])
			if length == 0 || length > MaxRemoteFrameBytes {
				return errors.New("Invalid remote frame length.")
			}
			d.payload = make([]byte, int(length))
			d.payloadUsed = 0
		}
		count := copy(d.payload[d.payloadUsed:], input)
		d.payloadUsed += count
		input = input[count:]
		if d.payloadUsed != len(d.payload) {
			continue
		}
		// TextDecoder strips one leading UTF-8 BOM before JSON.parse.
		payload := bytes.TrimPrefix(d.payload, []byte{0xef, 0xbb, 0xbf})
		if !utf8.Valid(payload) || !json.Valid(payload) {
			return errors.New("Invalid relay frame.")
		}
		value := json.RawMessage(payload)
		d.payload = nil
		d.payloadUsed = 0
		d.headerUsed = 0
		if err = d.onFrame(value); err != nil {
			return err
		}
	}
	return nil
}
func (d *RemoteFrameDecoder) End() error {
	if d.headerUsed != 0 || d.payload != nil {
		d.failed = true
		d.payload = nil
		return errors.New("Remote channel ended inside a frame.")
	}
	return nil
}
