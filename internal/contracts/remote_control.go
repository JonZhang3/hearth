package contracts

import (
	"encoding/json"
	"errors"
)

// Methods of remote control. Only the desktop and the commands of this computer
// may use them, never another computer.
const (
	RemoteControlGetMethod        = "remoteControl.get"
	RemoteControlUpdateMethod     = "remoteControl.update"
	RemoteControlPairMethod       = "remoteControl.pair"
	RemoteControlAnswerMethod     = "remoteControl.answer"
	RemoteControlCancelMethod     = "remoteControl.cancel"
	RemoteControlRemoveMethod     = "remoteControl.remove"
	RemoteControlJoinMethod       = "remoteControl.join"
	RemoteControlCancelJoinMethod = "remoteControl.cancelJoin"
	RemoteControlComputersMethod  = "remoteControl.computers"
)

// RemoteControlChanged tells that RemoteControlState is another one.
const RemoteControlChanged = "remoteControl.changed"

// HostProvidersChanged tells a paired phone that provider.list answers something
// else now. Only phones get it, other computers wait for the answer instead.
const HostProvidersChanged = "provider.list.changed"

// RemoteControlState is what the settings of remote control show.
type RemoteControlState struct {
	// Enabled lets the paired devices control this computer.
	Enabled bool `json:"enabled"`
	// RelayFailed tells that the relay cannot be reached, so that only devices in
	// the same network find this computer.
	RelayFailed bool                  `json:"relayFailed,omitempty"`
	Name        string                `json:"name"`
	Devices     []RemoteControlDevice `json:"devices"`
	// Pairing is a pairing that lets another device control this computer.
	Pairing *RemoteControlPairing `json:"pairing,omitempty"`
	// Joining is a pairing that lets this computer control another one.
	Joining *RemoteControlJoining `json:"joining,omitempty"`
}

// RemoteControlDevice may control this computer.
type RemoteControlDevice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is what the device said it is when it was paired, see devicelink.Greeting.
	Kind       string `json:"kind,omitempty"`
	PairedAt   string `json:"pairedAt"`
	LastSeenAt string `json:"lastSeenAt,omitempty"`
	Connected  bool   `json:"connected"`
}

// RemoteControlPairing first shows Code or QR, and once a device used it, who that
// is and the number to compare.
type RemoteControlPairing struct {
	// Code is for a person to type, and empty with QR.
	Code string `json:"code"`
	// QR is the text of a QR code for a phone. The phone knows from it that this is
	// the right computer, so nobody has to compare Number then. It only names the
	// device in RemoteControlAnswer.
	QR        string `json:"qr,omitempty"`
	ExpiresAt string `json:"expiresAt"`
	// Address is for a device that does not find this computer by itself.
	Address string `json:"address,omitempty"`
	Device  string `json:"device,omitempty"`
	// Kind is what the device said it is, see devicelink.Greeting.
	Kind   string `json:"kind,omitempty"`
	Number string `json:"number,omitempty"`
	// Ended tells that the code is used up or has expired without a device.
	Ended bool `json:"ended,omitempty"`
}

// RemoteControlStartPairing asks for a QR code if Scan is set, and otherwise for a
// code to type.
type RemoteControlStartPairing struct {
	Scan bool `json:"scan,omitempty"`
}

// RemoteControlJoining is the other side of RemoteControlPairing.
type RemoteControlJoining struct {
	Computer string `json:"computer,omitempty"`
	Number   string `json:"number,omitempty"`
}

// RemoteControlUpdate changes what it holds.
type RemoteControlUpdate struct {
	Enabled *bool   `json:"enabled,omitempty"`
	Name    *string `json:"name,omitempty"`
}

// RemoteControlAnswer decides about the device that shows Number.
type RemoteControlAnswer struct {
	Allow  bool   `json:"allow"`
	Number string `json:"number"`
}

// RemoteControlCode is the code that the other computer shows.
type RemoteControlCode struct {
	Code string `json:"code"`
	// Address is only needed if the computer is not found by itself.
	Address string `json:"address,omitempty"`
}

// PairedComputer is what this computer needs to control another one. Relay is empty
// without one. Address names the computer there, and in its own network.
type PairedComputer struct {
	Key     string `json:"key"`
	Relay   string `json:"relay"`
	Address string `json:"address"`
}

// PairedComputerStatus tells whether a paired computer can be reached.
type PairedComputerStatus struct {
	// ID is that of its SSHTarget.
	ID     string `json:"id"`
	Name   string `json:"name"`
	Online bool   `json:"online"`
	// LastSeenAt is when this computer was last connected to it.
	LastSeenAt string `json:"lastSeenAt,omitempty"`
}

// HostProjectsMethod lists the Projects that another computer has itself.
const HostProjectsMethod = "project.host.projects"

// HostProject is a Project of another computer, in its first folder.
type HostProject struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func parsePairedComputer(raw json.RawMessage) (*PairedComputer, error) {
	var value PairedComputer
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	if len(value.Key) != 64 || len(value.Relay) > 2048 || len(value.Address) != 64 {
		return nil, errors.New("invalid paired computer")
	}
	return &value, nil
}
