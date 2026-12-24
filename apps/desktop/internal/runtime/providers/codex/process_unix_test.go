//go:build darwin || linux

package codex

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
)

// A tool must not continue changing Worktree files after its Provider session
// closes, including when its app-server leader exits before the tool does.
func TestCloseTerminatesOwnedToolGroup(t *testing.T) {
	for _, leaderExits := range []bool{false, true} {
		t.Run(strconv.FormatBool(leaderExits), func(t *testing.T) {
			root := t.TempDir()
			binary := filepath.Join(root, "provider")
			script := `#!/bin/sh
sh -c 'trap "" TERM; touch tool-ready; exec sleep 60' </dev/null 2>/dev/null &
child=$!
while [ ! -f tool-ready ]; do sleep 0.01; done
printf '{"method":"tool/started","params":%s}\n' "$child"
read line
exit 0
`
			if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			client, err := Start(providers.Launch{Path: binary}, root, os.Environ(), nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(client.Close)
			var event Message
			select {
			case event = <-client.Events():
			case <-time.After(5 * time.Second):
				t.Fatal("tool did not start")
			}
			var pid int
			if err := json.Unmarshal(event.Params, &pid); err != nil || pid <= 0 {
				t.Fatalf("invalid child: %s", event.Params)
			}
			if leaderExits {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				if err := client.Notify(ctx, "exit", nil); err != nil {
					t.Fatal(err)
				}
				select {
				case <-client.Done():
				case <-time.After(6 * time.Second):
					t.Fatal("leader exit did not clean up tool")
				}
			}
			client.Close()
			deadline := time.Now().Add(3 * time.Second)
			for toolRunning(pid) && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			if toolRunning(pid) {
				t.Fatal("owned tool survived Provider shutdown")
			}
		})
	}
}

func toolRunning(pid int) bool {
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return false
	}
	// An orphan can remain as a zombie until the host's init reaps it. It can no
	// longer execute actions; do not confuse reaping latency with a live tool.
	if data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
		if end := strings.LastIndex(string(data), ") "); end >= 0 {
			return !strings.HasPrefix(string(data)[end+2:], "Z ")
		}
	}
	return true
}

// A Provider that abandons its transport must not leave a Chat waiting forever,
// even if the process itself and a tool keep running.
func TestTransportEOFTerminatesServer(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "provider")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\ntrap '' TERM\nexec 1>&-\nsleep 60\n"), 0700); err != nil {
		t.Fatal(err)
	}
	client, err := Start(providers.Launch{Path: binary}, root, os.Environ(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	select {
	case <-client.Done():
	case <-time.After(6 * time.Second):
		t.Fatal("closed transport left session alive")
	}
}
