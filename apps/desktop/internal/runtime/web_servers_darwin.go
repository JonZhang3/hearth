package runtime

import (
	"bufio"
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/processes"
)

// listeningSockets lists every listening TCP socket with its process.
func listeningSockets(ctx context.Context) ([]webListener, error) { return lsofListeners(ctx) }

// processDirectories returns the working directory of each process.
func processDirectories(ctx context.Context, pids []int) map[int]string {
	return lsofDirectories(ctx, pids)
}

// processStartMicros returns when pid started, or zero when it is not running.
func processStartMicros(pid int) int64 {
	start, _ := processes.StartMicros(pid)
	return start
}

// listenerArguments is not needed here: the process table carries argv.
func listenerArguments(int) []string { return nil }

// lsofListeners lists every listening TCP socket with its process.
func lsofListeners(ctx context.Context) ([]webListener, error) {
	query, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(query, "/usr/sbin/lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-Fpn").Output()
	// lsof exits 1 when nothing listens.
	if err != nil && len(out) == 0 {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, nil
		}
		return nil, err
	}
	return parseLsofListeners(string(out)), nil
}

func parseLsofListeners(out string) []webListener {
	var listeners []webListener
	pid := 0
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
		case 'n':
			at := strings.LastIndexByte(line, ':')
			if at < 0 || pid <= 0 {
				continue
			}
			port, err := strconv.Atoi(line[at+1:])
			if err != nil || port <= 0 {
				continue
			}
			listeners = append(listeners, webListener{pid: pid, host: line[1:at], port: port})
		}
	}
	return listeners
}

// lsofDirectories returns the working directory of each process.
func lsofDirectories(ctx context.Context, pids []int) map[int]string {
	query, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list := make([]string, len(pids))
	for i, pid := range pids {
		list[i] = strconv.Itoa(pid)
	}
	out, _ := exec.CommandContext(query, "/usr/sbin/lsof", "-a", "-d", "cwd", "-p", strings.Join(list, ","), "-Fpn").Output()
	dirs := map[int]string{}
	pid := 0
	for line := range strings.SplitSeq(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			pid, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "n/") && pid > 0:
			dirs[pid] = line[1:]
		}
	}
	return dirs
}
