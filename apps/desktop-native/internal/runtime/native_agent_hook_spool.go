package runtime

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The provider runner and its fallback shell have separate queues, even when
// both processes belong to the same pane. Only the same account may recover it.
func (h *NativeAgentHooks) registerPane(kind string, key nativeTerminalKey, instance string, account *string) (string, []string, error) {
	scope, _ := json.Marshal([]any{key.pane, kind, instance, account})
	path := filepath.Join(h.tabSpool(key), fmt.Sprintf("%x", sha256.Sum256(scope)))
	token, env, err := h.register(kind)
	if err != nil {
		return "", nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.enabled {
		if err := os.MkdirAll(path, 0700); err != nil {
			delete(h.bindings, token)
			return "", nil, err
		}
	}
	h.bindings[token].spool = path
	return token, append(env, nativeHookPrefix+"SPOOL_DIR="+path), nil
}

func (h *NativeAgentHooks) tabSpool(key nativeTerminalKey) string {
	owner, _ := json.Marshal([]string{key.workspace, key.tab})
	return filepath.Join(h.root, "spool", fmt.Sprintf("%x", sha256.Sum256(owner)))
}

func (h *NativeAgentHooks) replay(token string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b := h.bindings[token]; h.enabled && b != nil {
		h.replayLocked(b)
	}
}

// Writers publish a complete record by rename. Removing a consumed record
// cannot truncate another CLI's concurrent append or a partially written event.
func (h *NativeAgentHooks) replayLocked(b *nativeHookBinding) {
	if b.spool == "" {
		return
	}
	entries, _ := os.ReadDir(b.spool)
	type record struct {
		path string
		at   time.Time
		kind string
	}
	var records []record
	now := time.Now()
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		path := filepath.Join(b.spool, entry.Name())
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > 7*24*time.Hour {
			_ = os.Remove(path)
			continue
		}
		kind, _, found := strings.Cut(entry.Name(), "-")
		if !found || !validNativeHookKind(kind) {
			continue
		}
		if info.Size() > 128<<10 || (b.kind != "" && b.kind != kind) {
			_ = os.Remove(path)
			continue
		}
		records = append(records, record{path, info.ModTime(), kind})
	}
	slices.SortStableFunc(records, func(a, b record) int { return a.at.Compare(b.at) })
	for i, r := range records {
		if i >= len(records)-1024 {
			f, err := os.Open(r.path)
			if err != nil {
				continue
			}
			raw, err := io.ReadAll(io.LimitReader(f, (128<<10)+1))
			_ = f.Close()
			if err != nil {
				continue
			}
			var data map[string]any
			if len(raw) <= 128<<10 && json.Unmarshal(raw, &data) == nil && data != nil {
				h.consumeLocked(b, r.kind, data, true)
			}
		}
		_ = os.Remove(r.path)
	}
}
