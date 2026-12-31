package runtimeclient

import "errors"

// CaptureRestartChild binds restart operations to this supervised process and its
// reaped-exit channel. Unlike Close, Stop does not reject requests or close pipes
// before the Runtime has had an opportunity to perform graceful shutdown.
func (client *Client) CaptureRestartChild() (*RestartChild, error) {
	if client.cmd == nil || client.cmd.Process == nil || client.done == nil {
		return nil, errors.New("Runtime process was not started")
	}
	return &RestartChild{PID: client.cmd.Process.Pid, Exited: client.done, Stop: func() error { return signalRuntimeTermination(client.cmd.Process) }}, nil
}
