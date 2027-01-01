package main

import (
	"cmp"
	"context"
	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/platform"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"path"
	"runtime"
	"slices"
	"strings"
)

func (d *desktop) canDownloadExplorerFile(v *explorerView, entry *c.DirectoryEntry) bool {
	if entry == nil || entry.Kind != "file" && entry.Kind != "directory" {
		return false
	}
	return d.explorerIsRemote(v)
}

// explorerIsRemote reports whether the files are on an SSH host, out of reach
// of this computer's Finder, Trash, pasteboard and applications.
func (d *desktop) explorerIsRemote(v *explorerView) bool {
	host, ok := d.chatWorktreeHost(v.worktree)
	return ok && host.Kind == "ssh"
}

func (d *desktop) explorerActions(v *explorerView, entry *c.DirectoryEntry) []u.ContextMenuAction {
	tr := d.tr
	remote := d.explorerIsRemote(v)
	root := entry == nil
	dir := root || entry.Kind == "directory"
	mutable := !root && entry.Kind != "symlink"
	actions := []u.ContextMenuAction{}
	if root || entry.Kind == "file" {
		actions = append(actions, d.worktreeOpenInActions(v.worktree)...)
	}
	if dir {
		actions = append(actions, u.ContextMenuAction{ID: "new-file", Label: tr.FileExplorerNewFile(), Icon: "FileAddIcon"}, u.ContextMenuAction{ID: "new-directory", Label: tr.FileExplorerNewFolder(), Icon: "FolderAddIcon"}, u.ContextMenuAction{}, u.ContextMenuAction{ID: "expand", Label: tr.FileExplorerExpandAll(), Icon: "UnfoldMoreIcon"}, u.ContextMenuAction{ID: "collapse", Label: tr.FileExplorerCollapseAll(), Icon: "UnfoldLessIcon"}, u.ContextMenuAction{})
	}
	if mutable {
		actions = append(actions, u.ContextMenuAction{ID: "copy", Label: tr.FileExplorerCopy(), Icon: "Copy01Icon"})
	}
	if dir {
		actions = append(actions, u.ContextMenuAction{ID: "paste", Label: tr.FileExplorerPaste(), Icon: "ClipboardPasteIcon", Disabled: v.copied == nil || v.copied.worktree != v.worktree})
	}
	if mutable || root {
		actions = append(actions, u.ContextMenuAction{})
	}
	if remote && dir {
		actions = append(actions, u.ContextMenuAction{ID: "upload-files", Label: tr.SshUploadFiles(), Icon: "UploadCircle01Icon"}, u.ContextMenuAction{ID: "upload-folder", Label: tr.SshUploadFolder(), Icon: "UploadCircle01Icon"})
	}
	if d.canDownloadExplorerFile(v, entry) {
		label := tr.SshDownload()
		if entry.Kind == "directory" {
			label = tr.SshDownloadFolder()
		}
		actions = append(actions, u.ContextMenuAction{ID: "download", Label: label, Icon: "Download01Icon"})
	}
	if !root {
		actions = append(actions, u.ContextMenuAction{ID: "path", Label: tr.FileExplorerCopyPath(), Icon: "CopyLinkIcon"})
	}
	actions = append(actions, u.ContextMenuAction{ID: "absolute", Label: tr.FileExplorerCopyAbsolutePath(), Icon: "CopyLinkIcon"})
	remove := tr.FileExplorerDelete()
	if !remote {
		remove = tr.FileExplorerMoveToTrash()
		actions = append(actions, u.ContextMenuAction{ID: "reveal", Label: revealFileLabel(tr), Icon: "FolderViewIcon"})
	}
	if mutable {
		actions = append(actions, u.ContextMenuAction{}, u.ContextMenuAction{ID: "rename", Label: tr.FileExplorerRename(), Icon: "PencilEdit01Icon"}, u.ContextMenuAction{ID: "trash", Label: remove, Icon: "Delete02Icon", Destructive: true})
	}
	if root {
		actions = append(actions, u.ContextMenuAction{}, u.ContextMenuAction{ID: "refresh", Label: tr.FileExplorerRefresh(), Icon: "Refresh01Icon"})
	}
	return explorerMenuIcons(actions)
}
func (d *desktop) explorerRowContext(ctx *n.Context, v *explorerView, e n.Element, row app.ExplorerRow) {
	if row.Create {
		return
	}
	if v.menus == nil {
		v.menus = map[string]*u.ContextMenuState{}
	}
	menu := v.menus[row.Key]
	if menu == nil {
		menu = &u.ContextMenuState{}
		v.menus[row.Key] = menu
	}
	action := d.theme.SecondaryContextMenuDynamic(ctx, menu, e, func(bool) []u.ContextMenuAction {
		return d.explorerActions(v, &row.Entry)
	})
	if menu.Open {
		v.contextPath = row.Key
	}
	if action != "" {
		d.explorerAction(v, &row.Entry, action)
	}
}
func (d *desktop) explorerAction(v *explorerView, entry *c.DirectoryEntry, action string) {
	p := ""
	if entry != nil {
		p = entry.RelativePath
	}
	switch action {
	case "download":
		if d.canDownloadExplorerFile(v, entry) {
			d.chooseDownloadDestination(v.worktree, p, entry.Kind == "directory", nil)
		}
		return
	case "upload-files", "upload-folder":
		d.chooseUpload(v.worktree, p, action == "upload-folder")
		return
	case "new-file":
		d.startExplorerEdit(v, p, "file", "")
		return
	case "new-directory":
		d.startExplorerEdit(v, p, "directory", "")
		return
	case "expand":
		d.expandExplorer(v, p)
		return
	case "collapse":
		d.collapseExplorer(v, p)
		return
	case "refresh":
		d.refreshExplorer(v)
		return
	case "rename":
		if entry != nil {
			d.startExplorerEdit(v, app.ExplorerParent(p), entry.Kind, p)
		}
		return
	case "trash":
		if entry != nil {
			copy := *entry
			v.trash = &copy
			v.trashOpen = true
		}
		return
	case "path":
		mygo.Clipboard.WriteText(p)
		v.copied = nil
		d.toasts.Show(u.ToastSuccess, d.tr.FileExplorerPathCopied(), u.ToastOptions{})
		return
	case "paste":
		source := v.copied
		if source == nil || source.worktree != v.worktree || d.resourceRestartActive() {
			return
		}
		d.explorer.entryWrites++
		input := c.FileRequest{WorktreeID: v.worktree, SourceRelativePath: source.path, DestinationDirectoryRelativePath: p}
		d.runCloseWork(func() {
			_, err := d.client.FileMutation(context.Background(), "files.copyEntry", input)
			mygo.RunOnMain(func() {
				d.explorer.entryWrites--
				d.explorerError(d.tr.ErrorTitlesPasteEntry(), err)
				if err == nil {
					d.toasts.Show(u.ToastSuccess, d.tr.FileExplorerPasted(), u.ToastOptions{})
					d.loadExplorerDirectory(v, p, true)
				}
				d.window.Invalidate()
			})
		})
		return
	}
	if d.explorerIsRemote(v) {
		switch action {
		case "copy":
			// Only Hearth can paste a remote entry, so the system pasteboard
			// must not keep offering an older one.
			mygo.Clipboard.WriteText(p)
			v.copied = &explorerCopy{worktree: v.worktree, path: p, kind: entry.Kind}
			d.toasts.Show(u.ToastSuccess, d.tr.FileExplorerCopied(), u.ToastOptions{})
		case "absolute":
			mygo.Clipboard.WriteText(c.JoinHostPath(d.chatWorktreePath(v.worktree), p))
			v.copied = nil
			d.toasts.Show(u.ToastSuccess, d.tr.FileExplorerPathCopied(), u.ToastOptions{})
		default:
			if application, open := strings.CutPrefix(action, "open:"); open {
				d.explorerError(d.tr.ErrorTitlesOpenWith(), d.openRemoteIn(v.worktree, p, application, entry != nil))
			}
		}
		return
	}
	purpose := "open"
	if action == "copy" {
		purpose = "clipboard"
	}
	if action == "reveal" {
		purpose = "reveal"
	}
	go func() {
		target, err := d.client.FileTarget(context.Background(), v.worktree, p, purpose)
		mygo.RunOnMain(func() {
			if err != nil {
				d.explorerError(d.tr.ErrorTitlesOpenFile(), err)
				d.window.Invalidate()
				return
			}
			switch {
			case action == "copy":
				err = platform.CopyNativeFile(target.AbsolutePath)
				if err == nil {
					v.copied = &explorerCopy{worktree: v.worktree, path: p, kind: target.Kind}
					d.toasts.Show(u.ToastSuccess, d.tr.FileExplorerCopied(), u.ToastOptions{})
				}
			case action == "absolute":
				mygo.Clipboard.WriteText(target.AbsolutePath)
				v.copied = nil
				d.toasts.Show(u.ToastSuccess, d.tr.FileExplorerPathCopied(), u.ToastOptions{})
			case action == "reveal":
				mygo.Shell.ShowItemInFolder(target.AbsolutePath)
			case strings.HasPrefix(action, "open:"):
				go func() {
					err := platform.OpenFileWith(context.Background(), target.AbsolutePath, strings.TrimPrefix(action, "open:"))
					mygo.RunOnMain(func() { d.explorerError(d.tr.ErrorTitlesOpenWith(), err); d.window.Invalidate() })
				}()
			}
			d.explorerError(d.tr.ErrorTitlesOpenFile(), err)
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) reconcileExplorerRename(v *explorerView, old, next string, finished func()) {
	d.purgeExplorerSubtrees(v, app.ExplorerSubtrees{old: true})
	if copied := v.copied; copied != nil && copied.worktree == v.worktree {
		copied.path = app.RenameExplorerPath(copied.path, old, next)
	}
	v.dirty = true
	d.reconcileExplorerTabs(v, func(current *c.ChatView) *c.ChatView {
		if current == nil {
			return nil
		}
		session := *current
		session.Tabs = append([]c.ViewTab{}, session.Tabs...)
		changed := false
		for i, tab := range session.Tabs {
			switch file := tab.(type) {
			case *c.FileTab:
				if file.ExternalPath != nil || file.Status != "ready" || file.In() != v.worktree {
					continue
				}
				p := app.RenameExplorerPath(file.RelativePath, old, next)
				if p != file.RelativePath {
					copy := *file
					copy.RelativePath = p
					copy.Title = path.Base(p)
					session.Tabs[i] = &copy
					changed = true
				}
			case *c.GitDiffTab:
				p := app.RenameExplorerPath(file.Source.Path, old, next)
				if p == file.Source.Path || file.Status != "ready" || !diffShowsFileIn(file, v.worktree) {
					continue
				}
				copy := *file
				copy.Source.Path, copy.Title = p, path.Base(p)
				if previous := file.Source.PreviousPath; previous != nil {
					moved := app.RenameExplorerPath(*previous, old, next)
					copy.Source.PreviousPath = &moved
				}
				session.Tabs[i] = &copy
				changed = true
			}
		}
		if changed {
			return &session
		}
		return current
	}, finished)
}
func (d *desktop) explorerTrashDialog(ctx *n.Context, v *explorerView) {
	if v.trash == nil {
		return
	}
	t, tr := d.theme, d.tr
	entry := v.trash
	remote := d.explorerIsRemote(v)
	title, confirm, description := tr.FileExplorerTrashTitle(entry.Name), tr.FileExplorerMoveToTrash(), tr.FileExplorerTrashDescription()
	if remote {
		title, confirm, description = tr.FileExplorerDeleteTitle(entry.Name), tr.FileExplorerDelete(), tr.FileExplorerDeleteDescription()
	}
	open, dirty := 0, 0
	if d.data.Session != nil {
		for _, tab := range d.data.Session.Tabs {
			if file, ok := tab.(*c.FileTab); ok && file.ExternalPath == nil && file.In() == v.worktree && (file.RelativePath == entry.RelativePath || strings.HasPrefix(file.RelativePath, entry.RelativePath+"/")) {
				open++
				if d.fileHasDraft(file) {
					dirty++
				}
			}
		}
	}
	if remote && dirty > 0 {
		description = tr.FileExplorerDeleteDirtyDescription(formatExplorerCount(dirty), formatExplorerCount(open))
	} else if remote && open > 0 {
		description = tr.FileExplorerDeleteOpenDescription(open)
	} else if dirty > 0 {
		description = tr.FileExplorerTrashDirtyDescription(formatExplorerCount(dirty), formatExplorerCount(open))
	} else if open > 0 {
		description = tr.FileExplorerTrashOpenDescription(open)
	}
	t.AlertDialogContent(ctx, &v.trashDialog, &v.trashOpen, u.AlertDialogOptions{Title: title, Description: description, AllowDismiss: func(u.DialogDismissReason) bool { return !v.trashing }}, func(n.Element) {
		t.AlertDialogTitle(ctx, title)
		t.AlertDialogDescription(ctx, description)
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: v.trashing}).Clicked() {
				v.trashOpen = false
			}
			if t.Button(ctx, u.ButtonOptions{Label: confirm, Variant: u.ButtonDestructive, Disabled: v.trashing}).Clicked() {
				waits, unlock := d.lockExplorerMutation(v.worktree, entry.RelativePath)
				if unlock == nil {
					return
				}
				v.trashing = true
				d.runCloseWork(func() {
					for _, done := range waits {
						<-done
					}
					var err error
					done := d.tr.FileExplorerMovedToTrash()
					if remote {
						done = d.tr.FileExplorerDeleted()
						_, err = d.client.FileMutation(context.Background(), "files.deleteEntry", c.FileRequest{WorktreeID: v.worktree, RelativePath: entry.RelativePath})
					} else {
						var target *c.NativeFileTarget
						if target, err = d.client.FileTarget(context.Background(), v.worktree, entry.RelativePath, "trash"); err == nil {
							err = mygo.Shell.TrashItem(target.AbsolutePath)
						}
					}
					mygo.RunOnMain(func() {
						v.trashing = false
						if err != nil {
							unlock()
							d.explorerError(d.tr.ErrorTitlesDeleteEntry(), err)
						} else {
							v.trashOpen = false
							app.CollapseExplorerSubtree(v.expanded, entry.RelativePath)
							if v.copied != nil && (v.copied.path == entry.RelativePath || strings.HasPrefix(v.copied.path, entry.RelativePath+"/")) {
								v.copied = nil
							}
							d.purgeExplorerSubtrees(v, app.ExplorerSubtrees{entry.RelativePath: true})
							d.toasts.Show(u.ToastSuccess, done, u.ToastOptions{})
							d.removeExplorerTabs(v, entry.RelativePath, unlock)
							d.refreshExplorer(v)
						}
						d.window.Invalidate()
					})
				})
			}
		})
	})
}

// reconcileExplorerTabs changes the Tabs that show files of an explorer's Worktree: in its
// own views, and in the presented one if that shows it beside its own.
func (d *desktop) reconcileExplorerTabs(v *explorerView, transform func(*c.ChatView) *c.ChatView, finished func()) {
	if session := d.data.Session; session != nil && session.WorktreeID != v.worktree && d.viewShows(v.worktree) {
		beside := session.WorktreeID
		d.reconcileChatView(v.worktree, transform, func() { d.reconcileChatView(beside, transform, finished) })
		return
	}
	d.reconcileChatView(v.worktree, transform, finished)
}

// diffShowsFileIn tells whether the file that a Diff Tab was opened for is in a Worktree.
func diffShowsFileIn(tab *c.GitDiffTab, worktree string) bool {
	return cmp.Or(tab.Source.Checkout, tab.In()) == worktree
}

func (d *desktop) removeExplorerTabs(v *explorerView, p string, finished func()) {
	d.reconcileExplorerTabs(v, func(current *c.ChatView) *c.ChatView {
		if current == nil {
			return nil
		}
		session := current
		for _, tab := range current.Tabs {
			switch file := tab.(type) {
			case *c.FileTab:
				if file.Status == "ready" && file.ExternalPath == nil && file.In() == v.worktree && explorerPathWithin(file.RelativePath, p) {
					session, _ = core.RemoveViewTab(session, file.ID)
				}
			case *c.GitDiffTab:
				if file.Status == "ready" && diffShowsFileIn(file, v.worktree) && explorerPathWithin(file.Source.Path, p) {
					session, _ = core.RemoveViewTab(session, file.ID)
				}
			}
		}
		return session
	}, finished)
}

func explorerPathWithin(relative, parent string) bool {
	return relative == parent || strings.HasPrefix(relative, parent+"/")
}

type explorerMutation struct{ worktree, path string }

func (d *desktop) explorerMutationLocked(worktree, p string) bool {
	for mutation := range d.explorer.mutations {
		if mutation.worktree == worktree && (explorerPathWithin(p, mutation.path) || explorerPathWithin(mutation.path, p)) {
			return true
		}
	}
	return false
}

// reserveExplorerMutation excludes overlapping changes to paths in a Worktree.
func (d *desktop) reserveExplorerMutation(worktree, p string) func() {
	if d.resourceRestartActive() || d.explorerMutationLocked(worktree, p) {
		return nil
	}
	if d.explorer.mutations == nil {
		d.explorer.mutations = make(map[explorerMutation]bool)
	}
	key := explorerMutation{worktree, p}
	d.explorer.mutations[key] = true
	return func() { delete(d.explorer.mutations, key); d.resumeApplicationClose() }
}

// A rename or trash must not race an in-flight save to its old path.
func (d *desktop) lockExplorerMutation(worktree, p string) ([]<-chan struct{}, func()) {
	unlock := d.reserveExplorerMutation(worktree, p)
	if unlock == nil {
		return nil, nil
	}
	var waits []<-chan struct{}
	for _, view := range d.explorer.files {
		if view.saving && view.saveWorktree == worktree && explorerPathWithin(view.savePath, p) {
			waits = append(waits, view.saveDone)
		}
	}
	return waits, unlock
}

// remoteEditorURL links to a path of a Worktree on an SSH host.
func (d *desktop) remoteEditorURL(worktree, relativePath, application string, file bool) string {
	host, ok := d.chatWorktreeHost(worktree)
	if !ok || host.ConnectionProfileID == nil {
		return ""
	}
	target, known := d.sshAuth.targets[*host.ConnectionProfileID]
	if !known || target.Computer != nil {
		return ""
	}
	return platform.RemoteEditorURL(application, target, path.Join(d.chatWorktreePath(worktree), relativePath), file)
}

func (d *desktop) openRemoteIn(worktree, relativePath, application string, file bool) error {
	return mygo.Shell.OpenExternal(d.remoteEditorURL(worktree, relativePath, application, file))
}

// worktreeOpenInActions offers the applications that can open the Worktree's
// files where they are.
func (d *desktop) worktreeOpenInActions(worktree string) []u.ContextMenuAction {
	if d.chatWorktreeIsLocal(worktree) {
		return d.explorerOpenInActions(nil)
	}
	return d.explorerOpenInActions(func(application string) bool {
		return d.remoteEditorURL(worktree, "", application, false) != ""
	})
}

func (d *desktop) explorerOpenInActions(able func(application string) bool) []u.ContextMenuAction {
	if !d.external.initialized {
		d.loadExternalApplications()
	}
	if d.external.loading || d.external.failed || len(d.external.items) == 0 {
		return nil
	}
	items := d.external.items
	if able != nil {
		items = slices.DeleteFunc(slices.Clone(items), func(item c.AvailableExternalApplication) bool { return !able(item.ID) })
		if len(items) == 0 {
			return nil
		}
	}
	preferred := app.ResolveDefaultExternalApplication(d.preferences.Current.DefaultExternalApplicationID, items)
	children := []u.ContextMenuAction{}
	var defaultAction u.ContextMenuAction
	for _, application := range items {
		application := application
		action := u.ContextMenuAction{ID: "open:" + application.ID, Label: application.Label, RenderIcon: func(ctx *n.Context) {
			if image := d.external.icons[application.ID]; image != nil {
				n.Image(ctx, image).Size(16, 16).Shrink(0)
			} else {
				n.Icon(ctx, icons.Get("FolderOpenIcon", false)).Size(16, 16)
			}
		}}
		children = append(children, action)
		if application.ID == preferred {
			defaultAction = action
			defaultAction.Label = d.tr.FileExplorerOpenInApplication(application.Label)
		}
	}
	return []u.ContextMenuAction{defaultAction, {ID: "open-in", Label: d.tr.FileExplorerOpenIn(), Icon: "FolderOpenIcon", Children: children}, {}}
}

// Explorer menus explicitly emphasize their 14 DIP action glyphs in source.
func explorerMenuIcons(actions []u.ContextMenuAction) []u.ContextMenuAction {
	for i := range actions {
		if actions[i].Icon != "" && actions[i].RenderIcon == nil {
			name := actions[i].Icon
			actions[i].RenderIcon = func(ctx *n.Context) { n.Icon(ctx, icons.Get(name, true)).Size(14, 14).Shrink(0) }
		}
	}
	return actions
}

// revealFileLabel names the action that shows a file in this system's file
// manager.
func revealFileLabel(tr i18n.Translator) string {
	switch runtime.GOOS {
	case "darwin":
		return tr.FileExplorerRevealFinder()
	case "windows":
		return tr.FileExplorerRevealExplorer()
	}
	return tr.FileExplorerRevealFileManager()
}
