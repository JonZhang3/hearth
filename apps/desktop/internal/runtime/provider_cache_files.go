package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// providerSnapshotCacheFiles keeps each Provider's last probe result in
// caches/providers/<instance>.json so a restart can show it while the Provider
// is checked again. Every file is disposable: a missing or unreadable one is
// no cache.
type providerSnapshotCacheFiles struct {
	mu     sync.Mutex
	dir    string            // empty keeps the cache in memory only
	memory map[string][]byte // used when dir is empty
}

func newProviderSnapshotCacheFiles(dir string) *providerSnapshotCacheFiles {
	return &providerSnapshotCacheFiles{dir: dir, memory: map[string][]byte{}}
}

func (f *providerSnapshotCacheFiles) path(id string) (string, bool) {
	if !providerInstanceIDPattern.MatchString(id) {
		return "", false
	}
	return filepath.Join(f.dir, id+".json"), true
}

func (f *providerSnapshotCacheFiles) read(id string) []byte {
	if f.dir == "" {
		return f.memory[id]
	}
	path, ok := f.path(id)
	if !ok {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return raw
}

func (f *providerSnapshotCacheFiles) Get(id string) (*c.ProviderSnapshotCache, error) {
	f.mu.Lock()
	raw := f.read(id)
	f.mu.Unlock()
	if raw == nil {
		return nil, nil
	}
	value, err := c.ParseProviderSnapshotCache(raw)
	if err != nil || value.InstanceID != id {
		return nil, nil
	}
	return value, nil
}

// Save writes the cache only when it changed, so an unchanged periodic probe
// does not touch the disk.
func (f *providerSnapshotCacheFiles) Save(cache c.ProviderSnapshotCache) (*c.ProviderSnapshotCache, error) {
	raw, err := json.Marshal(cache)
	if err != nil {
		return nil, err
	}
	value, err := c.ParseProviderSnapshotCache(raw)
	if err != nil {
		return nil, err
	}
	if raw, err = json.Marshal(value); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if bytes.Equal(f.read(value.InstanceID), raw) {
		return value, nil
	}
	if f.dir == "" {
		f.memory[value.InstanceID] = raw
		return value, nil
	}
	path, ok := f.path(value.InstanceID)
	if !ok {
		return value, nil
	}
	if err := os.MkdirAll(f.dir, 0700); err != nil {
		return nil, err
	}
	temp, err := os.CreateTemp(f.dir, ".provider-cache-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	_, err = temp.Write(raw)
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temp.Name(), path)
	}
	if err != nil {
		return nil, err
	}
	return value, nil
}

func (f *providerSnapshotCacheFiles) Remove(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.memory, id)
	if path, ok := f.path(id); ok && f.dir != "" {
		_ = os.Remove(path)
	}
}

// Prune removes the caches of instances no longer configured.
func (f *providerSnapshotCacheFiles) Prune(configured []c.ProviderInstanceConfig) {
	keep := map[string]bool{}
	for _, config := range configured {
		keep[config.InstanceID] = true
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for id := range f.memory {
		if !keep[id] {
			delete(f.memory, id)
		}
	}
	if f.dir == "" {
		return
	}
	entries, err := os.ReadDir(f.dir)
	if errors.Is(err, os.ErrNotExist) || err != nil {
		return
	}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if ok && !keep[id] && entry.Type().IsRegular() {
			_ = os.Remove(filepath.Join(f.dir, entry.Name()))
		}
	}
}
