package runtime

import "sync/atomic"

// DesktopProcess is the desktop connected to this Runtime. It changes while the
// Runtime runs, and there may be none.
type DesktopProcess struct{ pid atomic.Int64 }

// Set names the connected desktop's process, or zero for none.
func (d *DesktopProcess) Set(pid int) { d.pid.Store(int64(pid)) }

// PID returns the connected desktop's process, or zero for none.
func (d *DesktopProcess) PID() int {
	if d == nil {
		return 0
	}
	return int(d.pid.Load())
}
