package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) mountExplorer(root string) {
	d.explorer.preferencePath = filepath.Join(root, "file-explorer-visibility.json")
	d.explorer.visibility = map[string]app.ExplorerVisibility{}
	if raw, err := os.ReadFile(d.explorer.preferencePath); err == nil {
		var values map[string]json.RawMessage
		if json.Unmarshal(raw, &values) == nil {
			for id, raw := range values {
				var value struct {
					ShowDotfiles     *bool `json:"showDotfiles"`
					ShowIgnoredFiles *bool `json:"showIgnoredFiles"`
				}
				if json.Unmarshal(raw, &value) == nil && value.ShowDotfiles != nil && value.ShowIgnoredFiles != nil {
					d.explorer.visibility[id] = app.ExplorerVisibility{ShowDotfiles: *value.ShowDotfiles, ShowIgnoredFiles: *value.ShowIgnoredFiles}
				}
			}
		}
	}
}
func (d *desktop) stopExplorer() {
	for worktree := range d.explorer.draftTimers {
		d.stopFileDraftTimer(worktree)
	}
	for _, v := range d.explorer.views {
		d.stopExplorerView(v)
		v.loader.Close()
	}
}
func (d *desktop) readExplorerVisibility(v *explorerView) {
	if p, ok := d.explorer.visibility[v.worktree]; ok {
		v.visibility = p
	}
}
func (d *desktop) writeExplorerVisibility(v *explorerView) {
	d.explorer.visibility[v.worktree] = v.visibility
	raw, err := json.Marshal(d.explorer.visibility)
	if err == nil {
		var file *os.File
		file, err = os.CreateTemp(filepath.Dir(d.explorer.preferencePath), ".file-explorer-visibility-*")
		if err == nil {
			temporary := file.Name()
			defer func() { _ = os.Remove(temporary) }()
			_, err = file.Write(raw)
			if err == nil {
				err = file.Sync()
			}
			closeErr := file.Close()
			if err == nil {
				err = closeErr
			}
			if err == nil {
				err = os.Rename(temporary, d.explorer.preferencePath)
			}
		}
	}
	if err != nil {
		log.Printf("File Explorer visibility preference: %v", err)
	}
}

// explorerWatchTargets returns the file trees to keep watched: the one the
// right Sidebar shows, the presented Worktree's when Git decorations depend on
// disk changes, those whose changes the Chat's details count, and those that open
// file and Diff Tabs belong to.
func (d *desktop) explorerWatchTargets(shown *explorerView) []*explorerView {
	if d.data == nil || d.data.Session == nil {
		return nil
	}
	var targets []*explorerView
	add := func(v *explorerView) {
		if !slices.Contains(targets, v) {
			targets = append(targets, v)
		}
	}
	if d.explorerGitEnabled(d.data.Session.WorktreeID) {
		add(d.explorerView())
	}
	if _, view := d.mainChatDetails(); view != nil && view.detailsVisible() {
		for _, folder := range d.panelFolders() {
			if folder.git && folder.worktree != "" {
				add(d.explorerViewOf(folder.worktree))
			}
		}
	}
	if shown != nil {
		add(shown)
		if folder, ok := d.panelFolder(true); ok && folder.worktree != "" {
			add(d.explorerViewOf(folder.worktree))
		}
	}
	for _, item := range d.data.Session.Tabs {
		worktree := ""
		switch tab := item.(type) {
		case *c.FileTab:
			if tab.ExternalPath == nil {
				worktree = tab.In()
			}
		case *c.GitDiffTab:
			worktree = tab.In()
		}
		if d.viewShows(worktree) {
			add(d.explorerViewOf(worktree))
		}
	}
	return targets
}

// syncExplorerWatch starts the watch, or stops it for a missing or removed
// checkout: there is nothing to watch or re-read, and trying would only
// raise a failure toast whenever its read-only Chat is shown.
func (d *desktop) syncExplorerWatch(watch *explorerView) {
	if !d.worktreeBrowsable(watch.worktree) {
		if watch.watchStarted {
			d.stopExplorerView(watch)
		}
		return
	}
	if watch.watchFailed && watch.watchEpoch != d.worktreeConnectionEpoch(watch.worktree) {
		d.stopExplorerView(watch)
	}
	d.startExplorerWatch(watch)
}

func (d *desktop) startExplorerWatch(v *explorerView) {
	if v.watchStarted {
		return
	}
	v.watchStarted, v.watchFailed, v.watchEpoch = true, false, d.worktreeConnectionEpoch(v.worktree)
	v.watchGeneration++
	generation := v.watchGeneration
	gitEnabled := d.explorerGitEnabled(v.worktree)
	if gitEnabled {
		if source := d.sourceControl.worktrees[v.worktree]; source != nil {
			d.reloadSourceStatus(source)
		} else {
			d.sourceWorktreeFor(v.worktree)
		}
	}
	unsubscribe := d.client.Subscribe(func(envelope c.RuntimeEventEnvelope) {
		if envelope.Event.FilesChanged == nil && envelope.Event.GitChanged == nil {
			return
		}
		mygo.RunOnMain(func() {
			if d.explorer.views[v.worktree] != v || v.watchGeneration != generation {
				return
			}
			if event := envelope.Event.GitChanged; event != nil && event.WorktreeID == v.worktree {
				d.refreshExplorerGit(v)
				if d.sourceControl.worktrees[v.worktree] == nil {
					// The sidebar also needs HEAD metadata when Source Control
					// has never been opened for this Worktree.
					d.sourceWorktreeFor(v.worktree)
				}
				d.sourceChanged(v.worktree, true)
				d.invalidateComposerBranches(v.worktree)
			}
			if event := envelope.Event.FilesChanged; event != nil && event.WorktreeID == v.worktree {
				d.checkWorktreeRootAfterDeletion(v.worktree, event)
				d.sourceChanged(v.worktree, false)
				changes := []app.ExplorerWatchChange{}
				for _, change := range event.Changes {
					changes = append(changes, app.ExplorerWatchChange{Path: change.RelativePath, Change: change.Change, EntryKind: change.EntryKind, Directory: change.IsDirectory != nil && *change.IsDirectory})
				}
				action := app.ReconcileExplorerChanges(v.directories, changes, event.Overflow, func(p string) bool {
					return v.expanded[p] || v.loading[p] != 0 || v.loader.Tracks(p)
				})
				d.purgeExplorerSubtrees(v, action.Purge)
				if action.FullRefresh {
					d.refreshExplorer(v)
				} else {
					for _, p := range action.Refresh {
						d.loadExplorerDirectory(v, p, true)
					}
					if len(action.Subtrees) > 0 {
						d.refreshExplorer(v, action.Subtrees...)
					} else {
						d.refreshExplorerGit(v)
					}
				}
				if event.Overflow && d.data.Session != nil {
					for _, tab := range d.data.Session.Tabs {
						if file, ok := tab.(*c.FileTab); ok && file.ExternalPath == nil && file.In() == v.worktree {
							changes = append(changes, app.ExplorerWatchChange{Path: file.RelativePath, Change: "changed"})
						}
					}
				}
				d.refreshWatchedFiles(v, changes)
				d.window.Invalidate()
			}
		})
	})
	v.cancel = unsubscribe
	go func() {
		err := d.client.Request(context.Background(), "files.watch", c.FileRequest{WorktreeID: v.worktree}, nil)
		filesStarted := err == nil
		gitStarted := false
		if err == nil && gitEnabled {
			err = d.client.Request(context.Background(), "git.watch", c.FileRequest{WorktreeID: v.worktree}, nil)
			gitStarted = err == nil
		}
		release := func() {
			unsubscribe()
			go func() {
				if gitStarted {
					_ = d.client.Request(context.Background(), "git.unwatch", c.FileRequest{WorktreeID: v.worktree}, nil)
				}
				if filesStarted {
					_ = d.client.Request(context.Background(), "files.unwatch", c.FileRequest{WorktreeID: v.worktree}, nil)
				}
			}()
		}
		mygo.RunOnMain(func() {
			if v.watchGeneration != generation || !v.watchStarted {
				release()
				return
			}
			v.cancel = release
			// Reconcile after subscription so a change between the initial
			// directory read and stream startup cannot leave the tree stale.
			d.refreshExplorer(v)
			if gitStarted {
				d.sourceChanged(v.worktree, true)
				d.invalidateComposerBranches(v.worktree)
			}
			v.watchFailed = err != nil
			d.explorerReadError(v.worktree, d.tr.ErrorTitlesWatchFolder(), err)
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) explorerGitEnabled(worktree string) bool {
	if d.data == nil {
		return false
	}
	for _, project := range d.data.Projects {
		for _, w := range project.Worktrees {
			if w.ID == worktree {
				if w.BindingID != nil && project.HostBindings != nil {
					for _, binding := range *project.HostBindings {
						if binding.ID == *w.BindingID {
							return binding.VCS == "git"
						}
					}
				}
				return project.Project.VCS == "git"
			}
		}
	}
	return false
}

func (d *desktop) stopExplorerView(v *explorerView) {
	if v.gitTimer != nil {
		v.gitTimer.Stop()
		v.gitTimer = nil
	}
	v.watchGeneration++
	if v.cancelReveal != nil {
		v.cancelReveal()
	}
	v.revealKey = ""
	if v.cancelRefresh != nil {
		v.cancelRefresh()
		v.cancelRefresh = nil
	}
	v.pendingRefresh = nil
	d.cancelExplorerExpansion(v)
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.watchStarted = false
}

// activateExplorerViews ends the watch of every file tree that is not among those in use.
func (d *desktop) activateExplorerViews(views []*explorerView) {
	active := make([]string, 0, len(views))
	for _, v := range views {
		active = append(active, v.worktree)
	}
	for _, id := range d.explorer.activeWorktrees {
		if previous := d.explorer.views[id]; previous != nil && !slices.Contains(active, id) {
			d.stopExplorerView(previous)
		}
	}
	d.explorer.activeWorktrees = active
}

func (d *desktop) explorerDialogs(ctx *n.Context) {
	for _, v := range d.explorer.views {
		d.theme.ContextMenuExit(ctx, &v.toolbarMenu)
		d.theme.ContextMenuExit(ctx, &v.rootMenu)
		for _, menu := range v.menus {
			d.theme.ContextMenuExit(ctx, menu)
		}
	}
}
