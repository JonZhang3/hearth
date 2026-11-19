package runtimeclient

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

func (client *Client) GetSidebarState(ctx context.Context) (*c.SidebarState, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var state c.SidebarState
	if err := client.Request(ctx, "sidebar.get", struct{}{}, &state); err != nil {
		return nil, err
	}
	return &state, nil
}
func (client *Client) PinSidebarItem(ctx context.Context, input c.SidebarPinInput) (*c.SidebarState, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var state c.SidebarState
	if err := client.Request(ctx, "sidebar.pin", input, &state); err != nil {
		return nil, err
	}
	return &state, nil
}
func (client *Client) MoveSidebarItem(ctx context.Context, input c.SidebarMoveInput) (*c.SidebarState, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var state c.SidebarState
	if err := client.Request(ctx, "sidebar.move", input, &state); err != nil {
		return nil, err
	}
	return &state, nil
}
func (client *Client) OnSidebarChanged(receive func()) func() {
	return client.Subscribe(func(event c.RuntimeEventEnvelope) {
		if event.Event.Type == "sidebar.changed" {
			receive()
		}
	})
}
