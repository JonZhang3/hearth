package main

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) resetTerminalShellProfile(workspace string, tab *c.TerminalTab) {
	d.reconcileWorkspaceSession(workspace, func(session *c.WorkspaceSession) *c.WorkspaceSession {
		for i, item := range session.Tabs {
			current, ok := item.(*c.TerminalTab)
			if !ok || current.ID != tab.ID {
				continue
			}
			next, copy := *session, *current
			next.Tabs, copy.Panes = slices.Clone(session.Tabs), slices.Clone(current.Panes)
			for j := range copy.Panes {
				if copy.Panes[j].ID == current.ActivePaneID {
					copy.Panes[j].ShellProfileID = nil
				}
			}
			next.Tabs[i] = &copy
			return &next
		}
		return session
	}, func() { d.releaseTerminalView(tab.ID) })
}

func (d *desktop) openTerminalWorkspaceTarget(target c.NativeTerminalLink) {
	if target.Kind == "file" {
		d.openExplorerFileAt(d.explorerView(), target.RelativePath, target.Line, target.Column)
		return
	}
	if target.Kind == "directory" || target.Kind == "workspace" {
		next, err := core.OpenWorkspaceSidebarTool(d.data.Session, "file-explorer")
		if err != nil {
			d.chatLinkError(err)
			return
		}
		v := d.explorerView()
		if target.Kind == "directory" {
			d.loadExplorerDirectory(v, "", false)
			path := ""
			for _, part := range strings.Split(target.RelativePath, "/") {
				if path == "" {
					path = part
				} else {
					path += "/" + part
				}
				v.expanded[path] = true
				d.loadExplorerDirectory(v, path, false)
			}
			v.dirty = true
		}
		d.saveChatWorkspace(next)
	}
}

var terminalMenuItems = map[terminal.Action]struct{ id, icon string }{
	terminal.ActionCopy:        {"copy", "Copy01Icon"},
	terminal.ActionPaste:       {"paste", "ClipboardPasteIcon"},
	terminal.ActionSelectAll:   {"selectAll", "TextSelectionIcon"},
	terminal.ActionClearScreen: {"clear", "Delete02Icon"},
}

func (d *desktop) terminalMenu(ctx *n.Context, trigger n.Element, tab *c.TerminalTab, view *desktopTerminal, commands terminal.ContextMenu) {
	view.menu.FitContent = true
	chosen := d.theme.SecondaryContextMenuDynamic(ctx, &view.menu, trigger, func(opening bool) []u.ContextMenuAction {
		if view.linkTarget.Kind != "" {
			return d.terminalLinkActions(view.linkTarget)
		}
		if opening {
			view.menuLink = commands.Link()
		}
		link := view.menuLink
		standard := commands.Items()
		actions := make([]u.ContextMenuAction, 0, 12)
		for _, command := range standard {
			item := terminalMenuItems[command.Action]
			if command.Action == terminal.ActionClearScreen {
				actions = append(actions, u.ContextMenuAction{})
			}
			actions = append(actions, u.ContextMenuAction{ID: item.id, Label: command.Label, Icon: item.icon, Hint: command.Hint, Disabled: command.Disabled})
		}
		actions = append(actions, u.ContextMenuAction{})
		parsed, err := url.Parse(link)
		if err == nil && parsed.Host != "" && (strings.EqualFold(parsed.Scheme, "http") || strings.EqualFold(parsed.Scheme, "https")) {
			actions = append(actions, d.terminalLinkActions(c.NativeTerminalLink{Kind: "url"})...)
		} else if link != "" {
			actions = append(actions, u.ContextMenuAction{ID: "openLink", Label: d.tr.TerminalOpenLink(), Icon: "LinkSquare01Icon"})
		}
		actions = append(actions,
			u.ContextMenuAction{ID: "directory", Label: d.tr.ProjectAddSelectDirectory(), Icon: "Folder01Icon", Disabled: !d.canCreateTerminal() || d.busy},
			u.ContextMenuAction{ID: "interrupt", Label: "Interrupt (SIGINT)", Icon: "StopCircleIcon", Disabled: view.exited},
		)
		if view.window == nil {
			actions = append(actions, u.ContextMenuAction{ID: "detach", Label: d.tr.DetachedOpen(), Icon: "LinkSquare01Icon"},
				u.ContextMenuAction{ID: "terminateAll", Label: d.tr.ResourcesActionsTerminate(), Icon: "StopCircleIcon", Disabled: d.busy || d.terminalClose.open, Destructive: true})
		} else {
			actions = append(actions, u.ContextMenuAction{ID: "return", Label: d.tr.DetachedReturnToMain(), Icon: "ArrowLeft01Icon"})
		}
		return actions
	})
	d.theme.ContextMenuExit(ctx, &view.menu)
	target := view.linkTarget
	if !view.menu.Open {
		view.linkTarget = c.NativeTerminalLink{}
	}
	for action, item := range terminalMenuItems {
		if chosen == item.id {
			commands.Run(action)
			return
		}
	}
	stream := view.stream
	switch chosen {
	case "openLink", "openBrowser", "openSystem", "addDirectory":
		d.activateTerminalLink(view, view.menuLink, chosen, target, 0, 0)
	case "directory":
		d.pickTerminalDirectory()
	case "interrupt":
		go func() {
			in := stream.input
			in.Signal = "interrupt"
			if err := stream.request("signal", in, nil); err != nil {
				mygo.RunOnMain(func() { d.chatLinkError(err) })
			}
		}()
	case "detach":
		d.detachTerminal(tab, view)
	case "return":
		view.window.Close()
	case "terminateAll":
		d.confirmTerminalInventory()
	}
}

func (d *desktop) confirmTerminalInventory() {
	d.busy = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var targets []c.NativeTerminalTarget
		err := d.client.Request(ctx, "nativeTerminal.inventory", struct{}{}, &targets)
		mygo.RunOnMain(func() {
			d.busy = false
			if err != nil {
				d.chatLinkError(err)
			} else if len(targets) > 0 {
				d.terminalClose.targets, d.terminalClose.processes, d.terminalClose.open = targets, nil, true
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) terminateTerminalInventory(targets []c.NativeTerminalTarget) {
	d.busy = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		var results []c.NativeTerminalTermination
		err := d.client.Request(ctx, "nativeTerminal.terminate", c.NativeTerminalRequest{Targets: targets}, &results)
		mygo.RunOnMain(func() {
			d.busy = false
			if err != nil {
				d.chatLinkError(err)
				return
			}
			failed := []string{}
			var next *c.WorkspaceSession
			if d.data != nil {
				next = d.data.Session
			}
			for _, result := range results {
				if result.Error != "" {
					failed = append(failed, result.Title)
					continue
				}
				d.releaseTerminalView(result.TabID)
				if next != nil && next.WorkspaceID == result.WorkspaceID {
					if changed, _ := core.RemoveWorkspaceTabFromSession(next, result.TabID); changed != nil {
						next = changed
					}
				}
			}
			if d.data != nil && next != nil {
				d.data.Session = next
			}
			count := len(results) - len(failed)
			if len(failed) > 0 {
				d.toasts.Show(u.ToastError, d.tr.ResourcesActionsPartial(count, strings.Join(failed, ", ")), u.ToastOptions{})
			} else {
				d.toasts.Show(u.ToastSuccess, d.tr.ResourcesActionsTerminated(count), u.ToastOptions{})
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) finishTerminalsBeforeClose() bool {
	if d.terminalShutdownDone {
		return true
	}
	if d.terminalShutdownStarted {
		return false
	}
	d.terminalShutdownStarted = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		err := d.client.Request(ctx, "nativeTerminal.shutdown", struct{}{}, nil)
		mygo.RunOnMain(func() {
			d.terminalShutdownStarted = false
			if err != nil {
				d.chatLinkError(err)
				return
			}
			d.terminalShutdownDone = true
			for _, view := range d.terminals {
				view.cancel()
			}
			d.window.Close()
		})
	}()
	return false
}

func (d *desktop) pasteTerminalImage(stream *terminalStream, data transfer.Data) bool {
	if text, _ := data.Read(transfer.Text); len(text) > 0 {
		return false
	}
	image, err := data.Read(transfer.PNG)
	if err != nil {
		return false
	}
	go func() {
		in := stream.input
		in.Data = image
		var path string
		err := stream.request("pasteImage", in, &path)
		mygo.RunOnMain(func() {
			if stream.ctx.Err() != nil {
				return
			}
			if err != nil {
				d.chatLinkError(err)
			} else {
				stream.term.Paste("'" + strings.ReplaceAll(path, "'", "'\\''") + "'")
			}
		})
	}()
	return true
}

func (d *desktop) pickTerminalDirectory() {
	if d.data == nil || d.data.Session == nil {
		return
	}
	workspace := d.data.Session.WorkspaceID
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: d.tr.ProjectAddSelectDirectory(), Directory: true})
		mygo.RunOnMain(func() {
			if err == nil && len(paths) == 1 && d.data != nil && d.data.Session != nil && d.data.Session.WorkspaceID == workspace {
				d.createTerminalAt(nil, d.tr.TerminalName(), c.TerminalCwd{Kind: "fixed", Path: paths[0]})
			}
		})
	}()
}

func (d *desktop) detachTerminal(tab *c.TerminalTab, view *desktopTerminal) {
	if view.window != nil || view.term == nil {
		return
	}
	window := mygo.NewWindow(mygo.WindowOptions{Title: d.terminalDisplayTitle(tab), Width: 820, Height: 540, Content: n.View(func(ctx *n.Context) {
		d.renderTerminalView(ctx, tab, view)
	})})
	view.window = window
	view.menu = u.ContextMenuState{}
	window.OnClosed(func() {
		view.window = nil
		view.menu = u.ContextMenuState{}
		// Return keyboard ownership after AppKit has finished closing the child.
		go mygo.RunOnMain(func() {
			if d.terminals[tab.ID] != view || d.terminalShutdownStarted || d.window == nil {
				return
			}
			d.window.Focus()
			d.window.Invalidate()
		})
	})
	d.window.Invalidate()
	window.Show()
	window.Focus()
}
