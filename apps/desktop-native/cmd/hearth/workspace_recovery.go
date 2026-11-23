package main

import (
	"context"
	"reflect"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

// Refresh the current Workspace and subscriptions without recreating
// the draft editors or replaying a Provider turn or a Terminal command.
func (d *desktop) recoverWorkspaceRuntime() {
	d.runtimeRecovering = true
	selection := d.navigationID.Load()
	current := func() bool { return d.navigationID.Load() == selection }
	readVersion := d.workspacePublicationVersion
	workspace := ""
	if d.data.Session != nil {
		workspace = d.data.Session.WorkspaceID
	}
	preferred := d.data.Application.CurrentProjectID
	projectBaseline, sidebarBaseline := slices.Clone(d.data.Projects), d.sidebarState
	d.runCloseWork(func() {
		ctx := context.Background()
		projects, projectErr := d.client.ListProjects(ctx)
		var session *c.WorkspaceSession
		var fallback *app.ActivatedProjects
		var sessionErr error
		if workspace != "" && current() {
			missing := projectErr == nil
			for _, project := range projects {
				if slices.ContainsFunc(project.Workspaces, func(w c.Workspace) bool { return w.ID == workspace }) {
					missing = false
					break
				}
			}
			if missing {
				fallback, sessionErr = d.owner.RecoverMissingWorkspace(ctx, preferred, current)
			} else {
				session, sessionErr = d.client.GetWorkspaceSession(ctx, workspace)
			}
		}
		sidebar, sidebarErr := d.client.GetSidebarState(ctx)
		mygo.RunOnMain(func() {
			d.runtimeRecovering = false
			if d.runtimeRecoveryPending {
				d.window.Invalidate()
				return
			}
			if current() {
				if projectErr == nil && reflect.DeepEqual(projectBaseline, d.data.Projects) {
					d.data.Projects = projects
				}
				d.applyRecoveredWorkspace(workspace, selection, readVersion, session, fallback)
				if sessionErr != nil {
					d.reportWorkspaceError(sessionErr, "userErrors.project")
				} else if projectErr != nil {
					d.reportWorkspaceError(projectErr, "userErrors.project")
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
			d.explorer.activeWorkspace = ""
			for _, file := range d.explorer.files {
				d.writeFileDraft(file)
			}
			// A restarted Runtime no longer owns the old local PTY streams.
			// Restored tabs attach freshly along the normal view path.
			for id := range d.terminals {
				d.releaseTerminalView(id)
			}
			for id, view := range d.chat.views {
				view.invalidateSessionAccess()
				d.loadChat(id, view)
			}
			clear(d.sidebarChats.active)
			clear(d.sidebarChats.activeSeq)
			d.sidebarChats.snapshotGeneration++
			d.sidebarChats.snapshotLoading = false
			d.sidebarChats.snapshotDirty = true
			d.loadSidebarAgentSnapshot()
			d.loadChatCatalog()
			d.refreshProjects()
			d.window.Invalidate()
		})
	})
}

func (d *desktop) applyRecoveredWorkspace(workspace string, selection, readVersion uint64, session *c.WorkspaceSession, fallback *app.ActivatedProjects) {
	if d.navigationID.Load() != selection || d.data.Session == nil || d.data.Session.WorkspaceID != workspace {
		return
	}
	if fallback != nil {
		if fallback.Session != nil && fallback.Session.WorkspaceID == workspace {
			d.publishWorkspaceSession(d.data.Session, d.workspaceSessionAfterRead(fallback.Session, readVersion))
			return
		}
		fallback.Session = d.workspaceSessionAfterRead(fallback.Session, readVersion)
		d.mergeCurrentFileDrafts(fallback.Session)
		d.data = fallback
		d.releaseRemovedWorkspaceViews(workspace)
		return
	}
	if session = d.workspaceSessionAfterRead(session, readVersion); session != nil && session.WorkspaceID == workspace {
		d.publishWorkspaceSession(d.data.Session, session)
	}
}
