package app

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"slices"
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
	return l.load(ctx, p, force, false, "", read)
}

// LoadForNavigation preserves an active expand or reveal across watcher refreshes.
func (l *ExplorerDirectoryLoader) LoadForNavigation(ctx context.Context, p string, force bool, read func(context.Context) ([]c.DirectoryEntry, error)) ([]c.DirectoryEntry, uint64, error) {
	return l.load(ctx, p, force, true, "", read)
}

// LoadForDirectoryReveal refreshes a cached parent if it does not contain the
// requested child directory. Worktree changes can occur while watches are idle.
func (l *ExplorerDirectoryLoader) LoadForDirectoryReveal(ctx context.Context, parent, child string, read func(context.Context) ([]c.DirectoryEntry, error)) ([]c.DirectoryEntry, uint64, error) {
	return l.load(ctx, parent, false, true, child, read)
}

func (l *ExplorerDirectoryLoader) load(ctx context.Context, p string, force, retryRefresh bool, requiredDirectory string, read func(context.Context) ([]c.DirectoryEntry, error)) ([]c.DirectoryEntry, uint64, error) {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil, 0, context.Canceled
	}
	start := func(force bool) *explorerDirectoryLoad {
		flight := l.active[p]
		if force || flight == nil {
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
		return flight
	}
	if cached, ok := l.cache[p]; !force && ok && cached.revision == l.current[p] && (requiredDirectory == "" || slices.ContainsFunc(cached.entries, func(entry c.DirectoryEntry) bool {
		return entry.RelativePath == requiredDirectory && entry.Kind == "directory"
	})) {
		l.mu.Unlock()
		return cached.entries, cached.revision, nil
	}
	flight := start(force)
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
		// A refresh can be queued behind another subtree traversal. A live
		// waiter may start the replacement itself while the path is retained.
		if revision, retained := l.current[p]; retryRefresh && retained && revision == 0 && ctx.Err() == nil {
			flight = start(false)
			l.mu.Unlock()
			continue
		}
		l.mu.Unlock()
		return nil, 0, context.Canceled
	}
}

// Tracks includes a first read whose result is awaiting its UI-thread commit.
func (l *ExplorerDirectoryLoader) Tracks(p string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, tracked := l.current[p]
	return tracked
}
func (l *ExplorerDirectoryLoader) Current(p string, revision uint64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.closed && revision != 0 && l.current[p] == revision
}

// ExplorerSubtrees matches slash-separated paths against any selected root.
type ExplorerSubtrees map[string]bool

func (roots ExplorerSubtrees) Contains(p string) bool {
	for {
		if roots[p] {
			return true
		}
		i := strings.LastIndexByte(p, '/')
		if i < 0 {
			return roots[""]
		}
		p = p[:i]
	}
}

// InvalidateSubtrees retires every affected revision in one pass.
func (l *ExplorerDirectoryLoader) InvalidateSubtrees(roots ExplorerSubtrees) {
	l.invalidate(roots, false)
}

// RefreshSubtrees rejects stale results while allowing existing callers to
// finish their operation using a fresh read. Removal revokes that permission.
func (l *ExplorerDirectoryLoader) RefreshSubtrees(roots ExplorerSubtrees) {
	l.invalidate(roots, true)
}

func (l *ExplorerDirectoryLoader) invalidate(roots ExplorerSubtrees, refresh bool) {
	if len(roots) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for candidate := range l.current {
		if roots.Contains(candidate) {
			if refresh {
				l.current[candidate] = 0
			} else {
				delete(l.current, candidate)
			}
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
