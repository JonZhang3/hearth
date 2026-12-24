package browser

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// browserSocket finds who holds the connection. The kernel names its user. A
// sandboxed CEF process can hide its descriptors, so a socket of this user that
// no visible process holds is taken for one of those.
func browserSocket(from, to int) bool {
	table, err := os.ReadFile("/proc/net/tcp")
	if err != nil {
		return false
	}
	local, remote := fmt.Sprintf("0100007F:%04X", from), fmt.Sprintf("0100007F:%04X", to)
	socket := ""
	for line := range strings.Lines(string(table)) {
		if fields := strings.Fields(line); len(fields) >= 10 && fields[1] == local && fields[2] == remote && fields[7] == strconv.Itoa(os.Getuid()) {
			socket = "socket:[" + fields[9] + "]"
		}
	}
	if socket == "" {
		return false
	}
	holders, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	for _, path := range holders {
		if link, err := os.Readlink(path); err != nil || link != socket {
			continue
		}
		process := filepath.Dir(filepath.Dir(path))
		if filepath.Base(process) == strconv.Itoa(os.Getpid()) {
			return true
		}
		executable, err := os.Readlink(process + "/exe")
		// An update can replace the file of a running browser.
		return err == nil && strings.TrimSuffix(executable, " (deleted)") == helperPath()
	}
	return true
}
