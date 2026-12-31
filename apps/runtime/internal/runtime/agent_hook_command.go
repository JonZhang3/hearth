package runtime

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
)

// AgentHookMode is the private subprocess entry for the hooks Claude, Codex
// and Antigravity run on Windows. It does what nativeCommandScript does elsewhere.
const AgentHookMode = "--agent-hook"

const (
	hookPayloadLimit = 128 << 10
	hookSpoolFiles   = 1024
	hookSpoolBytes   = 5 << 20
)

// RunAgentHook reports the event on standard input to the Runtime that started
// this Terminal, and leaves it in the Terminal's spool when that Runtime cannot
// take it. It reports no failure: that would disturb the agent's own work.
func RunAgentHook(kind string) {
	if kind == "claude" || kind == "antigravity" {
		fmt.Println("{}")
	}
	token, endpoint := os.Getenv(hookPrefix+"TOKEN"), os.Getenv(hookPrefix+"ENDPOINT")
	if token == "" || endpoint == "" || !validHookKind(kind) {
		return
	}
	payload, err := io.ReadAll(io.LimitReader(os.Stdin, hookPayloadLimit+1))
	if err != nil || len(payload) > hookPayloadLimit {
		return
	}
	if !postAgentHook(endpoint+"/hook/"+kind, token, payload) {
		spoolAgentHook(os.Getenv(hookPrefix+"SPOOL_DIR"), kind, payload)
	}
}

// postAgentHook tells whether the Runtime answered for good.
func postAgentHook(url, token string, payload []byte) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return false
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Hearth-Agent-Session-Token", token)
	// The user's proxy must not see the event.
	client := http.Client{
		Transport:     &http.Transport{DialContext: (&net.Dialer{Timeout: 250 * time.Millisecond}).DialContext},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	_ = response.Body.Close()
	code := response.StatusCode
	return code < 500 && code != http.StatusRequestTimeout && code != http.StatusTooManyRequests
}

func spoolAgentHook(dir, kind string, payload []byte) {
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) >= hookSpoolFiles {
		return
	}
	size := int64(len(payload))
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil {
			size += info.Size()
		}
	}
	if size > hookSpoolBytes {
		return
	}
	id := uuid.NewString()
	temporary := filepath.Join(dir, ".pending-"+id)
	if os.WriteFile(temporary, payload, 0600) != nil || os.Rename(temporary, filepath.Join(dir, kind+"-"+id)) != nil {
		_ = os.Remove(temporary)
	}
}
