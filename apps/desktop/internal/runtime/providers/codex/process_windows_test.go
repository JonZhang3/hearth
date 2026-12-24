package codex

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
)

// Run as the app-server, the test binary starts a tool that outlives it.
func init() {
	switch os.Getenv("HEARTH_CODEX_TOOL_FIXTURE") {
	case "server":
		tool := exec.Command(os.Args[0])
		tool.Env = append(os.Environ(), "HEARTH_CODEX_TOOL_FIXTURE=tool")
		if tool.Start() != nil {
			os.Exit(2)
		}
		_ = json.NewEncoder(os.Stdout).Encode(Message{Method: "tool/started", Params: json.RawMessage(strconv.Itoa(tool.Process.Pid))})
		_, _ = os.Stdin.Read(make([]byte, 1))
		os.Exit(0)
	case "tool":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
}

// A tool must not continue changing Worktree files after its Provider session
// closes, including when its app-server leader exits before the tool does.
func TestCloseTerminatesOwnedToolTree(t *testing.T) {
	binary, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, leaderExits := range []bool{false, true} {
		t.Run(strconv.FormatBool(leaderExits), func(t *testing.T) {
			client, err := Start(providers.Launch{Path: binary}, t.TempDir(), append(os.Environ(), "HEARTH_CODEX_TOOL_FIXTURE=server"), nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(client.Close)
			var event Message
			select {
			case event = <-client.Events():
			case <-time.After(10 * time.Second):
				t.Fatal("tool did not start")
			}
			var pid uint32
			if err := json.Unmarshal(event.Params, &pid); err != nil {
				t.Fatalf("invalid tool: %s", event.Params)
			}
			tool, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, pid)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = windows.TerminateProcess(tool, 1); _ = windows.CloseHandle(tool) })
			if leaderExits {
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				if err := client.Notify(ctx, "exit", nil); err != nil {
					t.Fatal(err)
				}
			} else {
				client.Close()
			}
			if ended, _ := windows.WaitForSingleObject(tool, 6000); ended != windows.WAIT_OBJECT_0 {
				t.Fatal("tool kept running after its session ended")
			}
		})
	}
}
