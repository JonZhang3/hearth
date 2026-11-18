package runtime

import (
	"context"
	"errors"
	"log"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	"github.com/google/uuid"
)

type fileWatchState struct {
	references int
	workspace  string
	git        bool
	watches    []*mygo.FileWatcher
	cancel     context.CancelFunc
}

// AttachFileEvents connects the filesystem capability to the Runtime event bus;
// no native view or application event loop owns these subscriptions.
func (f *FileService) AttachFileEvents(events *RuntimeEventBus) {
	if events == nil {
		panic("File events require a Runtime owner")
	}
	f.fileEvents = events
}
func fileWatchExcluded(p string) bool {
	for _, part := range strings.Split(p, "/") {
		if fileExcluded(part) || slices.Contains([]string{"node_modules", "dist", "build", ".next", "target", ".venv", ".wrangler"}, part) {
			return true
		}
	}
	return false
}
func (f *FileService) Watch(ctx context.Context, id string, git bool) error {
	if f.fileEvents == nil {
		return errors.New("File events are unavailable")
	}
	key := "files:" + id
	if git {
		key = "git:" + id
	}
	f.watchMu.Lock()
	defer f.watchMu.Unlock()
	if f.watchContext.Err() != nil {
		return f.watchContext.Err()
	}
	if state := f.watches[key]; state != nil {
		state.references++
		return nil
	}
	root, err := f.root(id)
	if err != nil {
		return err
	}
	rootPath := root.Name()
	_ = root.Close()
	paths := []string{rootPath}
	if git {
		command := exec.CommandContext(ctx, "git", "-C", rootPath, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
		raw, err := command.Output()
		if err != nil {
			return err
		}
		paths = nil
		for _, p := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			if p != "" && !slices.Contains(paths, p) {
				paths = append(paths, p)
			}
		}
	}
	life, cancel := context.WithCancel(f.watchContext)
	state := &fileWatchState{references: 1, workspace: id, git: git, cancel: cancel}
	for _, p := range paths {
		options := mygo.FileWatchOptions{Recursive: true, Debounce: 100 * time.Millisecond, MaxDelay: 500 * time.Millisecond, MaxEntries: 100000, Ignore: func(p string, _ bool) bool { return fileWatchExcluded(p) }}
		if git {
			options.HintsOnly = true
			options.Ignore = func(p string, _ bool) bool {
				return slices.Contains([]string{"objects", "logs", "hooks", "lfs"}, strings.Split(p, "/")[0])
			}
		}
		// The SDK's native watch backend is independent of App.Run. Its
		// main-thread entry point pumps UI events, so Runtime always starts
		// filesystem IO on a worker and consumes Next there as well.
		type startedWatch struct {
			watch *mygo.FileWatcher
			err   error
		}
		ready := make(chan startedWatch, 1)
		go func() {
			watch, err := mygo.WatchFiles(life, filepath.Clean(p), options)
			ready <- startedWatch{watch, err}
		}()
		started := <-ready
		watcher, err := started.watch, started.err
		if err != nil {
			cancel()
			for _, started := range state.watches {
				_ = started.Close()
			}
			return err
		}
		state.watches = append(state.watches, watcher)
	}
	f.watches[key] = state
	if f.resources != nil {
		f.resources.RegisterFile(id, key, func(context.Context) error { f.stopWatch(key, true); return nil })
	}
	for _, watcher := range state.watches {
		go f.readWatch(life, state, watcher)
	}
	return nil
}
func (f *FileService) Unwatch(id string, git bool) {
	key := "files:" + id
	if git {
		key = "git:" + id
	}
	f.stopWatch(key, false)
}
func (f *FileService) stopWatch(key string, force bool) {
	f.watchMu.Lock()
	state := f.watches[key]
	if state == nil {
		f.watchMu.Unlock()
		return
	}
	state.references--
	if !force && state.references > 0 {
		f.watchMu.Unlock()
		return
	}
	delete(f.watches, key)
	f.watchMu.Unlock()
	state.cancel()
	for _, watcher := range state.watches {
		_ = watcher.Close()
		<-watcher.Done()
	}
	if f.resources != nil {
		f.resources.ReleaseFile(state.workspace, key)
	}
}
func (f *FileService) closeWatches() {
	f.cancelWatches()
	f.watchMu.Lock()
	keys := []string{}
	for key := range f.watches {
		keys = append(keys, key)
	}
	f.watchMu.Unlock()
	for _, key := range keys {
		f.stopWatch(key, true)
	}
}
func (f *FileService) readWatch(ctx context.Context, state *fileWatchState, watcher *mygo.FileWatcher) {
	for {
		batch, err := watcher.Next(ctx)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("Workspace file watch: %v", err)
			}
			return
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if state.git {
			_, err = f.fileEvents.Publish(c.RuntimeEvent{Type: "git.changed", GitChanged: &c.GitChangedEvent{Type: "git.changed", EventID: uuid.NewString(), CreatedAt: now, WorkspaceID: state.workspace, Origin: "watch"}})
		} else {
			changes := []c.FileChange{}
			overflow := false
			appendChange := func(p, change string, directory bool) {
				if p == "." {
					p = ""
				}
				if fileWatchExcluded(p) {
					return
				}
				copy := directory
				changes = append(changes, c.FileChange{RelativePath: p, Change: change, IsDirectory: &copy})
			}
			for _, change := range batch {
				switch change.Op {
				case mygo.FileHint:
					overflow = true
				case mygo.FileRename:
					appendChange(change.OldPath, "deleted", change.IsDir)
					appendChange(change.Path, "created", change.IsDir)
				case mygo.FileCreate:
					appendChange(change.Path, "created", change.IsDir)
				case mygo.FileRemove:
					appendChange(change.Path, "deleted", change.IsDir)
				default:
					appendChange(change.Path, "changed", change.IsDir)
				}
				if len(changes) > 5000 {
					overflow = true
					break
				}
			}
			if overflow {
				changes = []c.FileChange{}
			}
			if !overflow && len(changes) == 0 {
				continue
			}
			origin := "watch"
			_, err = f.fileEvents.Publish(c.RuntimeEvent{Type: "files.changed", FilesChanged: &c.FileChangedEvent{Type: "files.changed", EventID: uuid.NewString(), CreatedAt: now, WorkspaceID: state.workspace, Origin: &origin, Overflow: overflow, Changes: changes}})
		}
		if err != nil {
			log.Printf("Workspace file event: %v", err)
			return
		}
	}
}
