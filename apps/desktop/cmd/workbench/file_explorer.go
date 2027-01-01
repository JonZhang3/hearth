package main

import (
	"context"
	"errors"
	"fmt"

	"path"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/fileicons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type explorerState struct {
	autoSave    fileAutoSaveState
	mutations   map[explorerMutation]bool
	entryWrites int
	closing     bool
	draftTimers map[string]*time.Timer
	// activeWorktrees are those whose file trees are watched.
	activeWorktrees []string
	order           []string
	files           map[string]*fileView
	preferencePath  string
	visibility      map[string]app.ExplorerVisibility
	views           map[string]*explorerView
}
type explorerCopy struct{ worktree, path, kind string }
type explorerView struct {
	watchGeneration            uint64
	loader                     *app.ExplorerDirectoryLoader
	copied                     *explorerCopy
	gitTimer                   *time.Timer
	gitRefreshing, gitPending  bool
	gitLastEnded               time.Time
	gitEntries                 []c.ExplorerGitDecoration
	rowWidth, measuredSize     float32
	measuredFont               string
	rowsRevision, measuredRows uint64
	menus                      map[string]*u.ContextMenuState
	rootMenu                   u.ContextMenuState
	trashing                   bool

	worktree    string
	directories map[string][]c.DirectoryEntry
	// expanded belongs to viewID, the Chat view presenting this Worktree; the
	// directory listings are shared by every view.
	expanded map[string]bool
	viewID   string
	// beside tells that the view is one of another Worktree of the Project. It does not
	// keep then what is expanded here.
	beside          bool
	savedExpanded   []string
	expandedTimer   *time.Timer
	loading         map[string]uint64
	revision        uint64
	expansion       uint64
	cancelExpansion context.CancelFunc
	cancelRefresh   context.CancelFunc
	pendingRefresh  app.ExplorerSubtrees
	revealKey       string
	cancelReveal    context.CancelFunc
	visibility      app.ExplorerVisibility
	rows            []app.ExplorerRow
	dirty           bool
	list            n.ListState
	selected        int
	toolbarMenu     u.ContextMenuState
	contextPath     string
	edit            *explorerEdit
	// dropInto is the folder that takes the files dragged over the list.
	dropInto     *string
	trash        *c.DirectoryEntry
	trashDialog  u.DialogState
	trashOpen    bool
	git          map[string]c.ExplorerGitDecoration
	watchStarted bool
	watchFailed  bool // Tried again once watchEpoch is over.
	watchEpoch   uint64
	cancel       context.CancelFunc
}
type explorerEdit struct {
	hadFocus                      bool
	parent, kind, original, value string
	focus, invalid, pending       bool
}

// explorerView is the file tree of the presented view's own Worktree.
func (d *desktop) explorerView() *explorerView {
	if d.data.Session == nil {
		return nil
	}
	return d.explorerViewOf(d.data.Session.WorktreeID)
}

// panelExplorerView is the file tree of the folder that the Files panel shows. While that
// is a repository without a checkout, the view's own stands in for it.
func (d *desktop) panelExplorerView() *explorerView {
	if folder, ok := d.panelFolder(false); ok && folder.worktree != "" {
		return d.explorerViewOf(folder.worktree)
	}
	return d.explorerView()
}

// explorerViewOf is the file tree of a Worktree that the presented view can show.
func (d *desktop) explorerViewOf(id string) *explorerView {
	if d.data.Session == nil {
		return nil
	}
	if d.explorer.views == nil {
		d.explorer.views = map[string]*explorerView{}
	}
	if v := d.explorer.views[id]; v != nil {
		if i := slices.Index(d.explorer.order, id); i >= 0 && i != len(d.explorer.order)-1 {
			d.explorer.order = append(slices.Delete(d.explorer.order, i, i+1), id)
		}
		d.presentExplorerView(v, d.data.Session)
		return v
	}
	v := &explorerView{worktree: id, directories: map[string][]c.DirectoryEntry{}, expanded: map[string]bool{}, loading: map[string]uint64{}, visibility: app.ExplorerVisibility{ShowDotfiles: true, ShowIgnoredFiles: true}, selected: -1, dirty: true, git: map[string]c.ExplorerGitDecoration{}}
	v.loader = app.NewExplorerDirectoryLoader(func(p string, entries []c.DirectoryEntry, revision uint64) {
		mygo.RunOnMain(func() {
			if d.explorer.views[v.worktree] != v || !v.loader.Current(p, revision) {
				return
			}
			v.directories[p] = entries
			v.dirty = true
			d.window.Invalidate()
		})
	})
	d.readExplorerVisibility(v)
	d.presentExplorerView(v, d.data.Session)
	d.explorer.views[id] = v
	d.explorer.order = append(d.explorer.order, id)
	if len(d.explorer.order) > 12 {
		old := d.explorer.order[0]
		d.explorer.order = d.explorer.order[1:]
		if previous := d.explorer.views[old]; previous != nil {
			d.stopExplorerView(previous)
			previous.loader.Close()
			delete(d.explorer.views, old)
		}
	}
	// A missing or removed checkout has nothing to list; reading it would
	// only surface a failure toast every time its Chat is opened.
	if d.worktreeBrowsable(id) {
		d.loadExplorerDirectory(v, "", false)
	}
	return v
}

// worktreeAvailable reports whether a Worktree's checkout can be read. An
// unknown Worktree is assumed readable until the Project list says otherwise.
func (d *desktop) worktreeAvailable(id string) bool {
	_, w := d.worktreeByID(id)
	return w == nil || w.Availability == "available"
}

// explorerError replaces the one shown before: one cause often fails several
// directories at once.
func (d *desktop) explorerError(title string, err error) {
	if err != nil {
		d.toastFailure("file-explorer", title, d.tr.ExplainError(err, "userErrors.files"))
	}
}

// explorerReadError is explorerError for what Hearth reads by itself. A host that
// is out of reach is shown in the window already.
func (d *desktop) explorerReadError(worktree, title string, err error) {
	if !d.sshOutOfReach(worktree) {
		d.explorerError(title, err)
	}
}

func (d *desktop) loadExplorerDirectory(v *explorerView, p string, force bool) {
	if _, exists := v.loading[p]; exists && !force {
		return
	}
	if _, exists := v.directories[p]; exists && !force {
		return
	}
	v.revision++
	token := v.revision
	v.loading[p] = token
	go func() {
		_, revision, err := v.loader.Load(context.Background(), p, force, func(ctx context.Context) ([]c.DirectoryEntry, error) {
			return d.client.ListDirectory(ctx, v.worktree, p)
		})
		mygo.RunOnMain(func() {
			if d.explorer.views[v.worktree] != v || v.loading[p] != token {
				return
			}
			delete(v.loading, p)
			if errors.Is(err, context.Canceled) {
				return
			}
			if err != nil {
				d.explorerReadError(v.worktree, d.tr.ErrorTitlesReadFolder(), err)
			} else if v.loader.Current(p, revision) {
				v.dirty = true
			}
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) refreshExplorer(v *explorerView, subtrees ...string) {
	if v.pendingRefresh == nil {
		v.pendingRefresh = app.ExplorerSubtrees{}
	}
	if len(subtrees) == 0 {
		v.pendingRefresh = app.ExplorerSubtrees{"": true}
	} else {
		// Reject stale first reads immediately, even when the traversal that
		// will replace them is queued behind another batch.
		changed := app.ExplorerSubtrees{}
		for _, p := range subtrees {
			changed[p] = true
			if !v.pendingRefresh.Contains(p) {
				v.pendingRefresh[p] = true
			}
		}
		v.loader.RefreshSubtrees(changed)
	}
	if v.cancelRefresh == nil {
		d.startExplorerRefresh(v)
	}
}

// startExplorerRefresh drains one batch. New hints accumulate separately until
// this traversal has reached its deepest requested directories.
func (d *desktop) startExplorerRefresh(v *explorerView) {
	roots := v.pendingRefresh
	v.pendingRefresh = nil
	ctx, cancel := context.WithCancel(context.Background())
	v.cancelRefresh = cancel

	wanted := map[string]bool{"": true}
	for p := range v.directories {
		wanted[p] = true
	}
	for p, open := range v.expanded {
		if open {
			wanted[p] = true
		}
	}
	for _, p := range v.loader.LoadingPaths() {
		wanted[p] = true
	}
	for p := range v.loading {
		wanted[p] = true
	}
	for p := range roots {
		wanted[p] = true
	}
	d.refreshExplorerGit(v)
	go func() {
		defer cancel()
		// Only paths owned at refresh start are candidates for removal. Ancestors
		// used to reach a selected root do not widen the cleanup scope.
		children := map[string][]string{}
		for p := range wanted {
			if p == "" {
				continue
			}
			if !roots.Contains(p) {
				delete(wanted, p)
				continue
			}
			parent := app.ExplorerParent(p)
			children[parent] = append(children[parent], p)
		}
		for root := range roots {
			for p := app.ExplorerParent(root); p != ""; p = app.ExplorerParent(p) {
				wanted[p] = true
			}
		}
		missing := map[string]uint64{}

		// Revalidate parents before descendants. Removed directories must not
		// be recursively re-read or restored by a stale refresh snapshot.
		pending := []string{""}
		var failure error
		for len(pending) != 0 && ctx.Err() == nil {
			jobs := make(chan string)
			next := []string{}
			var mu sync.Mutex
			var wg sync.WaitGroup
			for worker := 0; worker < min(6, len(pending)); worker++ {
				wg.Go(func() {
					for p := range jobs {
						entries, revision, err := v.loader.Load(ctx, p, true, func(readContext context.Context) ([]c.DirectoryEntry, error) {
							return d.client.ListDirectory(readContext, v.worktree, p)
						})
						mu.Lock()
						if err != nil {
							if !errors.Is(err, context.Canceled) {
								failure = errors.Join(failure, err)
							}
						} else {
							for _, child := range children[p] {
								missing[child] = revision
							}
							for _, entry := range entries {
								if entry.Kind == "directory" && wanted[entry.RelativePath] {
									delete(missing, entry.RelativePath)
									next = append(next, entry.RelativePath)
								}
							}
						}
						mu.Unlock()
					}
				})
			}
			for _, p := range pending {
				if ctx.Err() != nil {
					break
				}
				jobs <- p
			}
			close(jobs)
			wg.Wait()
			pending = next
		}
		mygo.RunOnMain(func() {
			if ctx.Err() != nil || d.explorer.views[v.worktree] != v {
				return
			}
			v.cancelRefresh = nil
			purge := app.ExplorerSubtrees{}
			for p, revision := range missing {
				if !v.pendingRefresh.Contains(p) && v.loader.Current(app.ExplorerParent(p), revision) {
					purge[p] = true
				}
			}
			d.purgeExplorerSubtrees(v, purge)
			d.explorerReadError(v.worktree, d.tr.ErrorTitlesReadFolder(), failure)
			if len(v.pendingRefresh) != 0 {
				d.startExplorerRefresh(v)
			}
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) refreshExplorerGit(v *explorerView) {
	if !d.explorerGitEnabled(v.worktree) {
		v.gitEntries = nil
		v.git = map[string]c.ExplorerGitDecoration{}
		return
	}
	v.gitPending = true
	d.scheduleExplorerGit(v)
}
func (d *desktop) scheduleExplorerGit(v *explorerView) {
	if !v.gitPending || v.gitRefreshing || v.gitTimer != nil || !v.watchStarted {
		return
	}
	if !v.gitLastEnded.IsZero() && d.window != nil && (!d.window.IsVisible() || d.window.IsMinimized()) {
		return
	}
	delay := time.Duration(0)
	if !v.gitLastEnded.IsZero() {
		delay = max(125*time.Millisecond, time.Until(v.gitLastEnded.Add(3*time.Second)))
	}
	v.gitTimer = time.AfterFunc(delay, func() {
		mygo.RunOnMain(func() {
			v.gitTimer = nil
			if d.explorer.views[v.worktree] != v || !v.watchStarted {
				return
			}
			v.gitPending = false
			v.gitRefreshing = true
			go func() {
				entries, err := d.client.ExplorerDecorations(context.Background(), v.worktree)
				mygo.RunOnMain(func() {
					v.gitRefreshing = false
					v.gitLastEnded = time.Now()
					if d.explorer.views[v.worktree] != v {
						return
					}
					if err == nil {
						v.gitEntries = entries
						d.rebuildExplorerGit(v)
					}
					d.scheduleExplorerGit(v)
					d.window.Invalidate()
				})
			}()
		})
	})
}
func (d *desktop) toggleExplorer(v *explorerView, p string) {
	if v.expanded[p] {
		if v.cancelReveal != nil {
			v.cancelReveal()
		}
		v.expanded[p] = false
		v.expansion++
		if v.cancelExpansion != nil {
			v.cancelExpansion()
		}
	} else {
		v.expanded[p] = true
		d.loadExplorerDirectory(v, p, false)
	}
	v.dirty = true
}
func (d *desktop) collapseExplorer(v *explorerView, p string) {
	if v.cancelReveal != nil {
		v.cancelReveal()
	}
	v.expansion++
	if v.cancelExpansion != nil {
		v.cancelExpansion()
	}
	app.CollapseExplorerSubtree(v.expanded, p)
	v.dirty = true
	d.focusExplorerPath(v, p)
}
func (d *desktop) focusExplorerPath(v *explorerView, p string) {
	d.projectExplorer(v)
	for i, r := range v.rows {
		if r.Key == p {
			v.selected = i
			v.list.ScrollIntoView(i)
			return
		}
	}
	v.selected = -1
}
func (d *desktop) projectExplorer(v *explorerView) {
	if !v.dirty {
		return
	}
	var parent *string
	kind := ""
	if v.edit != nil && v.edit.original == "" {
		parent = &v.edit.parent
		kind = v.edit.kind
	}
	key := ""
	if v.selected >= 0 && v.selected < len(v.rows) {
		key = v.rows[v.selected].Key
	}
	v.rows = app.ProjectExplorerRows(v.directories, v.expanded, v.visibility, parent, kind)
	v.selected = -1
	for i, r := range v.rows {
		if r.Key == key {
			v.selected = i
			break
		}
	}
	v.dirty = false
	v.rowsRevision++
	d.rebuildExplorerGit(v)
	d.saveExplorerExpanded(v)
}

// presentExplorerView shows the expansion the presented Chat view saved. The
// directories it reopens load like any expanded directory.
func (d *desktop) presentExplorerView(v *explorerView, session *c.ChatView) {
	if session == nil || v.viewID == session.ViewID {
		return
	}
	if v.expandedTimer != nil {
		v.expandedTimer.Stop()
		v.expandedTimer = nil
	}
	v.viewID, v.beside = session.ViewID, session.WorktreeID != v.worktree
	if v.beside {
		return
	}
	v.savedExpanded = slices.Clone(session.Sidebar.ExplorerExpanded)
	v.expanded = map[string]bool{}
	for _, dir := range v.savedExpanded {
		v.expanded[dir] = true
		if v.loader != nil {
			d.loadExplorerDirectory(v, dir, false)
		}
	}
	v.expansion++
	v.dirty = true
}

// saveExplorerExpanded writes the presented view's expansion back to it a
// moment after it settles, so a burst of toggles costs one write.
func (d *desktop) saveExplorerExpanded(v *explorerView) {
	expanded := make([]string, 0, len(v.expanded))
	for dir, open := range v.expanded {
		if open && dir != "" {
			expanded = append(expanded, dir)
		}
	}
	slices.Sort(expanded)
	if len(expanded) > c.MaxExplorerExpanded {
		expanded = expanded[:c.MaxExplorerExpanded]
	}
	if slices.Equal(expanded, v.savedExpanded) || v.viewID == "" || v.beside {
		return
	}
	v.savedExpanded = expanded
	if v.expandedTimer != nil {
		v.expandedTimer.Stop()
	}
	worktree, view := v.worktree, v.viewID
	v.expandedTimer = time.AfterFunc(400*time.Millisecond, func() {
		mygo.RunOnMain(func() {
			if d.explorer.views[worktree] != v || v.viewID != view {
				return
			}
			v.expandedTimer = nil
			d.changeChatView(worktree, func(current *c.ChatView) (*c.ChatView, error) {
				if current.ViewID != view || slices.Equal(current.Sidebar.ExplorerExpanded, expanded) {
					return current, nil
				}
				next := *current
				next.Sidebar.ExplorerExpanded = expanded
				return &next, nil
			})
		})
	})
}
func explorerHighCost(p string) bool {
	for _, s := range strings.Split(p, "/") {
		if slices.Contains([]string{"node_modules", "vendor", "Pods", ".venv", "venv", ".gradle", ".dart_tool", "target", ".next", ".nuxt", ".svelte-kit", ".angular", ".wrangler", "dist", "build", "out", "coverage", "DerivedData"}, s) {
			return true
		}
	}
	return false
}
func (d *desktop) expandExplorer(v *explorerView, p string) {
	v.expansion++
	generation := v.expansion
	if v.cancelExpansion != nil {
		v.cancelExpansion()
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.cancelExpansion = cancel
	visibility := v.visibility
	go func() {
		pending := []string{p}
		for len(pending) > 0 && ctx.Err() == nil {
			var mu sync.Mutex
			next := []string{}
			batch := map[string][]c.DirectoryEntry{}
			var failure error
			jobs := make(chan string)
			var wg sync.WaitGroup
			for worker := 0; worker < min(6, len(pending)); worker++ {
				wg.Go(func() {
					for dir := range jobs {
						entries, _, err := v.loader.LoadForNavigation(ctx, dir, true, func(readContext context.Context) ([]c.DirectoryEntry, error) {
							return d.client.ListDirectory(readContext, v.worktree, dir)
						})
						mu.Lock()
						if err != nil {
							if !errors.Is(err, context.Canceled) {
								failure = err
							}
						} else {
							batch[dir] = entries
							for _, e := range entries {
								if e.Kind == "directory" && !explorerHighCost(e.RelativePath) && (visibility.ShowDotfiles || !strings.HasPrefix(e.Name, ".")) && (visibility.ShowIgnoredFiles || !e.Ignored) {
									next = append(next, e.RelativePath)
								}
							}
						}
						mu.Unlock()
					}
				})
			}
			for _, dir := range pending {
				if ctx.Err() != nil {
					break
				}
				jobs <- dir
			}
			close(jobs)
			wg.Wait()
			done := make(chan struct{})
			mygo.RunOnMain(func() {
				defer close(done)
				if d.explorer.views[v.worktree] != v || generation != v.expansion || ctx.Err() != nil {
					return
				}
				for dir, entries := range batch {

					if dir != "" {
						v.expanded[dir] = true
					}
					for _, e := range entries {
						if e.Kind == "directory" && (explorerHighCost(p) || explorerHighCost(e.RelativePath) || !visibility.ShowDotfiles && strings.HasPrefix(e.Name, ".") || !visibility.ShowIgnoredFiles && e.Ignored) {
							app.CollapseExplorerSubtree(v.expanded, e.RelativePath)
						}
					}
				}
				v.dirty = true
				d.explorerReadError(v.worktree, d.tr.ErrorTitlesReadFolder(), failure)
				d.window.Invalidate()
			})
			select {
			case <-done:
			case <-ctx.Done():
				return
			}
			if explorerHighCost(p) {
				return
			}
			pending = next
		}
	}()
}

// cancelExplorerExpansion prevents a previous visibility policy from reopening hidden directories.
func (d *desktop) cancelExplorerExpansion(v *explorerView) {
	v.expansion++
	if v.cancelExpansion != nil {
		v.cancelExpansion()
		v.cancelExpansion = nil
	}
}
func (d *desktop) startExplorerEdit(v *explorerView, parent, kind, original string) {
	if v.edit != nil && v.edit.pending {
		return
	}
	v.edit = &explorerEdit{parent: parent, kind: kind, original: original, focus: true}
	if original != "" {
		v.edit.value = path.Base(original)
	} else if parent != "" {
		v.expanded[parent] = true
		d.loadExplorerDirectory(v, parent, false)
	}
	v.dirty = true
}
func (d *desktop) submitExplorerEdit(v *explorerView) {
	e := v.edit
	if e == nil || e.pending || d.resourceRestartActive() {
		return
	}
	name := strings.TrimSpace(e.value)
	if e.original != "" && name == path.Base(e.original) {
		v.edit = nil
		v.dirty = true
		return
	}
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") || len(utf16.Encode([]rune(name))) > 255 {
		e.invalid = true
		d.toasts.Show(u.ToastError, d.tr.FileExplorerInvalidName(), u.ToastOptions{})
		return
	}

	e.pending = true
	method := "files.createEntry"
	var waits []<-chan struct{}
	var unlock func()
	if e.original != "" {
		method = "files.renameEntry"
		waits, unlock = d.lockExplorerMutation(v.worktree, e.original)
		if unlock == nil {
			e.pending = false
			return
		}
	} else {
		d.explorer.entryWrites++
	}
	input := c.FileRequest{WorktreeID: v.worktree, ParentRelativePath: e.parent, RelativePath: e.original, Name: name, Kind: e.kind}
	d.runCloseWork(func() {
		for _, done := range waits {
			<-done
		}
		result, err := d.client.FileMutation(context.Background(), method, input)
		mygo.RunOnMain(func() {
			if unlock == nil {
				d.explorer.entryWrites--
			} else if err == nil && result.PreviousRelativePath != "" {
				d.reconcileExplorerRename(v, result.PreviousRelativePath, result.RelativePath, unlock)
			} else {
				unlock()
			}
			e.pending = false
			if v.edit != e {
				d.refreshExplorer(v)
				d.window.Invalidate()
				return
			}
			if err != nil {
				e.invalid = true
				e.focus = true
				e.hadFocus = false
				title := d.tr.ErrorTitlesCreateEntry()
				if e.original != "" {
					title = d.tr.ErrorTitlesRenameEntry()
				}
				d.explorerError(title, err)
			} else {
				v.edit = nil
				v.dirty = true
				d.loadExplorerDirectory(v, e.parent, true)
				message := d.tr.FileExplorerRenamed()
				if e.original == "" {
					message = d.tr.FileExplorerFolderCreated()
					if e.kind == "file" {
						message = d.tr.FileExplorerFileCreated()
						d.openExplorerFile(v, result.RelativePath)
					}
				}
				d.toasts.Show(u.ToastSuccess, message, u.ToastOptions{})
			}
			d.window.Invalidate()
		})
	})
}
func (d *desktop) renderFileExplorer(ctx *n.Context, v *explorerView) {
	t, tr := d.theme, d.tr
	if d.rightSidebarVisible() {
		d.revealExplorerPath(v, "", nil)
	}
	d.projectExplorer(v)
	if v.edit != nil && v.edit.focus {
		for i, row := range v.rows {
			if row.Create || v.edit.original != "" && row.Key == v.edit.original {
				v.list.ScrollIntoView(i)
				break
			}
		}
	}
	v.list.KeepOffset = true
	v.list.MenuKeepsSelection = true
	v.list.Selected = &v.selected
	v.list.Key = func(i int) any { return v.rows[i].Key }
	// Source navigation skips the inline creation row and has no typeahead.
	v.list.Label = nil
	for _, key := range []n.Key{n.KeyUp, n.KeyDown, n.KeyHome, n.KeyEnd} {
		if !v.list.Shortcut(ctx, 0, key) {
			continue
		}
		index, step := v.selected, 1
		switch key {
		case n.KeyUp:
			index--
			step = -1
		case n.KeyDown:
			index++
		case n.KeyHome:
			index = 0
		case n.KeyEnd:
			index = len(v.rows) - 1
			step = -1
		}
		index = max(0, min(index, len(v.rows)-1))
		for index >= 0 && index < len(v.rows) && v.rows[index].Create {
			index += step
		}
		if index >= 0 && index < len(v.rows) {
			v.selected = index
			v.list.ScrollIntoView(index)
		}
	}
	n.Column(ctx).Fill().MinWidth(0).Children(func() {
		n.Row(ctx).Height(36).Shrink(0).FillWidth().BorderWidth(0, 0, 1, 0).BorderColor(t.Tokens.Color("edge")).Padding(0, 8).AlignItems(n.Center).Children(func() {
			n.Row(ctx).Grow(1).MinWidth(0).Children(func() {
				if !d.panelFolderSwitch(ctx, false) {
					n.Text(ctx, c.HostPathName(d.chatWorktreePath(v.worktree))).MinWidth(0).SingleLine().FontSize(t.CaptionFontSize()).FontWeight(500)
				}
			})
			for _, action := range []struct{ id, label, icon string }{{"file", tr.FileExplorerNewFile(), "FileAddIcon"}, {"directory", tr.FileExplorerNewFolder(), "FolderAddIcon"}, {"collapse", tr.FileExplorerCollapseAll(), "UnfoldLessIcon"}} {
				if t.Button(ctx, u.ButtonOptions{Label: action.label, Variant: u.ButtonGhost, Size: "icon-sm", Children: func() { n.Icon(ctx, icons.Get(action.icon, false)).Size(16, 16) }}).Clicked() {
					if action.id == "collapse" {
						d.collapseExplorer(v, "")
					} else {
						d.startExplorerEdit(v, "", action.id, "")
					}
				}
			}
			more := t.Button(ctx, u.ButtonOptions{Label: tr.FileExplorerMoreActions(), Variant: u.ButtonGhost, Size: "icon-sm", Popup: n.PopupMenu, Children: func() { n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(16, 16) }})
			actions := []u.ContextMenuAction{{ID: "dotfiles", Label: tr.FileExplorerShowDotfiles(), Checked: &v.visibility.ShowDotfiles}, {ID: "ignored", Label: tr.FileExplorerShowGitIgnoredFiles(), Checked: &v.visibility.ShowIgnoredFiles}, {}, {ID: "refresh", Label: tr.FileExplorerRefresh(), Icon: "Refresh01Icon"}}
			actions = append(actions[:3], append(d.worktreeOpenInActions(v.worktree), actions[3:]...)...)
			v.toolbarMenu.Width = 256
			if action := t.ContextMenu(ctx, &v.toolbarMenu, more, explorerMenuIcons(actions)); action != "" {
				switch action {
				case "dotfiles":
					d.cancelExplorerExpansion(v)
					v.visibility.ShowDotfiles = !v.visibility.ShowDotfiles
				case "ignored":
					d.cancelExplorerExpansion(v)
					v.visibility.ShowIgnoredFiles = !v.visibility.ShowIgnoredFiles
				case "refresh":
					d.refreshExplorer(v)
				default:
					d.explorerAction(v, nil, action)
				}
				v.dirty = true
				d.writeExplorerVisibility(v)
			}
		})
		// Selection in the source tree is a neutral focus surface, never the
		// platform accent. Scope this to the list, preserving text selection/focus.
		listTheme := *ctx.Theme()
		listTheme.Accent = n.Transparent
		listTheme.SurfaceHover = n.Transparent
		listTheme.AccentHover = listTheme.Accent
		listTheme.AccentPressed = listTheme.Accent
		listTheme.InactiveAccent = listTheme.Accent
		listTheme.AccentText = t.Tokens.Color("foreground")
		ctx.SetTheme(&listTheme)
		list := n.List(ctx.Key(v.worktree+":file-tree"), &v.list, len(v.rows)).Role(n.RoleTree).Label(tr.ViewFiles()).Grow(1).MinHeight(0).FillWidth().Padding(4).RowWidth(d.explorerRowWidth(ctx, v))
		var dropInto *string
		list.Rows(func(r n.ListRow) {
			row := v.rows[r.Index]
			rc := r.Context
			wrapper := r.Element().Label(row.Entry.Name).Background(n.Transparent).TextColor(t.Tokens.Color("foreground")).Level(row.Depth+1).Padding(0, 0, 0, float32(row.Depth)*16)
			editing := v.edit != nil && (row.Create || v.edit.original == row.Key)
			wrapper.Cursor(t.ActionCursor(editing))
			if row.Entry.Kind == "directory" && !editing {
				wrapper.Role(n.RoleTreeItem).Expanded(v.expanded[row.Key])
				if open, requested := wrapper.ExpansionRequest(); requested && open != v.expanded[row.Key] {
					d.toggleExplorer(v, row.Key)
					rc.Invalidate()
				}
			} else {
				wrapper.Role(n.RoleRow)
			}
			padding := float32(28)
			if row.Entry.Kind == "directory" || row.Create && v.edit != nil && v.edit.kind == "directory" {
				padding = 10
			}
			e := n.Row(rc).Key(row.Key).Height(32).FillWidth().Padding(4, 10, 4, padding).Gap(4).Radius(u.RadiusLG).AlignItems(n.Center)

			fill := t.Tokens.Color("background")
			if e.Hovered() || v.selected == r.Index {
				fill = t.Tokens.Color("state-hover")
			}
			if menu := v.menus[row.Key]; menu != nil && menu.Open {
				fill = t.Tokens.Color("state-selected")
			}
			if !rc.Preferences().ReduceMotion {
				fill = e.AnimateColor("row-fill", fill, t.Tokens.Animation("motion-base", "easing-standard"))
			}
			e.Background(fill)
			e.Children(func() {
				dir := row.Entry.Kind == "directory" || row.Create && v.edit != nil && v.edit.kind == "directory"
				if dir {
					arrow := n.Box(rc).Size(16, 16).Shrink(0)
					arrow.Children(func() {
						if row.Entry.Kind == "directory" {
							rotation := float32(-90)
							if v.expanded[row.Key] {
								rotation = 0
							}
							n.Icon(rc, icons.Get("ArrowDown01Icon", true)).Size(16, 16).Rotate(rotation).TextColor(t.Tokens.Color("icon"))
						}
					})
				}
				if dir {
					icon := "Folder01Icon"
					if v.expanded[row.Key] {
						icon = "FolderOpenIcon"
					}
					iconColor := t.Tokens.Color("icon")
					if row.Entry.Ignored {
						iconColor = t.Tokens.Color("faint-foreground")
					}
					n.Icon(rc, icons.Get(icon, false)).Size(16, 16).Shrink(0).TextColor(iconColor)
				} else if editing {
					n.Icon(rc, icons.Get("File01Icon", false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon"))
				} else {
					fileicons.Draw(rc, row.Key, t.Tokens.Dark)
				}
				if v.edit != nil && (row.Create || v.edit.original == row.Key) {
					d.explorerInput(rc, v)
				} else {
					color := t.Tokens.Color("foreground")
					if row.Entry.Ignored {
						color = t.Tokens.Color("faint-foreground")
					}
					dec := v.git[row.Key]
					if dec.Status != "" {
						color = t.Tokens.Color(explorerGitColor(dec))
					}
					n.Text(rc, row.Entry.Name).SingleLine().TextColor(color)
					n.Box(rc).Grow(1)
					if dec.Status != "" {
						label := dec.Status
						if dec.Area == "untracked" {
							label = "U"
						}
						n.Text(rc, label).Width(16).SingleLine().TextColor(color).FontSize(t.CaptionFontSize()).FontFeatures("tnum")
					}
				}
			})
			if wrapper.Clicked() && !row.Create && !editing {
				v.selected = r.Index
				if row.Entry.Kind == "directory" {
					d.toggleExplorer(v, row.Key)
				} else {
					d.openExplorerFile(v, row.Key)
				}
			}
			if d.explorerIsRemote(v) {
				folder := row.Parent
				if row.Entry.Kind == "directory" && !row.Create {
					folder = row.Key
				}
				if wrapper.FileDragOver() {
					dropInto = &folder
				}
				if v.dropInto != nil && *v.dropInto != "" && (row.Key == *v.dropInto || strings.HasPrefix(row.Key, *v.dropInto+"/")) {
					e.Background(t.Tokens.Color("state-selected"))
				}
				d.startUpload(v.worktree, folder, wrapper.DroppedFiles(), nil)
			}
			d.explorerRowContext(rc, v, wrapper, row)
		})
		t.Apply(ctx)
		if v.list.Shortcut(ctx, 0, n.KeyRight) && v.selected >= 0 && v.selected < len(v.rows) {
			row := v.rows[v.selected]
			if row.Entry.Kind == "directory" {
				if !v.expanded[row.Key] {
					d.toggleExplorer(v, row.Key)
				} else if v.selected+1 < len(v.rows) && v.rows[v.selected+1].Depth > row.Depth {
					v.selected++
					v.list.ScrollIntoView(v.selected)
				}
			}
		}
		if v.list.Shortcut(ctx, 0, n.KeyLeft) && v.selected >= 0 && v.selected < len(v.rows) {
			row := v.rows[v.selected]
			if v.expanded[row.Key] {
				d.toggleExplorer(v, row.Key)
			} else {
				d.focusExplorerPath(v, row.Parent)
			}
		}
		if list.Submitted() && ctx.KeyDown(n.KeyEnter) && v.selected >= 0 && v.selected < len(v.rows) {
			row := v.rows[v.selected]
			if row.Entry.Kind == "directory" {
				d.toggleExplorer(v, row.Key)
			} else {
				d.openExplorerFile(v, row.Key)
			}
		}
		if d.explorerIsRemote(v) {
			if list.FileDragOver() {
				dropInto = new(string)
			}
			if dropInto != nil && *dropInto == "" {
				list.Border(1, t.Tokens.Color("primary"))
			}
			if changed := (dropInto == nil) != (v.dropInto == nil) || dropInto != nil && *dropInto != *v.dropInto; changed {
				v.dropInto = dropInto
				ctx.Invalidate()
			}
			d.startUpload(v.worktree, "", list.DroppedFiles(), nil)
		}
		if action := t.SecondaryContextMenu(ctx, &v.rootMenu, list, d.explorerActions(v, nil)); action != "" {
			d.explorerAction(v, nil, action)
		}
		if v.edit == nil && v.selected >= 0 && v.selected < len(v.rows) {
			row := v.rows[v.selected]
			if v.list.Shortcut(ctx, 0, n.KeyF2) && row.Entry.Kind != "symlink" {
				d.startExplorerEdit(v, row.Parent, row.Entry.Kind, row.Key)
			}
		}

		d.explorerTrashDialog(ctx, v)
	})
}
func explorerGitColor(e c.ExplorerGitDecoration) string {
	if e.Area == "untracked" || e.Status == "A" {
		return "git-added"
	}
	switch e.Status {
	case "D":
		return "git-deleted"
	case "R", "C":
		return "git-renamed"
	case "U":
		return "git-conflict"
	case "?":
		return "muted-foreground"
	}
	return "git-modified"
}
func (d *desktop) explorerRowWidth(ctx *n.Context, v *explorerView) float32 {
	if v.measuredRows == v.rowsRevision && v.measuredFont == d.theme.UIFont && v.measuredSize == d.theme.UIFontSize {
		return v.rowWidth
	}
	width := float32(0)
	for _, r := range v.rows {
		w, _ := ctx.MeasureText(0, n.Span{Text: r.Entry.Name, Font: d.theme.UIFont, Size: d.theme.UIFontSize})
		if r.Create || v.edit != nil && v.edit.original == r.Key {
			w = 128
		}
		fixed := float32(68)
		if !r.Create {
			fixed += 24
		}
		width = max(width, float32(r.Depth)*16+w+fixed)
	}
	v.rowWidth = width
	v.measuredRows = v.rowsRevision
	v.measuredFont = d.theme.UIFont
	v.measuredSize = d.theme.UIFontSize
	return width
}
func (d *desktop) explorerInput(ctx *n.Context, v *explorerView) {
	e := v.edit
	label := d.tr.FileExplorerNewFile()
	if e.kind == "directory" {
		label = d.tr.FileExplorerNewFolder()
	}
	if e.original != "" {
		label = d.tr.FileExplorerRename()
	}
	input := d.theme.Input(ctx, &e.value, u.FieldOptions{Label: label, ReadOnly: e.pending, Invalid: e.invalid}).Grow(1).MinWidth(128).Height(24).Padding(0, 4)
	if e.focus {
		input.Focus()
		e.focus = false
	}
	if input.Focused() {
		e.hadFocus = true
	} else if e.hadFocus && e.pending && e.original != "" {
		input.Focus()
	} else if e.hadFocus && !e.pending {
		if e.original == "" {
			v.edit = nil
			v.dirty = true
			return
		} else {
			d.submitExplorerEdit(v)
			return
		}
	}
	if input.Changed() {
		e.invalid = false
	}
	if input.Shortcut(0, n.KeyEscape) && !e.pending {
		v.edit = nil
		v.dirty = true
	}
	if input.Submitted() {
		d.submitExplorerEdit(v)
	}
}

func (d *desktop) rebuildExplorerGit(v *explorerView) {
	visible := map[string]bool{}
	for _, r := range v.rows {
		if r.Entry.Kind == "directory" {
			visible[r.Key] = true
		}
	}
	v.git = map[string]c.ExplorerGitDecoration{}
	priority := func(e c.ExplorerGitDecoration) int {
		if e.Area == "untracked" {
			return 4
		}
		switch e.Status {
		case "U":
			return 7
		case "D":
			return 6
		case "M", "T":
			return 5
		case "A":
			return 4
		case "R":
			return 3
		case "C":
			return 2
		}
		return 1
	}
	add := func(p string, e c.ExplorerGitDecoration) {
		if old, ok := v.git[p]; !ok || priority(e) > priority(old) {
			v.git[p] = e
		}
	}
	for _, e := range v.gitEntries {
		hidden := false
		if !v.visibility.ShowDotfiles {
			for _, segment := range strings.Split(e.Path, "/") {
				if strings.HasPrefix(segment, ".") {
					hidden = true
					break
				}
			}
		}
		if hidden {
			continue
		}
		add(e.Path, e)
		if e.Status == "D" {
			continue
		}
		for p := app.ExplorerParent(e.Path); p != ""; p = app.ExplorerParent(p) {
			if visible[p] {
				add(p, e)
			}
		}
	}
}

func (d *desktop) purgeExplorerSubtrees(v *explorerView, roots app.ExplorerSubtrees) {
	if len(roots) == 0 {
		return
	}
	v.loader.InvalidateSubtrees(roots)
	for candidate := range v.directories {
		if roots.Contains(candidate) {
			delete(v.directories, candidate)
		}
	}
	for candidate := range v.loading {
		if roots.Contains(candidate) {
			delete(v.loading, candidate)
		}
	}
	for candidate := range v.expanded {
		if roots.Contains(candidate) {
			delete(v.expanded, candidate)
		}
	}
	v.dirty = true
}

// Reveal an explicitly opened directory, or follow the active file when directory
// is empty. Automatic rebuilds must not supersede an explicit directory reveal.
func (d *desktop) revealExplorerPath(v *explorerView, directory string, originVisible func() bool) {
	relative := ""
	if session := d.presentedChatView(); session != nil && session.ActiveTabID != nil {
		for _, tab := range session.Tabs {
			if file, ok := tab.(*c.FileTab); ok && file.ID == *session.ActiveTabID && file.ExternalPath == nil && file.In() == v.worktree {
				relative = file.RelativePath
				break
			}
		}
	}
	key := fmt.Sprintf("%s:%t:%t", relative, v.visibility.ShowDotfiles, v.visibility.ShowIgnoredFiles)
	if directory != "" {
		relative = directory
	} else if v.revealKey == key {
		return
	}
	v.revealKey = key
	if v.cancelReveal != nil {
		v.cancelReveal()
	}
	if relative == "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.cancelReveal = cancel
	visibility, viewID := v.visibility, v.viewID
	current := func() bool {
		s := d.presentedChatView()
		return ctx.Err() == nil && (originVisible == nil || originVisible()) && s != nil && s.ViewID == viewID && d.viewShows(v.worktree) && d.explorer.views[v.worktree] == v && v.revealKey == key && v.viewID == viewID
	}
	tr := d.tr
	report := func(message string) {
		if directory != "" {
			mygo.RunOnMain(func() {
				if current() {
					d.toasts.Show(u.ToastInfo, message, u.ToastOptions{})
					d.window.Invalidate()
				}
			})
		}
	}
	go func() {
		parts := strings.Split(relative, "/")
		parents := []string{}
		for i := range parts {
			parent := strings.Join(parts[:i], "/")
			target := strings.Join(parts[:i+1], "/")
			read := func(readContext context.Context) ([]c.DirectoryEntry, error) {
				return d.client.ListDirectory(readContext, v.worktree, parent)
			}
			var entries []c.DirectoryEntry
			var err error
			if directory != "" {
				entries, _, err = v.loader.LoadForDirectoryReveal(ctx, parent, target, read)
			} else {
				entries, _, err = v.loader.LoadForNavigation(ctx, parent, false, read)
			}
			if err != nil {
				report(tr.UserError(err, "userErrors.files"))
				return
			}
			found := false
			for _, entry := range entries {
				if entry.RelativePath != target {
					continue
				}
				if !visibility.ShowDotfiles && strings.HasPrefix(entry.Name, ".") {
					report(tr.FileExplorerRevealFiltered(tr.FileExplorerShowDotfiles()))
					return
				}
				if !visibility.ShowIgnoredFiles && entry.Ignored {
					report(tr.FileExplorerRevealFiltered(tr.FileExplorerShowGitIgnoredFiles()))
					return
				}
				wantDirectory := i < len(parts)-1 || directory != ""
				found = (entry.Kind == "directory") == wantDirectory
				break
			}
			if !found {
				report(tr.ChatFileLinkNotFound())
				return
			}
			if parent != "" {
				parents = append(parents, parent)
			}
		}
		mygo.RunOnMain(func() {
			if !current() {
				return
			}
			for _, parent := range parents {
				v.expanded[parent] = true
			}
			if directory != "" {
				v.expanded[directory] = true
				d.loadExplorerDirectory(v, directory, false)
			}
			v.dirty = true
			d.focusExplorerPath(v, relative)
			d.window.Invalidate()
		})
	}()
}
