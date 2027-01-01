package main

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) resetTerminalShellProfile(worktree string, tab *c.TerminalTab) {
	d.reconcileChatView(worktree, func(session *c.ChatView) *c.ChatView {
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

func (d *desktop) openTerminalWorktreeTarget(target c.TerminalLink) {
	if target.Kind == "file" {
		d.openExplorerFileAt(d.explorerView(), target.RelativePath, target.Line, target.Column, false)
		return
	}
	if target.Kind == "directory" || target.Kind == "worktree" {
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
		d.showPanelCheckout(target.WorktreeID)
		d.openViewTool(target.WorktreeID, "file-explorer")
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
			return d.terminalLinkActions(view.linkTarget, d.chatWorktreeIsLocal(view.worktreeID))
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
			actions = append(actions, d.terminalLinkActions(c.TerminalLink{Kind: "url"}, true)...)
		} else if link != "" {
			actions = append(actions, u.ContextMenuAction{ID: "openLink", Label: d.tr.TerminalOpenLink(), Icon: "LinkSquare01Icon"})
		}
		actions = append(actions,
			u.ContextMenuAction{ID: "directory", Label: d.tr.ProjectAddSelectDirectory(), Icon: "Folder01Icon", Disabled: !d.canCreateTerminal() || !d.chatWorktreeIsLocal(view.worktreeID)},
			u.ContextMenuAction{ID: "interrupt", Label: "Interrupt (SIGINT)", Icon: "StopCircleIcon", Disabled: view.exited},
		)
		if view.window == nil {
			actions = append(actions, u.ContextMenuAction{ID: "detach", Label: d.tr.DetachedOpen(), Icon: "LinkSquare01Icon"},
				u.ContextMenuAction{ID: "terminateAll", Label: d.tr.ResourcesActionsTerminate(), Icon: "StopCircleIcon", Disabled: d.resourceUsage.action.busy || d.terminalClose.inventoryBusy || d.terminalClose.open || len(d.terminatingTerminals) != 0, Destructive: true})
		} else {
			actions = append(actions, u.ContextMenuAction{ID: "return", Label: d.tr.DetachedReturnToMain(), Icon: "ArrowLeft01Icon"})
		}
		return actions
	})
	d.theme.ContextMenuExit(ctx, &view.menu)
	target := view.linkTarget
	if !view.menu.Open {
		view.linkTarget = c.TerminalLink{}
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
				mygo.RunOnMain(func() { d.toastError(d.tr.ErrorTitlesInterruptTerminal(), err, "userErrors.files") })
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
	if d.resourceUsage.action.busy || d.terminalClose.inventoryBusy || len(d.terminatingTerminals) != 0 {
		return
	}
	d.terminalClose.inventoryBusy = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var targets []c.TerminalTarget
		err := d.client.Request(ctx, "terminal.inventory", struct{}{}, &targets)
		mygo.RunOnMain(func() {
			d.terminalClose.inventoryBusy = false
			if err != nil {
				d.toastError(d.tr.ErrorTitlesListTerminals(), err, "userErrors.files")
			} else if len(targets) > 0 {
				d.terminalClose.queue = append(d.terminalClose.queue, terminalCloseRequest{targets: targets})
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) terminateTerminalInventory(targets []c.TerminalTarget) {
	if len(targets) == 0 || len(d.terminatingTerminals) != 0 {
		return
	}
	byWorktree := make(map[string][]c.TerminalTarget)
	d.terminatingTerminals = make(map[viewTabTarget]bool)
	var failed []string
	for _, target := range targets {
		if d.worktreeBusy(target.WorktreeID) {
			failed = append(failed, terminalTerminationName(target))
			continue
		}
		// The Worktree queue lets an earlier single-tab check finish first.
		// Batch confirmation still covers its target, including running tasks.
		d.terminatingTerminals[viewTabTarget{target.WorktreeID, target.TabID}] = true
		byWorktree[target.WorktreeID] = append(byWorktree[target.WorktreeID], target)
	}
	d.terminalClose.queue = slices.DeleteFunc(d.terminalClose.queue, func(request terminalCloseRequest) bool {
		return d.terminatingTerminals[viewTabTarget{request.worktreeID, request.tabID}]
	})
	pending, count := len(byWorktree), 0
	showResult := func() {
		if len(failed) > 0 {
			d.toasts.Show(u.ToastError, d.tr.ResourcesActionsPartial(count, strings.Join(failed, ", ")), u.ToastOptions{})
		} else {
			d.toasts.Show(u.ToastSuccess, d.tr.ResourcesActionsTerminated(count), u.ToastOptions{})
		}
	}
	if pending == 0 {
		showResult()
	}
	for worktree, owned := range byWorktree {
		var results []c.TerminalTermination
		d.enqueueWorktreeOperation(worktree, func(ctx context.Context) (*c.ChatView, error) {
			requestCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			defer cancel()
			return nil, d.client.Request(requestCtx, "terminal.terminate", c.TerminalRequest{Targets: owned}, &results)
		}, func(error) {
			var retired []string
			for _, target := range owned {
				delete(d.terminatingTerminals, viewTabTarget{target.WorktreeID, target.TabID})
				i := slices.IndexFunc(results, func(result c.TerminalTermination) bool { return result.TabID == target.TabID })
				if i < 0 || results[i].Error != "" {
					failed = append(failed, terminalTerminationName(target))
					continue
				}
				retired = append(retired, target.TabID)
				count++
			}
			d.applyTerminalRetirements(worktree, retired)
			pending--
			if pending == 0 {
				showResult()
			}
		})
	}
}

func terminalTerminationName(target c.TerminalTarget) string {
	if target.Title != "" {
		return target.Title
	}
	return target.TabID
}

func (d *desktop) finishTerminalsBeforeClose() bool {
	if d.quitRequest.background {
		return true // They belong to the Runtime, which goes on.
	}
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
		err := d.client.Request(ctx, "terminal.shutdown", struct{}{}, nil)
		mygo.RunOnMain(func() {
			if d.completeTerminalShutdown(err) {
				d.resumeApplicationClose()
			}
		})
	}()
	return false
}

func (d *desktop) completeTerminalShutdown(err error) (resumeClose bool) {
	d.terminalShutdownStarted = false
	if err != nil {
		if d.browser.quitRequested {
			d.cancelApplicationClose(err)
		}
		d.toastError(d.tr.ErrorTitlesQuit(), err, "userErrors.files")
		d.window.Invalidate()
		return false
	}
	d.terminalShutdownDone = true
	for _, view := range d.terminals {
		view.cancel()
	}
	// The Runtime cannot restart PTYs after this point, so the quit resumes
	// even if another close guard reset the request meanwhile.
	return true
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
				d.toastError(d.tr.ErrorTitlesPasteImage(), err, "userErrors.files")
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
	worktree := d.data.Session.WorktreeID
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: d.tr.ProjectAddSelectDirectory(), Directory: true})
		mygo.RunOnMain(func() {
			if err == nil && len(paths) == 1 && d.data != nil && d.data.Session != nil && d.data.Session.WorktreeID == worktree {
				d.createTerminalAt(c.TerminalCwd{Kind: "fixed", Path: paths[0]})
			}
		})
	}()
}

func (d *desktop) detachTerminal(tab *c.TerminalTab, view *desktopTerminal) {
	if view.window != nil || view.term == nil {
		return
	}
	var toaster u.ToasterState
	window := mygo.NewWindow(mygo.WindowOptions{Title: d.terminalDisplayTitle(tab), Width: 820, Height: 540, Content: n.View(func(ctx *n.Context) {
		ctx.SetZoom(d.interfaceZoom())
		d.theme.Apply(ctx)
		d.dispatchDetachedShortcuts(ctx, view)
		d.renderTerminalView(ctx, tab, view)
		d.zoomLabel(ctx)
		d.renderToasts(ctx, view.window, &toaster, false)
	})})
	view.window = window
	d.setWindowIcon(window)
	view.menu = u.ContextMenuState{}
	window.OnFocus(func() { d.setToastWindow(window) })
	window.OnClosed(func() {
		if d.toastWindow == window {
			d.setToastWindow(d.window)
		}
		view.window = nil
		view.menu = u.ContextMenuState{}
		// Return keyboard ownership after AppKit has finished closing the child.
		go mygo.RunOnMain(func() {
			// A main window the user hid stays hidden.
			if d.terminals[tab.ID] != view || d.terminalShutdownStarted || d.window == nil || !d.window.IsVisible() {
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
