package runtimeclient

import (
	"context"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// RemoteControl returns the state of remote control on this computer.
func (client *Client) RemoteControl(ctx context.Context) (c.RemoteControlState, error) {
	var state c.RemoteControlState
	err := client.Request(ctx, c.RemoteControlGetMethod, struct{}{}, &state)
	return state, err
}

// UpdateRemoteControl changes the switch or the name of this computer.
func (client *Client) UpdateRemoteControl(ctx context.Context, update c.RemoteControlUpdate) (c.RemoteControlState, error) {
	var state c.RemoteControlState
	err := client.Request(ctx, c.RemoteControlUpdateMethod, update, &state)
	return state, err
}

// StartPairing makes a pairing code, which the returned state holds: a QR code for
// a phone if scan is set, and otherwise one to type.
func (client *Client) StartPairing(ctx context.Context, scan bool) (c.RemoteControlState, error) {
	var state c.RemoteControlState
	err := client.Request(ctx, c.RemoteControlPairMethod, c.RemoteControlStartPairing{Scan: scan}, &state)
	return state, err
}

// AnswerPairing lets the device that shows number in, or refuses it.
func (client *Client) AnswerPairing(ctx context.Context, allow bool, number string) error {
	return client.Request(ctx, c.RemoteControlAnswerMethod, c.RemoteControlAnswer{Allow: allow, Number: number}, nil)
}

// CancelPairing ends the pairing that StartPairing began.
func (client *Client) CancelPairing(ctx context.Context) error {
	return client.Request(ctx, c.RemoteControlCancelMethod, struct{}{}, nil)
}

// RemoveDevice takes the access to this computer from a device.
func (client *Client) RemoveDevice(ctx context.Context, id string) error {
	return client.Request(ctx, c.RemoteControlRemoveMethod, map[string]string{"id": id}, nil)
}

// JoinComputer pairs with the computer that shows code. address is empty unless
// that computer is not found by itself. It returns once the user
// there has decided, or after CancelJoin.
func (client *Client) JoinComputer(ctx context.Context, code, address string) (*c.SSHTarget, error) {
	var target c.SSHTarget
	if err := client.Request(ctx, c.RemoteControlJoinMethod, c.RemoteControlCode{Code: code, Address: address}, &target); err != nil {
		return nil, err
	}
	return &target, nil
}

// CancelJoin ends JoinComputer.
func (client *Client) CancelJoin(ctx context.Context) error {
	return client.Request(ctx, c.RemoteControlCancelJoinMethod, struct{}{}, nil)
}

// PairedComputers lists the computers that this one controls.
func (client *Client) PairedComputers(ctx context.Context) ([]c.PairedComputerStatus, error) {
	var computers []c.PairedComputerStatus
	err := client.Request(ctx, c.RemoteControlComputersMethod, struct{}{}, &computers)
	return computers, err
}

// HostProjects lists the Projects that the computer of a host has itself.
func (client *Client) HostProjects(ctx context.Context, host string) ([]c.HostProject, error) {
	var projects []c.HostProject
	err := client.Request(ctx, c.HostProjectsMethod, map[string]string{"id": host}, &projects)
	return projects, err
}
