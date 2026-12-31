package processes

import (
	"strconv"

	"golang.org/x/sys/unix"
)

func terminalTaskStart(pid int) string {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(info.Proc.P_pid) != pid {
		return ""
	}
	return strconv.FormatInt(info.Proc.P_starttime.Sec*1_000_000+int64(info.Proc.P_starttime.Usec), 10)
}

// ChildStartMicros returns the precise start time of a verified direct child.
func ChildStartMicros(pid, parent int) int64 {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(info.Proc.P_pid) != pid || int(info.Eproc.Ppid) != parent {
		return 0
	}
	return info.Proc.P_starttime.Sec*1_000_000 + int64(info.Proc.P_starttime.Usec)
}

// StartMicros returns when pid started and its parent, or zeroes when it is
// not running.
func StartMicros(pid int) (start int64, parent int) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(info.Proc.P_pid) != pid {
		return 0, 0
	}
	return info.Proc.P_starttime.Sec*1_000_000 + int64(info.Proc.P_starttime.Usec), int(info.Eproc.Ppid)
}
