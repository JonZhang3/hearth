package main

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

type fileAutoSaveState struct {
	menu              *mygo.MenuItem
	mode              string
	delay             int
	focused, rendered *fileView
	busy              bool
	queue             []*c.FileTab
	current           *fileView
	waitRevision      uint64
	nextWorkspace     string
	nextSidebarChat   *c.WorkspaceAgentSummary
	pendingNavigation func()
	restartDeferred   bool
}

func (d *desktop) updateFileAutoSave() {
	s := &d.explorer.autoSave
	if d.preferences == nil {
		return
	}
	p := d.preferences.Current
	if p.AutoSaveMode != s.mode || p.AutoSaveDelay != s.delay {
		s.mode, s.delay = p.AutoSaveMode, p.AutoSaveDelay
		for _, view := range d.explorer.files {
			view.autoSavePending = false
			d.scheduleFileAutoSave(view)
		}
	}
	if s.mode == "on-focus-change" && s.focused != nil && s.focused != s.rendered {
		d.autoSaveFile(s.focused)
	}
	s.focused, s.rendered = s.rendered, nil
	if s.restartDeferred && !d.resourceRestartActive() && !d.runtimeRecoveryPending && !d.runtimeRecovering {
		s.restartDeferred = false
		for _, view := range d.explorer.files {
			if view.autoSavePending && !view.saving {
				view.autoSavePending = false
				d.autoSaveFile(view)
			}
		}
	}
	d.resumeDeferredNavigation()
}

func (d *desktop) resumeDeferredNavigation() {
	s := &d.explorer.autoSave
	if len(d.movingChatWorkspaces) != 0 {
		return
	}
	if !s.busy && !d.runtimeRecovering && s.nextSidebarChat != nil {
		item := s.nextSidebarChat
		s.nextSidebarChat = nil
		d.sidebarNavigating = false
		d.openExistingChat(item.ThreadID, item.WorkspaceID, "pinned")
	}
	if !s.busy && !d.runtimeRecovering && s.nextWorkspace != "" {
		id := s.nextWorkspace
		s.nextWorkspace = ""
		d.sidebarNavigating = false
		d.loadSelectedWorkspace(id)
	}
	if !s.busy && !d.sidebarNavigating && !d.runtimeRecovering && s.pendingNavigation != nil {
		navigate := s.pendingNavigation
		s.pendingNavigation = nil
		navigate()
	}
}

func (d *desktop) scheduleFileAutoSave(v *fileView) {
	if v.autoSaveTimer != nil {
		v.autoSaveTimer.Stop()
		v.autoSaveTimer = nil
	}
	s := &d.explorer.autoSave
	if s.mode != "after-delay" || v.conflict != nil || v.tab == nil || v.tab.DirtyDraftContent == nil {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(time.Duration(s.delay)*time.Millisecond, func() {
		mygo.RunOnMain(func() {
			if v.autoSaveTimer != timer {
				return
			}
			v.autoSaveTimer = nil
			d.autoSaveFile(v)
		})
	})
	v.autoSaveTimer = timer
}

func (d *desktop) autoSaveFile(v *fileView) {
	if v.tab == nil || d.explorer.files[v.tab.ID] != v || d.fileCloseQueued(v.tab) || d.fileClose.application && (d.fileClose.open || d.fileClose.pending) ||
		d.explorer.closing || v.saveFailure != "" || v.conflict != nil {
		return
	}
	if v.saving {
		v.autoSavePending = true
		return
	}
	if d.resourceRestartActive() {
		v.autoSavePending = true
		d.explorer.autoSave.restartDeferred = true
		return
	}
	d.saveFile(d.latestFileTab(v.tab), v)
}

func (d *desktop) latestFileTab(tab *c.FileTab) *c.FileTab {
	if d.data != nil && d.data.Session != nil && d.data.Session.WorkspaceID == tab.WorkspaceID {
		for _, item := range d.data.Session.Tabs {
			if file, ok := item.(*c.FileTab); ok && file.ID == tab.ID {
				return file
			}
		}
	}
	return tab
}

// Save All includes durable drafts from Workspaces that have no mounted editor.
func (d *desktop) saveAllFiles() {
	s := &d.explorer.autoSave
	if d.resourceRestartActive() || s.busy || d.fileClose.pending || d.fileClose.open || d.explorer.closing {
		return
	}
	s.busy = true
	go func() {
		ctx := context.Background()
		refs, err := d.client.ListDirtyDrafts(ctx)
		files := map[string]*c.FileTab{}
		sessions := map[string]*c.WorkspaceSession{}
		for _, ref := range refs {
			if err != nil {
				break
			}
			session := sessions[ref.WorkspaceID]
			if session == nil {
				session, err = d.client.GetWorkspaceSession(ctx, ref.WorkspaceID)
				if err != nil {
					break
				}
				sessions[ref.WorkspaceID] = session
			}
			for _, item := range session.Tabs {
				if file, ok := item.(*c.FileTab); ok && file.ID == ref.TabID && file.DirtyDraftContent != nil {
					files[file.ID] = file
					break
				}
			}
		}
		mygo.RunOnMain(func() {
			if err != nil {
				d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.files"), u.ToastOptions{})
				d.finishFileSaveBatch()
				return
			}
			for id, view := range d.explorer.files {
				if view.tab == nil {
					continue
				}
				file := d.latestFileTab(view.tab)
				if !d.fileHasDraft(file) {
					delete(files, id)
				} else {
					files[id] = file
				}
			}
			for _, file := range files {
				s.queue = append(s.queue, file)
			}
			slices.SortFunc(s.queue, func(a, b *c.FileTab) int {
				return strings.Compare(a.WorkspaceID+"\x00"+a.RelativePath, b.WorkspaceID+"\x00"+b.RelativePath)
			})
			if len(s.queue) == 0 {
				d.finishFileSaveBatch()
			} else {
				d.advanceFileSaveBatch()
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) advanceFileSaveBatch() {
	s := &d.explorer.autoSave
	if s.current != nil {
		if s.current.saving {
			return
		}
		if s.current.saveFailure != "" && s.current.conflict == nil {
			s.queue = s.queue[:0]
		}
		s.current = nil
	}
	for len(s.queue) > 0 {
		file := d.latestFileTab(s.queue[0])
		view := d.fileView(file)
		if view.loading || view.saving {
			return
		}
		// Save the revision requested by this batch even if more typing follows.
		if view.notebook.dirty {
			if s.waitRevision == 0 {
				s.waitRevision = view.notebook.revision
			}
			if view.notebook.encodedRevision < s.waitRevision {
				d.awaitNotebookDraft(view, nil)
				return
			}
		}
		s.waitRevision = 0
		s.queue = s.queue[1:]
		if d.fileCloseQueued(file) || file.DirtyDraftContent == nil || view.conflict != nil {
			continue
		}
		if !d.saveEncodedFile(file, view) {
			if view.conflict != nil {
				continue
			}
			s.queue = s.queue[:0]
			d.toasts.Show(u.ToastError, d.tr.EditorSaveConflict(), u.ToastOptions{})
			break
		}
		s.current = view
		return
	}
	if s.queue != nil {
		d.finishFileSaveBatch()
	}
}

func (d *desktop) finishFileSaveBatch() {
	s := &d.explorer.autoSave
	s.queue, s.busy = nil, false
	d.resumeDeferredNavigation()
	d.resumeApplicationClose()
	d.window.Invalidate()
}

func (d *desktop) selectWorkspace(id string) {
	d.selectWorkspaceTab(id, "")
}

func (d *desktop) selectWorkspaceTab(id, tabID string) {
	s := &d.explorer.autoSave
	if len(d.movingChatWorkspaces) != 0 {
		s.pendingNavigation = func() { d.selectWorkspaceTab(id, tabID) }
		return
	}
	if d.workspaceUnavailable(id) || d.fileClose.open || d.fileClose.pending {
		return
	}
	s.pendingNavigation = nil
	s.nextWorkspace, s.nextSidebarChat = "", nil
	d.notifications.pendingChat = chatNotificationTarget{}
	d.sidebarTerminal = nil
	if tabID != "" {
		d.terminalLink = nil
		if d.data != nil && d.data.Session != nil && d.data.Session.WorkspaceID == id {
			if workspaceHasTab(d.presentedWorkspaceSession(), tabID) {
				d.keepCurrentSidebarWorkspace(id)
				d.activateSidebarTerminal(tabID)
			}
			return
		}
		d.sidebarTerminal = &c.NativeTerminalTarget{WorkspaceID: id, TabID: tabID}
	}
	if d.preferences != nil && d.preferences.Current.AutoSaveMode == "on-focus-change" &&
		d.data != nil && d.data.Session != nil && d.data.Session.WorkspaceID != id {
		d.beginWorkspaceNavigation()
		s.nextWorkspace = id
		d.saveAllFiles()
		return
	}
	d.loadSelectedWorkspace(id)
}

func (d *desktop) loadSelectedWorkspace(id string) {
	if d.workspaceUnavailable(id) {
		d.applyNavigation(nil)
		return
	}
	d.completeWorkspaceSelection(id)
}

func (d *desktop) installFileMenu() {
	menu := mygo.App.Menu()
	items := []*mygo.MenuItem{{Role: mygo.RoleFileMenu}, {Role: mygo.RoleEditMenu}}
	if menu != nil {
		items = menu.Items()
	}
	for i, item := range items {
		if item.Role != mygo.RoleFileMenu {
			continue
		}
		d.explorer.autoSave.menu = &mygo.MenuItem{ID: string(shortcuts.FileSaveAll), Label: d.tr.ShortcutsCommandsFileSaveAll(), Accelerator: shortcuts.Accelerator(d.shortcutBinding(shortcuts.FileSaveAll)), Click: func(*mygo.MenuItem, *mygo.Window) {
			if d.quitRequest == nil {
				d.saveAllFiles()
			}
		}}
		closeTab := &mygo.MenuItem{ID: string(shortcuts.TabClose), Label: d.tr.ShortcutsCommandsTabClose(), Accelerator: shortcuts.Accelerator(d.shortcutBinding(shortcuts.TabClose)), Click: func(_ *mygo.MenuItem, window *mygo.Window) {
			switch {
			case d.quitRequest != nil:
			case window == d.window:
				d.closeActiveTab()
			case window != nil:
				// A detached Terminal window is a single tab: close it, as
				// the platform close key did before the keymap owned it.
				window.Close()
			}
		}}
		fileItems := d.resourceMenuShortcuts()
		d.shortcutMenuItems = append(slices.Clone(fileItems), closeTab, d.explorer.autoSave.menu)
		// The Electron menu keeps Close Window without an accelerator so the
		// keymap's tab.close owns the platform close-tab key.
		fileItems = append(fileItems, closeTab, mygo.Separator(),
			d.explorer.autoSave.menu,
			mygo.Separator(),
			&mygo.MenuItem{Label: d.tr.WindowHeaderCommandsClose(), Click: func(_ *mygo.MenuItem, window *mygo.Window) {
				if window != nil {
					window.Close()
				}
			}},
		)
		items[i] = &mygo.MenuItem{Role: mygo.RoleFileMenu, Submenu: fileItems}
		mygo.App.SetMenu(mygo.NewMenu(items))
		break
	}
}

func (d *desktop) resourceMenuShortcuts() []*mygo.MenuItem {
	var items []*mygo.MenuItem
	for _, command := range shortcuts.Commands() {
		if command.Scope != shortcuts.Workbench {
			continue
		}
		var label string
		switch command.ID {
		case shortcuts.NewChat:
			label = d.tr.ShortcutsCommandsTabChat()
		case shortcuts.NewTerminal:
			label = d.tr.ShortcutsCommandsTabTerminal()
		case shortcuts.NewBrowser:
			label = d.tr.ShortcutsCommandsTabBrowser()
		default:
			continue
		}
		items = append(items, &mygo.MenuItem{
			ID: string(command.ID), Label: label, Accelerator: shortcuts.Accelerator(d.shortcutBinding(command.ID)),
			Click: func(_ *mygo.MenuItem, window *mygo.Window) {
				if d.quitRequest == nil && window == d.window {
					d.runResourceShortcut(command.ID)
				}
			},
		})
	}
	return items
}

func (d *desktop) runResourceShortcut(command shortcuts.CommandID) {
	if d.settings.open || d.theme.ModalPresent() {
		return
	}
	switch command {
	case shortcuts.NewChat:
		d.createChat()
	case shortcuts.NewTerminal:
		d.createTerminal()
	case shortcuts.NewBrowser:
		d.createBrowser()
	}
}

func (d *desktop) openSidebarChat(item c.WorkspaceAgentSummary) {
	s := &d.explorer.autoSave
	if len(d.movingChatWorkspaces) != 0 {
		s.pendingNavigation = func() { d.openSidebarChat(item) }
		return
	}
	if d.workspaceUnavailable(item.WorkspaceID) || d.fileClose.open || d.fileClose.pending {
		return
	}
	s.pendingNavigation = nil
	s.nextWorkspace, s.nextSidebarChat = "", nil
	d.notifications.pendingChat = chatNotificationTarget{}
	if item.Kind == "terminal" {
		if item.TabID != nil {
			d.selectWorkspaceTab(item.WorkspaceID, *item.TabID)
		}
		return
	}
	d.sidebarTerminal = nil
	if session := d.presentedWorkspaceSession(); item.TabID != nil && session != nil && session.WorkspaceID == item.WorkspaceID &&
		sidebarChatIsPinned(session, item) && !d.sidebarChatActions.changing[item.Key()] {
		d.keepCurrentSidebarWorkspace(item.WorkspaceID)
		d.activateChatTab(*item.TabID)
		return
	}
	if d.preferences != nil && d.preferences.Current.AutoSaveMode == "on-focus-change" &&
		d.data != nil && d.data.Session != nil && d.data.Session.WorkspaceID != item.WorkspaceID {
		d.beginWorkspaceNavigation()
		s.nextSidebarChat = &item
		d.saveAllFiles()
		return
	}
	d.openExistingChat(item.ThreadID, item.WorkspaceID, "pinned")
}

// Reassert the visible Workspace durably when an earlier selection might
// already have reached Runtime before this click superseded it.
func (d *desktop) keepCurrentSidebarWorkspace(id string) {
	if d.sidebarNavigating || d.navigationFallback != nil {
		d.completeWorkspaceSelection(id)
	}
}

func sidebarChatIsPinned(session *c.WorkspaceSession, item c.WorkspaceAgentSummary) bool {
	for _, group := range session.TabGroups {
		if group.PreviewTabID != nil && *group.PreviewTabID == *item.TabID {
			return false
		}
	}
	for _, tab := range session.Tabs {
		if chat, ok := tab.(*c.ChatTab); ok && chat.ID == *item.TabID && chat.ThreadID == item.ThreadID {
			return true
		}
	}
	return false
}
