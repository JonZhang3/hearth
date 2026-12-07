package contracts

import (
	"encoding/json"
)

const RemoteRelayProtocolVersion = 1
const RemoteChatDeltaCapability = "chat-delta"
const RemoteProviderLoginTimeoutMS = 620000
const RemoteRequestMaxTimeoutMS = RemoteProviderLoginTimeoutMS

type RemoteRelayHello struct {
	Kind            string   `json:"kind"`
	ProtocolVersion int      `json:"protocolVersion"`
	BuildID         string   `json:"buildId"`
	Incarnation     string   `json:"incarnation"`
	Platform        string   `json:"platform"`
	Arch            string   `json:"arch"`
	HomePath        string   `json:"homePath"`
	Capabilities    []string `json:"capabilities"`
}

func ParseRemoteRelayHello(data []byte) (*RemoteRelayHello, error) {
	o := readSchemaObject(data)
	result := &RemoteRelayHello{Kind: o.oneOf("kind", "relay.hello"), ProtocolVersion: int(o.number("protocolVersion", 1, 1, true)), BuildID: o.text("buildId", 1, 128), Incarnation: o.uuid("incarnation"), Platform: o.oneOf("platform", "linux", "darwin", "win32"), Arch: o.oneOf("arch", "x64", "arm64"), HomePath: o.text("homePath", 1, 4096), Capabilities: []string{}}
	for index, raw := range o.array("capabilities", 0, 128) {
		child := readSchemaObject([]byte(`{"value":` + string(raw) + `}`))
		result.Capabilities = append(result.Capabilities, child.text("value", 1, 128))
		o.acceptIndex("capabilities", index, child.err)
	}
	return result, o.err
}

// RemoteRelayControl marshals only the active variant, preserving zero cursors.
type RemoteRelayControl struct {
	Kind, Reason, ID, Incarnation string
	Sequence                      float64
	ChatDelta                     bool
}

func (v RemoteRelayControl) MarshalJSON() ([]byte, error) {
	object := map[string]any{"kind": v.Kind}
	switch v.Kind {
	case "relay.unavailable":
		object["reason"] = v.Reason
	case "relay.ping", "relay.pong", "relay.cancel":
		object["id"] = v.ID
	case "relay.resume":
		object["incarnation"] = v.Incarnation
		object["sequence"] = v.Sequence
		if v.ChatDelta {
			object["chatDelta"] = true
		}
	case "relay.ack", "relay.gap":
		object["sequence"] = v.Sequence
	}
	return json.Marshal(object)
}
func ParseRemoteRelayControl(data []byte) (*RemoteRelayControl, error) {
	o := readSchemaObject(data)
	result := &RemoteRelayControl{Kind: o.oneOf("kind", "relay.unavailable", "relay.ping", "relay.pong", "relay.resume", "relay.ack", "relay.gap", "relay.cancel")}
	switch result.Kind {
	case "relay.unavailable":
		result.Reason = o.oneOf("reason", "absent", "unresponsive")
	case "relay.ping", "relay.pong":
		result.ID = o.uuid("id")
	case "relay.resume":
		result.Incarnation = o.uuid("incarnation")
		result.Sequence = o.number("sequence", 0, 9007199254740991, true)
		if _, present := o.fields["chatDelta"]; present {
			result.ChatDelta = o.boolean("chatDelta")
		}
	case "relay.ack", "relay.gap":
		result.Sequence = o.number("sequence", 0, 9007199254740991, true)
	case "relay.cancel":
		result.ID = o.text("id", 1, 128)
	}
	return result, o.err
}

// RemoteRelayStatus reports blockers before an atomic service upgrade.
type RemoteRelayStatus struct {
	BuildID        string   `json:"buildId"`
	Incarnation    string   `json:"incarnation"`
	Blockers       []string `json:"blockers"`
	ActiveRequests float64  `json:"activeRequests"`
}

func ParseRemoteRelayStatus(data []byte) (*RemoteRelayStatus, error) {
	o := readSchemaObject(data)
	result := &RemoteRelayStatus{BuildID: o.text("buildId", 0, -1), Incarnation: o.uuid("incarnation"), Blockers: []string{}, ActiveRequests: o.number("activeRequests", 0, 9007199254740991, true)}
	for index, raw := range o.array("blockers", 0, -1) {
		child := readSchemaObject([]byte(`{"value":` + string(raw) + `}`))
		result.Blockers = append(result.Blockers, child.text("value", 0, -1))
		o.acceptIndex("blockers", index, child.err)
	}
	return result, o.err
}
