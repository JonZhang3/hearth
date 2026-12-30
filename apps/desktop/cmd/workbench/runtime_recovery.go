package main

import (
	"context"
	"reflect"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

// Refresh the current Worktree and subscriptions without recreating
// the draft editors or replaying a Provider turn or a Terminal command.
func (d *desktop) recoverRuntime() {
	d.runtimeRecovering = true
	selection := d.navigationID.Load()
	current := func() bool { return d.navigationID.Load() == selection }
	readVersion := d.worktreePublicationVersion
	worktree := ""
	if d.data.Session != nil {
		worktree = d.data.Session.WorktreeID
	}
	preferred := d.data.Application.CurrentProjectID
	projectBaseline, sidebarBaseline := slices.Clone(d.data.Projects), d.sidebarState
	d.runCloseWork(func() {
		ctx := context.Background()
		projects, projectErr := d.client.ListProjects(ctx)
		var session *c.ChatView
		var fallback *app.ActivatedProjects
		var sessionErr error
		if worktree != "" && current() {
			missing := projectErr == nil
			for _, project := range projects {
				if slices.ContainsFunc(project.Worktrees, func(w c.Worktree) bool { return w.ID == worktree }) {
					missing = false
					break
				}
			}
			if missing {
				fallback, sessionErr = d.owner.RecoverMissingWorktree(ctx, preferred, current)
			} else {
				session, sessionErr = d.client.GetChatView(ctx, worktree)
			}
		}
		sidebar, sidebarErr := d.client.GetSidebarState(ctx)
		mygo.RunOnMain(func() {
			d.runtimeRecovering = false
			d.runtimeEpoch++
			if d.runtimeRecoveryPending {
				d.window.Invalidate()
				return
			}
			if current() {
				if projectErr == nil && reflect.DeepEqual(projectBaseline, d.data.Projects) {
					d.data.Projects = projects
				}
				d.applyRecoveredChatView(worktree, selection, readVersion, session, fallback)
				if sessionErr != nil {
					d.toastError(d.tr.ErrorTitlesRefreshProjects(), sessionErr, "userErrors.project")
				} else if projectErr != nil {
					d.toastError(d.tr.ErrorTitlesRefreshProjects(), projectErr, "userErrors.project")
				}
			}
			if sidebarErr == nil && reflect.DeepEqual(sidebarBaseline, d.sidebarState) {
				d.sidebarState = sidebar
			}
			clear(d.sshAuth.connections)
			d.sshAuth.controller.Unmount()
			d.sshAuth.controller.Mount()
			d.refreshSSHKeys()
			d.updateSSHAuthenticationScope()
			for _, view := range d.explorer.views {
				d.stopExplorerView(view)
			}
			d.explorer.activeWorktrees = nil
			for _, file := range d.explorer.files {
				d.writeFileDraft(file)
			}
			// The commands ended with the Runtime that ran them. Those on an
			// SSH host are read again once it is connected.
			d.commandRuns.runs, d.commandRuns.loaded, d.commandRuns.epochs = nil, nil, nil
			d.commandRuns.replies = nil
			// A restarted Runtime no longer owns the old local PTY streams.
			// Restored tabs attach freshly along the normal view path.
			for id := range d.terminals {
				d.releaseTerminalView(id)
			}
			for id, view := range d.chat.views {
				view.invalidateSessionAccess()
				d.resyncChat(id, view)
			}
			clear(d.sidebarChats.active)
			clear(d.sidebarChats.activeSeq)
			d.sidebarChats.snapshotGeneration++
			d.sidebarChats.snapshotLoading = false
			d.sidebarChats.snapshotDirty = true
			d.loadSidebarChatSnapshot()
			d.loadChatCatalog()
			d.refreshProjects()
			d.window.Invalidate()
		})
	})
}

func (d *desktop) applyRecoveredChatView(worktree string, selection, readVersion uint64, session *c.ChatView, fallback *app.ActivatedProjects) {
	if d.navigationID.Load() != selection || d.data.Session == nil || d.data.Session.WorktreeID != worktree {
		return
	}
	if fallback != nil {
		if fallback.Session != nil && fallback.Session.WorktreeID == worktree {
			d.publishChatView(d.data.Session, d.chatViewAfterRead(fallback.Session, readVersion))
			return
		}
		fallback.Session = d.chatViewAfterRead(fallback.Session, readVersion)
		d.mergeCurrentFileDrafts(fallback.Session)
		d.data = fallback
		d.releaseRemovedChatViews(worktree)
		return
	}
	if session = d.chatViewAfterRead(session, readVersion); session != nil && session.WorktreeID == worktree {
		d.publishChatView(d.data.Session, session)
	}
}
