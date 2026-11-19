package runtime

import (
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// NativeRemoteRPCCodec applies the original contracts implemented so far. It
// rejects unported methods rather than accepting arbitrary unvalidated payloads.
type NativeRemoteRPCCodec struct{}

func (NativeRemoteRPCCodec) ValidateRequest(request c.Request) (c.Request, error) {
	raw, err := json.Marshal(request)
	if err != nil {
		return request, err
	}
	return c.ParseMigratedRelayRequest(raw)
}
func (NativeRemoteRPCCodec) DecodeResult(method string, raw json.RawMessage) (any, error) {
	return c.ParseMigratedRelayResult(method, raw)
}
