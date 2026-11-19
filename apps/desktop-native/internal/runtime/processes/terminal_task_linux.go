package processes

import (
	"os"
	"strconv"
)

func terminalTaskStart(pid int) string {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ""
	}
	row := ParseLinuxStat(string(stat), 1, 1)
	if row == nil || row.PID != pid {
		return ""
	}
	return row.StartedAt
}
