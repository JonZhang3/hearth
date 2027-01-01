package runtimeclient

import "errors"

// CaptureRestartChild binds restart operations to this Runtime's process and its
// end. Unlike Close, Stop does not reject requests before the Runtime has had an
// opportunity to perform graceful shutdown.
func (client *Client) CaptureRestartChild() (*RestartChild, error) {
	if client.process == nil || client.requestStop == nil {
		return nil, errors.New("Runtime process was not started")
	}
	return &RestartChild{PID: client.process.pid, Exited: client.process.exited, Stop: client.requestStop}, nil
}
