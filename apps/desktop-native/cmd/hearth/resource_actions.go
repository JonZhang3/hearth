package main

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type resourceAction uint8

const (
	resourceRestart resourceAction = iota + 1
	resourceTerminate
)

type resourceActionView struct {
	kind       resourceAction
	open, busy bool
	dialog     u.DialogState
}

func (d *desktop) resourceActionDetails(kind resourceAction) (label, description, icon string) {
	if kind == resourceRestart {
		return d.tr.ResourcesActionsRestart(), d.tr.ResourcesActionsRestartDescription(), "ReloadIcon"
	}
	return d.tr.ResourcesActionsTerminate(), d.tr.ResourcesActionsTerminateDescription(), "Delete02Icon"
}

func (d *desktop) resourceActionsPending(kind resourceAction) bool {
	return d.resourceUsage.action.busy || d.terminalClose.inventoryBusy || d.terminalClose.open ||
		len(d.closingTerminals) != 0 || len(d.terminatingTerminals) != 0 ||
		d.runtimeRecoveryPending || d.applicationWorkPending() ||
		kind == resourceRestart && d.runtimeRestartWritesPending()
}

func (d *desktop) runtimeRestartWritesPending() bool {
	return d.sidebarProviders.updating || d.sourceControl.writes != 0 || d.fileOperationsPending()
}

func (d *desktop) resourceRestartActive() bool {
	action := &d.resourceUsage.action
	return action.busy && action.kind == resourceRestart
}

func (d *desktop) fileOperationsPending() bool {
	if d.explorer.autoSave.busy || d.explorer.entryWrites != 0 || len(d.explorer.mutations) != 0 {
		return true
	}
	for _, file := range d.explorer.files {
		if file.saving {
			return true
		}
	}
	return false
}

func (d *desktop) resourceActionButton(ctx *n.Context, kind resourceAction) {
	t, v := d.theme, &d.resourceUsage
	label, _, icon := d.resourceActionDetails(kind)
	button := t.Button(ctx, u.ButtonOptions{
		Label: label, Variant: u.ButtonGhost, Size: "icon-sm",
		Disabled: d.resourceActionsPending(kind) || v.action.open,
		Children: func() { n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true) },
	})
	if t.Tooltip(ctx, button, label).Clicked() && !v.action.open {
		v.action.kind, v.action.open = kind, true
		v.open = false

	}
}

func (d *desktop) resourceActionDialog(ctx *n.Context) {
	v, t, tr := &d.resourceUsage, d.theme, d.tr
	a := &v.action
	if a.kind == 0 {
		return
	}
	title, description, _ := d.resourceActionDetails(a.kind)
	if a.kind == resourceRestart {
		title = tr.ResourcesActionsRestartTitle()
	}
	options := u.AlertDialogOptions{
		Title: title, Description: description,
		AllowDismiss: func(u.DialogDismissReason) bool { return !a.busy },
	}
	wasOpen := a.open
	t.AlertDialogContent(ctx, &a.dialog, &a.open, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, title)
			t.AlertDialogDescription(ctx, description)
		})
		t.AlertDialogFooter(ctx, options).Children(func() {
			t.AlertDialogCancel(ctx.Key("cancel"), &a.open, options, u.ButtonOptions{Label: tr.ResourcesActionsCancel(), Disabled: a.busy})
			label := tr.ResourcesActionsConfirm()
			if a.busy {
				label = tr.ResourcesActionsWorking()
			}
			confirm := t.AlertDialogAction(ctx.Key("confirm"), &a.open, options, u.ButtonOptions{
				Label: label, Variant: u.ButtonDestructive, Disabled: d.resourceActionsPending(a.kind) || !a.open,
			}, true)
			if confirm.Clicked() {
				d.runResourceAction()
			}
		})
	})
	if wasOpen && !a.open {
		d.reopenResourcePanel()
	}
}

func (d *desktop) reopenResourcePanel() {
	d.resourceUsage.open = !d.settings.open
	d.refreshResourceUsage()
}

func (d *desktop) runResourceAction() {
	v := &d.resourceUsage.action
	if !v.open || d.resourceActionsPending(v.kind) {
		return
	}
	v.busy = true
	switch v.kind {
	case resourceRestart:
		// Flush current file recovery copies before disconnecting. The normal
		// workspace draft writer keeps their revision and owner checks intact.
		for _, file := range d.explorer.files {
			d.writeFileDraft(file)
		}
		d.restartAfterFileDrafts(time.Now().Add(6 * time.Second))
	case resourceTerminate:
		go d.terminateResourceTerminals()
	}
}

func (d *desktop) restartAfterFileDrafts(deadline time.Time) {
	if d.fileOperationsPending() || d.pendingFileDrafts() {
		if time.Now().After(deadline) {
			d.finishResourceAction(errors.New("File draft recovery is unavailable"), u.ToastError, "")
			return
		}
		time.AfterFunc(50*time.Millisecond, func() {
			mygo.RunOnMain(func() { d.restartAfterFileDrafts(deadline) })
		})
		return
	}
	owners := make([]*app.ChatDraftOwner, 0, len(d.chat.views))
	for _, view := range d.chat.views {
		if view.draft != nil && view.draft.Snapshot().Dirty {
			owners = append(owners, view.draft)
		}
	}
	go func() {
		flush, cancelFlush := context.WithTimeout(context.Background(), 8*time.Second)
		var err error
		for _, owner := range owners {
			if err = owner.Flush(flush); err != nil {
				break
			}
		}
		cancelFlush()
		mygo.RunOnMain(func() {
			if err != nil {
				d.finishResourceAction(err, u.ToastError, "")
				return
			}
			d.restartAfterChatDrafts()
		})
	}()
}

func (d *desktop) restartAfterChatDrafts() {
	// Recheck after asynchronous draft flushes. The restart action keeps new
	// file and Git writes out until the replacement is ready.
	if d.runtimeRestartWritesPending() || d.pendingFileDrafts() || d.runtimeRecoveryPending || d.applicationWorkPending() {
		d.finishResourceAction(errors.New("Workspace operations are still pending"), u.ToastError, "")
		return
	}
	go func() {
		// The shared restart operation owns the shutdown and recovery deadline.
		_, err := d.client.RestartRuntime(context.Background(), func() error {
			blocked := true
			mygo.RunOnMain(func() { blocked = d.runtimeRestartWritesPending() || d.pendingFileDrafts() })
			if blocked {
				return errors.New("Provider maintenance or workspace writes are still pending")
			}
			return nil
		})
		mygo.RunOnMain(func() {
			d.finishResourceAction(err, u.ToastSuccess, d.tr.ResourcesActionsRestarted())
		})
	}()
}

func (d *desktop) terminateResourceTerminals() {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var result c.NativeTerminalBatchResult
	err := d.client.Request(ctx, "nativeTerminal.terminateAll", struct{}{}, &result)
	mygo.RunOnMain(func() {
		byWorkspace := make(map[string][]string)
		for _, target := range result.ClosedTabs {
			byWorkspace[target.WorkspaceID] = append(byWorkspace[target.WorkspaceID], target.TabID)
		}
		for workspace, retired := range byWorkspace {
			d.applyTerminalRetirements(workspace, retired)
		}
		if result.PersistencePending && err == nil {
			err = errors.New("Terminal retirements could not be persisted")
		}
		if result.RemainingTabs > 0 {
			d.finishResourceAction(err, u.ToastError, d.tr.ResourcesActionsPartial(result.ExitedSessions, strconv.Itoa(result.RemainingTabs)))
		} else {
			d.finishResourceAction(err, u.ToastSuccess, d.tr.ResourcesActionsTerminated(result.ExitedSessions))
		}
	})
}

func (d *desktop) finishResourceAction(err error, tone u.ToastType, message string) {
	a := &d.resourceUsage.action
	a.busy = false
	defer d.resumeApplicationClose()
	if err != nil {
		label := d.tr.ResourcesActionsFailed()
		var failure *c.RuntimeError
		if errors.As(err, &failure) && failure.Code == "TERMINAL_RESTART_BLOCKED" {
			label = d.tr.ResourcesActionsRestartTerminalPending()
		}
		d.toasts.Show(u.ToastError, label, u.ToastOptions{})
	} else {
		a.open = false
		d.toasts.Show(tone, message, u.ToastOptions{})
		d.reopenResourcePanel()
	}
	d.window.Invalidate()
}
