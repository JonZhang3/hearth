package app

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"strings"
	"sync"
)

type explorerDirectoryLoad struct {
	revision uint64
	done     chan struct{}
	entries  []c.DirectoryEntry
	err      error
}
type explorerDirectoryCache struct {
	revision uint64
	entries  []c.DirectoryEntry
}

// ExplorerDirectoryLoader shares reads and admits writes by path revision. Old
// reads can finish, but cannot publish after refresh, removal or owner disposal.
type ExplorerDirectoryLoader struct {
	mu      sync.Mutex
	next    uint64
	current map[string]uint64
	active  map[string]*explorerDirectoryLoad
	cache   map[string]explorerDirectoryCache
	closed  bool
	ctx     context.Context
	cancel  context.CancelFunc
	commit  func(string, []c.DirectoryEntry, uint64)
}

func NewExplorerDirectoryLoader(commit func(string, []c.DirectoryEntry, uint64)) *ExplorerDirectoryLoader {
	ctx, cancel := context.WithCancel(context.Background())
	return &ExplorerDirectoryLoader{ctx: ctx, cancel: cancel, current: map[string]uint64{}, active: map[string]*explorerDirectoryLoad{}, cache: map[string]explorerDirectoryCache{}, commit: commit}
}
func (l *ExplorerDirectoryLoader) Load(ctx context.Context, p string, force bool, read func(context.Context) ([]c.DirectoryEntry, error)) ([]c.DirectoryEntry, uint64, error) {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil, 0, context.Canceled
	}
	flight := l.active[p]
	if force || flight == nil {
		if !force {
			if cached, ok := l.cache[p]; ok && cached.revision == l.current[p] {
				l.mu.Unlock()
				return cached.entries, cached.revision, nil
			}
		}
		l.next++
		flight = &explorerDirectoryLoad{revision: l.next, done: make(chan struct{})}
		l.current[p] = flight.revision
		l.active[p] = flight
		go func(f *explorerDirectoryLoad) {
			entries, err := read(l.ctx)
			l.mu.Lock()
			f.entries, f.err = entries, err
			current := !l.closed && l.current[p] == f.revision
			if current {
				delete(l.active, p)
				if err == nil {
					l.cache[p] = explorerDirectoryCache{f.revision, entries}
				}
			}
			l.mu.Unlock()
			if current && err == nil && l.commit != nil {
				l.commit(p, entries, f.revision)
			}
			close(f.done)
		}(flight)
	}
	l.mu.Unlock()
	for {
		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-l.ctx.Done():
			return nil, 0, context.Canceled
		case <-flight.done:
		}
		l.mu.Lock()
		if l.closed {
			l.mu.Unlock()
			return nil, 0, context.Canceled
		}
		if l.current[p] == flight.revision {
			l.mu.Unlock()
			return flight.entries, flight.revision, flight.err
		}
		if next := l.active[p]; next != nil && next != flight {
			flight = next
			l.mu.Unlock()
			continue
		}
		if cached, ok := l.cache[p]; ok && cached.revision == l.current[p] {
			l.mu.Unlock()
			return cached.entries, cached.revision, nil
		}
		l.mu.Unlock()
		return nil, 0, context.Canceled
	}
}
func (l *ExplorerDirectoryLoader) Current(p string, revision uint64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.closed && revision != 0 && l.current[p] == revision
}
func (l *ExplorerDirectoryLoader) InvalidateSubtree(p string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for candidate := range l.current {
		if p == "" || candidate == p || strings.HasPrefix(candidate, p+"/") {
			delete(l.current, candidate)
			delete(l.active, candidate)
			delete(l.cache, candidate)
		}
	}
}
func (l *ExplorerDirectoryLoader) LoadingPaths() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	paths := []string{}
	for p := range l.active {
		paths = append(paths, p)
	}
	return paths
}
func (l *ExplorerDirectoryLoader) Close() {
	l.mu.Lock()
	l.closed = true
	clear(l.active)
	clear(l.cache)
	clear(l.current)
	l.mu.Unlock()
	l.cancel()
}
