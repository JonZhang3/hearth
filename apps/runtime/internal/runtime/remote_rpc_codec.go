package runtime

import (
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// RelayRPCCodec applies the original contracts implemented so far. It
// rejects unported methods rather than accepting arbitrary unvalidated payloads.
type RelayRPCCodec struct{}

func (RelayRPCCodec) ValidateRequest(request c.Request) (c.Request, error) {
	raw, err := json.Marshal(request)
	if err != nil {
		return request, err
	}
	return c.ParseMigratedRelayRequest(raw)
}
func (RelayRPCCodec) DecodeResult(method string, raw json.RawMessage) (any, error) {
	return c.ParseMigratedRelayResult(method, raw)
}
