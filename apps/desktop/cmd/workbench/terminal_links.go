package main

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/google/uuid"
)

// pendingTerminalLink is a link that opens once its Worktree is selected: in the
// in-app browser when page is set, and otherwise as a file or folder.
type pendingTerminalLink struct {
	worktree, page string
	target         c.TerminalLink
}

type terminalLinkHover struct {
	checked            string
	available, pending bool
	expires            time.Time
}

func (d *desktop) terminalLinkVisible(view *desktopTerminal, stream *terminalStream) bool {
	if stream == nil || stream.ctx.Err() != nil || d.terminals[stream.input.TabID] != view || view.stream != stream {
		return false
	}
	if view.window != nil {
		return true
	}
	if d.settings.open || d.data != nil && d.data.Application != nil && d.data.Application.CurrentView != "worktree" {
		return false
	}
	session := d.presentedChatView()
	if session == nil || !viewHoldsTerminal(session, stream.input) {
		return false
	}
	id := stream.input.TabID
	return session.Sidebar.Visible && session.Sidebar.ActiveTabID != nil && *session.Sidebar.ActiveTabID == id ||
		slices.ContainsFunc(session.TabGroups, func(group c.ViewTabGroup) bool {
			return group.ActiveTabID != nil && *group.ActiveTabID == id
		})
}

// viewHoldsTerminal reports whether a view holds the Terminal of a request. The
// Terminal may run in another Worktree than the view's.
func viewHoldsTerminal(view *c.ChatView, in c.TerminalRequest) bool {
	return slices.ContainsFunc(view.Tabs, func(item c.ViewTab) bool {
		tab, ok := item.(*c.TerminalTab)
		return ok && tab.ID == in.TabID && tab.RunsIn(view.WorktreeID) == in.WorktreeID
	})
}

// terminalLinkWorktree is the open Worktree a Terminal's links open in: the
// one that shows the Terminal, or the one it runs in.
func (d *desktop) terminalLinkWorktree(in c.TerminalRequest) string {
	if d.data == nil || d.data.Session == nil {
		return ""
	}
	session := d.data.Session
	if session.WorktreeID == in.WorktreeID || viewHoldsTerminal(session, in) {
		return session.WorktreeID
	}
	return ""
}

func (d *desktop) invalidateTerminalLinkView(view *desktopTerminal) {
	if view.window != nil {
		view.window.Invalidate()
	}
	d.window.Invalidate()
}

func (d *desktop) terminalLinkAvailable(view *desktopTerminal, link string) bool {
	stream := view.stream
	if !d.terminalLinkVisible(view, stream) {
		return false
	}
	hover := &view.hoverLink
	if hover.checked == link && time.Now().Before(hover.expires) {
		return hover.available
	}
	if !hover.pending {
		hover.pending = true
		go func() {
			in := stream.input
			in.Link = link
			var valid bool
			err := stream.request("link.check", in, &valid)
			mygo.RunOnMain(func() {
				hover.pending = false
				if d.terminalLinkVisible(view, stream) {
					hover.checked, hover.available, hover.expires = link, err == nil && valid, time.Now().Add(time.Second)
					d.invalidateTerminalLinkView(view)
				}
			})
		}()
	}
	return false
}

func terminalLinkModifiers(modifiers n.Modifiers) bool {
	return shortcuts.MatchPointer(shortcuts.TerminalLink, 0, modifiers) != ""
}

func (d *desktop) clickTerminalLink(view *desktopTerminal, link string, event n.InputEvent) {
	action := "menu"
	switch shortcuts.MatchPointer(shortcuts.TerminalLink, event.Button, event.Mods) {
	case shortcuts.OpenTerminalLinkInApp:
		action = "click"
	case shortcuts.OpenTerminalLinkInSystem:
		action = "openSystem"
	}
	d.activateTerminalLink(view, link, action, c.TerminalLink{}, event.X, event.Y)
}

func (d *desktop) activateTerminalLink(view *desktopTerminal, link, action string, expected c.TerminalLink, x, y float32) {
	stream := view.stream
	if link == "" || !d.terminalLinkVisible(view, stream) {
		return
	}
	d.terminalLinkGeneration++
	generation := d.terminalLinkGeneration
	d.terminalLink = nil
	go func() {
		in := stream.input
		in.Link = link
		var target c.TerminalLink
		err := stream.request("link", in, &target)
		mygo.RunOnMain(func() {
			if !d.terminalLinkVisible(view, stream) || generation != d.terminalLinkGeneration {
				return
			}
			if err != nil || expected.Kind != "" && expected != target {
				if expected.Kind != "" || view.hoverLink.checked == link && view.hoverLink.available {
					d.toastError(d.tr.ErrorTitlesOpenFile(), errors.New(d.tr.TerminalPathUnavailable()), "userErrors.files")
				}
				return
			}
			if action == "menu" {
				view.menuLink, view.linkTarget = link, target
				view.menu.OpenAt(x, y)
				d.invalidateTerminalLinkView(view)
				return
			}
			d.openTerminalLinkTarget(view, in, target, action, generation)
		})
	}()
}

func (d *desktop) openTerminalLinkTarget(view *desktopTerminal, in c.TerminalRequest, target c.TerminalLink, action string, generation uint64) {
	local := d.chatWorktreeIsLocal(in.WorktreeID)
	if action == "click" || action == "openSystem" && !systemCanOpenLink(target, local) {
		action = d.linkClickAction(target, local)
	}
	if action == "openBrowser" && target.Kind == "file" {
		link := pendingTerminalLink{worktree: target.WorktreeID, target: target, page: localPageURL(target.Path)}
		if link.worktree == "" {
			link.worktree = in.WorktreeID
		}
		if d.terminalLinkWorktree(in) != "" {
			d.createBrowserAt(link.page)
		} else {
			d.openTerminalLinkIn(link)
		}
		return
	}
	switch target.Kind {
	case "url":
		// Fall back to the system browser when the in-app engine cannot start.
		if action != "openSystem" && d.browser.canOpenLinks() {
			if d.terminalLinkWorktree(in) != "" {
				d.createBrowserAt(target.URL)
			}
		} else {
			d.openBrowserExternal(in.WorktreeID, target.URL)
		}
	case "reveal":
		mygo.Shell.ShowItemInFolder(target.Path)
	case "file", "worktree", "directory":
		if action != "openSystem" && target.Kind == "directory" && target.WorktreeID == "" {
			d.add(c.ProjectAddInput{Path: target.Path, Mode: "detect", OfferRelink: true})
		} else if action == "openSystem" {
			if err := mygo.Shell.OpenPath(target.Path); err != nil {
				d.toastError(d.tr.ErrorTitlesOpenFile(), err, "userErrors.files")
			}
		} else if target.WorktreeID == "" {
			d.openTerminalExternalFile(view, in, target, generation)
		} else if d.data != nil && d.data.Session != nil && d.data.Session.WorktreeID == target.WorktreeID {
			d.openTerminalWorktreeTarget(target)
		} else {
			d.openTerminalLinkIn(pendingTerminalLink{worktree: target.WorktreeID, target: target})
		}
	}
}

// openTerminalLinkIn selects the link's Worktree and opens the link there.
func (d *desktop) openTerminalLinkIn(link pendingTerminalLink) {
	if !d.worktreeBusy(link.worktree) && !d.fileClose.open && !d.fileClose.pending {
		d.terminalLink = &link
		d.selectWorktree(link.worktree)
	}
}

func (d *desktop) openTerminalExternalFile(view *desktopTerminal, in c.TerminalRequest, target c.TerminalLink, generation uint64) {
	worktree := d.terminalLinkWorktree(in)
	if worktree == "" || d.worktreeBusy(worktree) {
		return
	}
	// A file on another host cannot open in a Worktree here, or the reverse.
	if worktree != in.WorktreeID && (!d.chatWorktreeIsLocal(worktree) || !d.chatWorktreeIsLocal(in.WorktreeID)) {
		return
	}
	stream := view.stream
	if !d.terminalLinkVisible(view, stream) || generation != d.terminalLinkGeneration {
		return
	}
	d.openLinkedFile(worktree, target, false, func() bool { return generation == d.terminalLinkGeneration && d.terminalLinkVisible(view, stream) }, func(ctx context.Context, id string) error {
		request := in
		request.WorktreeID = worktree
		request.FileTabID, request.ExpectedPath = id, target.Path
		return stream.request("link.open", request, nil)
	})
}

func (d *desktop) openLinkedFile(worktree string, target c.TerminalLink, sidebar bool, visible func() bool, grant func(context.Context, string) error) {
	candidate := &c.FileTab{
		ViewTabBase: c.ViewTabBase{ID: uuid.NewString(), Kind: "file", Title: filepath.Base(target.Path), CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Status: "ready"},
		WorktreeID:  worktree, RelativePath: filepath.Base(target.Path), ExternalPath: &target.Path, ViewMode: "preview",
	}
	if target.Line > 0 {
		candidate.ViewMode = "source"
	}
	var opened *c.FileTab
	var grantedNew bool
	currentLink := func() bool {
		valid := false
		mygo.RunOnMain(func() {
			valid = visible() && !d.worktreeBusy(worktree)
		})
		return valid
	}
	d.enqueueWorktreeOperation(worktree, func(ctx context.Context) (*c.ChatView, error) {
		return d.persistWorktreeChange(ctx, worktree, func(current *c.ChatView) (*c.ChatView, error) {
			if !currentLink() {
				return current, nil
			}
			// Choose the final Tab ID before requesting file access. A queued
			// duplicate never creates a second authorization or discards the
			// editor and scroll state already owned by the existing tab.
			tab, next, err := openExternalFileTab(current, candidate, sidebar)
			if err != nil {
				return nil, err
			}
			if err = grant(ctx, tab.ID); err != nil {
				return nil, err
			}
			grantedNew = tab == candidate
			if !currentLink() {
				return current, nil
			}
			opened = tab
			return next, nil
		})
	}, func(err error) {
		if grantedNew && (err != nil || opened == nil) {
			d.releaseTerminalFileAccess(candidate)
		}
		if err != nil {
			if visible() {
				d.toastError(d.tr.ErrorTitlesOpenFile(), err, "userErrors.files")
			}
			return
		}
		if opened == nil {
			return
		}
		d.revealOpenedTab(worktree, opened.ID)
		if file := d.explorer.files[opened.ID]; file != nil && file.failure.Text != "" {
			file.closePreviews()
			delete(d.explorer.files, opened.ID)
			d.window.Invalidate()
		}
		if target.Line > 0 {
			file := d.fileView(opened)
			file.location = &editor.Pos{Line: target.Line - 1, Col: max(0, target.Column-1)}
			if opened.ViewMode == "preview" && hasFilePreview(opened.RelativePath) {
				d.setMarkdownMode(opened, file, "source")
			}
		}
	})
}

func openExternalFileTab(current *c.ChatView, candidate *c.FileTab, sidebar bool) (*c.FileTab, *c.ChatView, error) {
	for _, item := range current.Tabs {
		if file, ok := item.(*c.FileTab); ok && file.ExternalPath != nil && *file.ExternalPath == *candidate.ExternalPath {
			if sidebar {
				next, err := core.OpenViewSidebarTab(current, file)
				return file, next, err
			}
			next, err := core.ActivateViewTab(current, file.ID)
			return file, next, err
		}
	}
	if sidebar {
		next, err := core.InsertViewSidebarTab(current, candidate)
		return candidate, next, err
	}
	next, err := core.InsertViewTab(current, candidate, "")
	return candidate, next, err
}

func terminalFileRequest(tab *c.FileTab) c.TerminalRequest {
	return c.TerminalRequest{WorktreeID: tab.WorktreeID, FileTabID: tab.ID, ExpectedPath: *tab.ExternalPath}
}

func (d *desktop) releaseTerminalFileAccess(tab *c.FileTab) {
	in := terminalFileRequest(tab)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = d.client.Request(ctx, "terminal.link.close", in, nil)
	}()
}

func (d *desktop) openExternalTerminalFileInSystem(tab *c.FileTab) {
	in := terminalFileRequest(tab)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var path string
		err := d.client.Request(ctx, "terminal.link.system", in, &path)
		mygo.RunOnMain(func() {
			if err == nil {
				err = mygo.Shell.OpenPath(path)
			}
			if err != nil {
				d.toastError(d.tr.ErrorTitlesOpenFile(), err, "userErrors.files")
			}
		})
	}()
}

// localPageLink reports whether a link names a page the in-app browser can show
// from this computer. A link to a line asks for the source instead.
func localPageLink(target c.TerminalLink, local bool) bool {
	return local && target.Kind == "file" && target.Line == 0 && localPageURL(target.Path) != ""
}

// linkClickAction shows a local page in the in-app browser when it can start,
// and any other link in Hearth.
func (d *desktop) linkClickAction(target c.TerminalLink, local bool) string {
	if localPageLink(target, local) && d.browser.canOpenLinks() {
		return "openBrowser"
	}
	return "openLink"
}

// systemCanOpenLink reports whether the other apps of this computer reach a
// link: they have no way to the files of an SSH host.
func systemCanOpenLink(target c.TerminalLink, local bool) bool {
	return local || target.Kind == "url"
}

// terminalLinkActions lists the ways to open a link. local says whether its
// path is on this computer.
func (d *desktop) terminalLinkActions(target c.TerminalLink, local bool) []u.ContextMenuAction {
	actions := d.linkActions(target, local)
	if !systemCanOpenLink(target, local) {
		actions = slices.DeleteFunc(actions, func(action u.ContextMenuAction) bool { return action.ID == "openSystem" })
	}
	return actions
}

func (d *desktop) linkActions(target c.TerminalLink, local bool) []u.ContextMenuAction {
	inAppKeys := shortcuts.Hint(shortcuts.OpenTerminalLinkInApp)
	systemKeys := shortcuts.Hint(shortcuts.OpenTerminalLinkInSystem)
	switch target.Kind {
	case "url":
		return []u.ContextMenuAction{
			{ID: "openBrowser", Label: d.tr.TerminalLinkInAppBrowser(), Icon: "Globe02Icon", HintKeys: inAppKeys, Disabled: !d.browser.canOpenLinks()},
			{ID: "openSystem", Label: d.tr.TerminalLinkSystemBrowser(), Icon: "LinkSquare01Icon", HintKeys: systemKeys},
		}
	case "file":
		file := u.ContextMenuAction{ID: "openLink", Label: d.tr.TerminalOpenFileInApp(), Icon: "File01Icon", HintKeys: inAppKeys}
		system := u.ContextMenuAction{ID: "openSystem", Label: d.tr.TerminalOpenFileWithDefaultApp(), Icon: "LinkSquare01Icon", HintKeys: systemKeys}
		if !localPageLink(target, local) {
			return []u.ContextMenuAction{file, system}
		}
		browser := u.ContextMenuAction{ID: "openBrowser", Label: d.tr.TerminalLinkInAppBrowser(), Icon: "Globe02Icon", Disabled: !d.browser.canOpenLinks()}
		if !browser.Disabled {
			browser.HintKeys, file.HintKeys = inAppKeys, nil
		}
		return []u.ContextMenuAction{browser, file, system}
	case "worktree", "directory":
		inApp := u.ContextMenuAction{ID: "openLink", Label: d.tr.TerminalOpenFileInApp(), Icon: "Folder01Icon", HintKeys: inAppKeys}
		if target.WorktreeID == "" {
			inApp.ID, inApp.Label = "addDirectory", d.tr.NavigationAddProject()
		}
		return []u.ContextMenuAction{inApp, {ID: "openSystem", Label: d.tr.TerminalOpenInSystem(), Icon: "LinkSquare01Icon", HintKeys: systemKeys}}
	default:
		return []u.ContextMenuAction{{ID: "openLink", Label: d.tr.FileExplorerOpenContainingFolder(), Icon: "FolderViewIcon"}}
	}
}
