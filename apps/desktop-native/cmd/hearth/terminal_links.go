package main

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/google/uuid"
)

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
	if d.settings.open || d.data != nil && d.data.Application != nil && d.data.Application.CurrentView != "workspace" {
		return false
	}
	session := d.presentedWorkspaceSession()
	if session == nil || session.WorkspaceID != stream.input.WorkspaceID {
		return false
	}
	id := stream.input.TabID
	return session.Sidebar.Visible && session.Sidebar.ActiveTabID != nil && *session.Sidebar.ActiveTabID == id ||
		slices.ContainsFunc(session.TabGroups, func(group c.WorkspaceTabGroup) bool {
			return group.ActiveTabID != nil && *group.ActiveTabID == id
		})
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
		action = "openLink"
	case shortcuts.OpenTerminalLinkInSystem:
		action = "openSystem"
	}
	d.activateTerminalLink(view, link, action, c.NativeTerminalLink{}, event.X, event.Y)
}

func (d *desktop) activateTerminalLink(view *desktopTerminal, link, action string, expected c.NativeTerminalLink, x, y float32) {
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
		var target c.NativeTerminalLink
		err := stream.request("link", in, &target)
		mygo.RunOnMain(func() {
			if !d.terminalLinkVisible(view, stream) || generation != d.terminalLinkGeneration {
				return
			}
			if err != nil || expected.Kind != "" && expected != target {
				if expected.Kind != "" || view.hoverLink.checked == link && view.hoverLink.available {
					d.chatLinkError(errors.New(d.tr.TerminalPathUnavailable()))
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

func (d *desktop) openTerminalLinkTarget(view *desktopTerminal, in c.NativeTerminalRequest, target c.NativeTerminalLink, action string, generation uint64) {
	switch target.Kind {
	case "url":
		// Fall back to the system browser when the in-app engine cannot start.
		if action != "openSystem" && d.browser.canOpenLinks() {
			if d.data != nil && d.data.Session != nil && d.data.Session.WorkspaceID == in.WorkspaceID {
				d.createBrowserAt(target.URL)
			}
		} else if err := mygo.Shell.OpenExternal(target.URL); err != nil {
			d.chatLinkError(err)
		}
	case "reveal":
		mygo.Shell.ShowItemInFolder(target.Path)
	case "file", "workspace", "directory":
		if action != "openSystem" && target.Kind == "directory" && target.WorkspaceID == "" {
			d.add(target.Path, "detect")
		} else if action == "openSystem" {
			if err := mygo.Shell.OpenPath(target.Path); err != nil {
				d.chatLinkError(err)
			}
		} else if target.WorkspaceID == "" {
			d.openTerminalExternalFile(view, in, target, generation)
		} else if d.data != nil && d.data.Session != nil && d.data.Session.WorkspaceID == target.WorkspaceID {
			d.openTerminalWorkspaceTarget(target)
		} else if !d.workspaceUnavailable(target.WorkspaceID) && !d.fileClose.open && !d.fileClose.pending {
			d.terminalLink = &target
			d.selectWorkspace(target.WorkspaceID)
		}
	}
}

func (d *desktop) openTerminalExternalFile(view *desktopTerminal, in c.NativeTerminalRequest, target c.NativeTerminalLink, generation uint64) {
	if d.workspaceUnavailable(in.WorkspaceID) || d.data == nil || d.data.Session == nil || d.data.Session.WorkspaceID != in.WorkspaceID {
		return
	}
	stream := view.stream
	if !d.terminalLinkVisible(view, stream) || generation != d.terminalLinkGeneration {
		return
	}
	d.openLinkedFile(in.WorkspaceID, target, func() bool { return generation == d.terminalLinkGeneration && d.terminalLinkVisible(view, stream) }, func(ctx context.Context, id string) error {
		request := in
		request.FileTabID, request.ExpectedPath = id, target.Path
		return stream.request("link.open", request, nil)
	})
}

func (d *desktop) openLinkedFile(workspace string, target c.NativeTerminalLink, visible func() bool, grant func(context.Context, string) error) {
	candidate := &c.FileTab{
		WorkspaceTabBase: c.WorkspaceTabBase{ID: uuid.NewString(), Kind: "file", Title: filepath.Base(target.Path), CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Status: "ready"},
		WorkspaceID:      workspace, RelativePath: filepath.Base(target.Path), ExternalPath: &target.Path, ViewMode: "preview",
	}
	if target.Line > 0 {
		candidate.ViewMode = "source"
	}
	var opened *c.FileTab
	var grantedNew bool
	currentLink := func() bool {
		valid := false
		mygo.RunOnMain(func() {
			valid = visible() && !d.workspaceUnavailable(workspace)
		})
		return valid
	}
	d.enqueueWorkspaceOperation(workspace, func(ctx context.Context) (*c.WorkspaceSession, error) {
		return d.persistWorkspaceChange(ctx, workspace, func(current *c.WorkspaceSession) (*c.WorkspaceSession, error) {
			if !currentLink() {
				return current, nil
			}
			// Choose the final Tab ID before requesting file access. A queued
			// duplicate never creates a second authorization or discards the
			// editor and scroll state already owned by the existing tab.
			tab, next, err := openExternalFileTab(current, candidate)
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
				d.chatLinkError(err)
			}
			return
		}
		if opened == nil {
			return
		}
		if file := d.explorer.files[opened.ID]; file != nil && file.failure != "" {
			file.closeFilePDF()
			file.picture.closeView()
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

func openExternalFileTab(current *c.WorkspaceSession, candidate *c.FileTab) (*c.FileTab, *c.WorkspaceSession, error) {
	for _, item := range current.Tabs {
		if file, ok := item.(*c.FileTab); ok && file.ExternalPath != nil && *file.ExternalPath == *candidate.ExternalPath {
			next, err := core.ActivateWorkspaceTab(current, file.ID)
			return file, next, err
		}
	}
	next, err := core.InsertWorkspaceTab(current, candidate, "")
	return candidate, next, err
}

func terminalFileRequest(tab *c.FileTab) c.NativeTerminalRequest {
	return c.NativeTerminalRequest{WorkspaceID: tab.WorkspaceID, FileTabID: tab.ID, ExpectedPath: *tab.ExternalPath}
}

func (d *desktop) releaseTerminalFileAccess(tab *c.FileTab) {
	in := terminalFileRequest(tab)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = d.client.Request(ctx, "nativeTerminal.link.close", in, nil)
	}()
}

func (d *desktop) openExternalTerminalFileInSystem(tab *c.FileTab) {
	in := terminalFileRequest(tab)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var path string
		err := d.client.Request(ctx, "nativeTerminal.link.system", in, &path)
		mygo.RunOnMain(func() {
			if err == nil {
				err = mygo.Shell.OpenPath(path)
			}
			if err != nil {
				d.chatLinkError(err)
			}
		})
	}()
}

func (d *desktop) terminalLinkActions(target c.NativeTerminalLink) []u.ContextMenuAction {
	inAppKeys := shortcuts.Hint(shortcuts.OpenTerminalLinkInApp)
	systemKeys := shortcuts.Hint(shortcuts.OpenTerminalLinkInSystem)
	switch target.Kind {
	case "url":
		return []u.ContextMenuAction{
			{ID: "openBrowser", Label: d.tr.TerminalLinkInAppBrowser(), Icon: "Globe02Icon", HintKeys: inAppKeys, Disabled: !d.browser.canOpenLinks()},
			{ID: "openSystem", Label: d.tr.TerminalLinkSystemBrowser(), Icon: "LinkSquare01Icon", HintKeys: systemKeys},
		}
	case "file":
		return []u.ContextMenuAction{
			{ID: "openLink", Label: d.tr.TerminalOpenFileInApp(), Icon: "File01Icon", HintKeys: inAppKeys},
			{ID: "openSystem", Label: d.tr.TerminalOpenFileWithDefaultApp(), Icon: "LinkSquare01Icon", HintKeys: systemKeys},
		}
	case "workspace", "directory":
		inApp := u.ContextMenuAction{ID: "openLink", Label: d.tr.TerminalOpenFileInApp(), Icon: "Folder01Icon", HintKeys: inAppKeys}
		if target.WorkspaceID == "" {
			inApp.ID, inApp.Label = "addDirectory", d.tr.NavigationAddProject()
		}
		return []u.ContextMenuAction{inApp, {ID: "openSystem", Label: d.tr.TerminalOpenInSystem(), Icon: "LinkSquare01Icon", HintKeys: systemKeys}}
	default:
		return []u.ContextMenuAction{{ID: "openLink", Label: d.tr.FileExplorerOpenContainingFolder(), Icon: "FolderViewIcon"}}
	}
}
