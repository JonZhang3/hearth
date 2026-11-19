package main

import (
	"context"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	"github.com/egoist/mygo"
)

// Recover the durable selection and refresh subscriptions without recreating
// the draft editors or replaying a Provider turn or a Terminal command.
func (d *desktop) recoverWorkspaceRuntime() {
	d.busy = true
	go func() {
		ctx := context.Background()
		data, err := d.owner.Load(ctx)
		sidebar, sidebarErr := d.client.GetSidebarState(ctx)
		mygo.RunOnMain(func() {
			d.busy = false
			if err != nil {
				d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.project"), u.ToastOptions{})
				d.window.Invalidate()
				return
			}
			d.data = data
			d.mergeCurrentFileDrafts(data.Session)
			if sidebarErr == nil {
				d.sidebarState = sidebar
			}
			clear(d.sshAuth.connections)
			d.sshAuth.controller.Unmount()
			d.sshAuth.controller.Mount()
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
	}()
}
