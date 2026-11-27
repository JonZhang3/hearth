package main

import (
	"context"
	"strings"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// chatTerminalsConfirm asks before an action that deletes a Chat's view while
// Terminals there still run processes: Terminals belong to their Chat, so
// they end with it.
type chatTerminalsConfirm struct {
	open     bool
	dialog   u.DialogState
	busy     []c.NativeTerminalBusyTab
	finish   func(bool)
	checking map[string]bool
}

// endingChatTerminals runs proceed once the person agrees to end the Chat's
// running Terminals, or at once when none runs. A failed check stops there.
func (d *desktop) endingChatTerminals(worktree, thread string, proceed func()) {
	d.checkChatTerminals(worktree, thread, func(confirmed bool) {
		if confirmed {
			proceed()
		}
	})
}

func (d *desktop) checkChatTerminals(worktree, thread string, finish func(bool)) {
	s := &d.chatTerminals
	if s.checking[thread] || s.open {
		return
	}
	if s.checking == nil {
		s.checking = map[string]bool{}
	}
	s.checking[thread] = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		busy, err := d.client.InspectChatTerminals(ctx, worktree, thread)
		mygo.RunOnMain(func() {
			delete(s.checking, thread)
			switch {
			case err != nil:
				finish(false)
				d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.chat"), u.ToastOptions{})
			case len(busy) == 0:
				finish(true)
			default:
				s.busy, s.finish, s.open = busy, finish, true
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) chatTerminalsDialog(ctx *n.Context) {
	s, t, tr := &d.chatTerminals, d.theme, d.tr
	if s.finish == nil {
		return
	}
	names := make([]string, 0, len(s.busy))
	for _, tab := range s.busy {
		names = append(names, terminalTerminationName(tab.NativeTerminalTarget))
	}
	description := tr.ChatTerminalsEndDescription(len(s.busy), strings.Join(names, ", "))
	options := u.AlertDialogOptions{Title: tr.ChatTerminalsEndTitle(), Description: description}
	t.AlertDialogContent(ctx, &s.dialog, &s.open, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() { t.AlertDialogTitle(ctx, options.Title); t.AlertDialogDescription(ctx, description) })
		t.AlertDialogFooter(ctx, options).Children(func() {
			t.AlertDialogCancel(ctx, &s.open, options, u.ButtonOptions{Label: tr.CommonCancel()})
			if t.AlertDialogAction(ctx, &s.open, options, u.ButtonOptions{Label: tr.ChatTerminalsEndConfirm(), Variant: u.ButtonDestructive}, true).Clicked() {
				finish := s.finish
				s.finish, s.busy = nil, nil
				finish(true)
			}
		})
	})
	if !s.open && s.finish != nil {
		finish := s.finish
		s.finish, s.busy = nil, nil
		finish(false)
	}
}
