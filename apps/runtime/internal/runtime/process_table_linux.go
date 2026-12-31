package runtime

import (
	"bufio"
	"context"
	"encoding/hex"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
)

// linuxClockTicks is USER_HZ, the unit of a process's start time in
// /proc/<pid>/stat. Every Linux ABI Go supports fixes it at 100.
const linuxClockTicks = 100

// processTable lists every process with its executable path and argv from
// /proc. Another user's process may hide its executable; its argv or name
// stands in.
func processTable() ([]processRow, bool) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, false
	}
	rows := make([]processRow, 0, len(entries))
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		name, ppid, _, ok := linuxProcessStat(pid)
		if !ok {
			continue
		}
		row := processRow{pid: pid, ppid: ppid, args: linuxProcessArguments(pid)}
		row.exe, _ = os.Readlink("/proc/" + entry.Name() + "/exe")
		row.exe = strings.TrimSuffix(row.exe, " (deleted)")
		if row.exe == "" && len(row.args) > 0 {
			row.exe = row.args[0]
		}
		if row.exe == "" {
			row.exe, row.args = name, []string{name}
		}
		rows = append(rows, row)
	}
	return rows, true
}

// linuxProcessStat reads a process's name, parent and start time in clock
// ticks since boot. The name sits in parentheses and may hold spaces or
// parentheses itself, so fields are read after the last one.
func linuxProcessStat(pid int) (name string, ppid int, start int64, ok bool) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", 0, 0, false
	}
	data := string(raw)
	open, end := strings.IndexByte(data, '('), strings.LastIndexByte(data, ')')
	if open < 0 || end < open {
		return "", 0, 0, false
	}
	// Fields after the name start at state (3); ppid is 4, starttime 22.
	fields := strings.Fields(data[end+1:])
	if len(fields) < 20 {
		return "", 0, 0, false
	}
	ppid, _ = strconv.Atoi(fields[1])
	start, _ = strconv.ParseInt(fields[19], 10, 64)
	return data[open+1 : end], ppid, start, true
}

func linuxProcessArguments(pid int) []string {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil || len(raw) == 0 {
		return nil
	}
	return strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
}

// processEnvironment reads the environment a process of this user started with.
func processEnvironment(pid int) []string {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
}

// listeningSockets reads the kernel's TCP tables for listening sockets, then
// finds the processes holding them among their open descriptors. A socket
// shared by forked workers is listed for each of them, and one whose process
// belongs to another user without a process.
func listeningSockets(ctx context.Context) ([]webListener, error) {
	sockets := map[string]webListener{}
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		file, err := os.Open(table)
		if err != nil {
			continue
		}
		for inode, listener := range parseLinuxListeners(file) {
			sockets[inode] = listener
		}
		_ = file.Close()
	}
	if len(sockets) == 0 {
		return nil, nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var listeners []webListener
	held := map[string]bool{}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		dir := "/proc/" + entry.Name() + "/fd/"
		// Another user's descriptors are unreadable.
		fds, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			link, err := os.Readlink(dir + fd.Name())
			if err != nil || !strings.HasPrefix(link, "socket:[") {
				continue
			}
			inode := strings.TrimSuffix(strings.TrimPrefix(link, "socket:["), "]")
			if listener, ok := sockets[inode]; ok {
				held[inode] = true
				listener.pid = pid
				listeners = append(listeners, listener)
			}
		}
	}
	for inode, listener := range sockets {
		if !held[inode] {
			listeners = append(listeners, listener)
		}
	}
	return listeners, nil
}

// parseLinuxListeners reads a /proc/net/tcp or tcp6 table into its listening
// sockets, keyed by inode. Addresses are hex in host order, one 32-bit word
// at a time; the port is hex in network order.
func parseLinuxListeners(table *os.File) map[string]webListener {
	const listen = "0A"
	sockets := map[string]webListener{}
	scanner := bufio.NewScanner(table)
	scanner.Scan() // header
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 10 || fields[3] != listen || fields[9] == "0" {
			continue
		}
		address, portHex, ok := strings.Cut(fields[1], ":")
		if !ok {
			continue
		}
		port, err := strconv.ParseUint(portHex, 16, 16)
		ip := linuxProcAddress(address)
		if err != nil || port == 0 || ip == nil {
			continue
		}
		host := ip.String()
		if ip.IsUnspecified() {
			host = "*"
		}
		sockets[fields[9]] = webListener{host: host, port: int(port)}
	}
	return sockets
}

func linuxProcAddress(address string) net.IP {
	raw, err := hex.DecodeString(address)
	if err != nil || (len(raw) != net.IPv4len && len(raw) != net.IPv6len) {
		return nil
	}
	ip := make(net.IP, len(raw))
	for word := 0; word < len(raw); word += 4 {
		for i := range 4 {
			ip[word+i] = raw[word+3-i]
		}
	}
	return ip
}

// processDirectories returns the working directory of each process.
func processDirectories(_ context.Context, pids []int) map[int]string {
	dirs := map[int]string{}
	for _, pid := range pids {
		if dir, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd"); err == nil {
			dirs[pid] = strings.TrimSuffix(dir, " (deleted)")
		}
	}
	return dirs
}

// linuxBootMicros is when the system booted, in microseconds since the Unix
// epoch, or zero if unknown. The kernel derives it from the clock and may
// report another second later, so it is read once: process IDs that hold a
// start time must keep it.
var linuxBootMicros = sync.OnceValue(func() int64 {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		if text, ok := strings.CutPrefix(line, "btime "); ok {
			seconds, _ := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
			return seconds * 1_000_000
		}
	}
	return 0
})

// processStartMicros returns when pid started, in microseconds since the Unix
// epoch, or zero when it is not running. It tells a reused PID apart.
func processStartMicros(pid int) int64 {
	_, _, start, ok := linuxProcessStat(pid)
	if !ok {
		return 0
	}
	return linuxBootMicros() + start*(1_000_000/linuxClockTicks)
}

// listenerArguments is not needed here: the process table carries argv.
func listenerArguments(int) []string { return nil }
