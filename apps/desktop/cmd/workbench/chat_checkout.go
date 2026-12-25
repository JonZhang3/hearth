package main

import (
	"context"
	"errors"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

// checkoutState is how far a Chat is with the branch or the Worktree it starts
// in.
type checkoutState struct {
	// saving has wanted, the latest choice, on its way to Runtime.
	saving bool
	wanted *c.ChatCheckout
	// saved is what waits for the choice to be saved.
	saved []func()
	// preparing holds the Composer until the plan is carried out; created is
	// the new Worktree the Chat is on its way to.
	preparing bool
	created   string
}

// plannedCheckout is what the unsent Chat has checked out for it, if any.
func (view *chatView) plannedCheckout() *c.ChatCheckout {
	if view.checkout.saving {
		return view.checkout.wanted
	}
	return view.snapshot.Thread.Checkout
}

// planCheckout records what the Chat's first message has checked out. Changes
// made meanwhile are saved in turn, so the last one stands.
func (d *desktop) planCheckout(view *chatView, plan *c.ChatCheckout) {
	s := &view.checkout
	if view.composerHeld || view.sending {
		return
	}
	s.wanted = plan
	if s.saving {
		return
	}
	s.saving = true
	d.saveCheckout(view)
}

func (d *desktop) saveCheckout(view *chatView) {
	s := &view.checkout
	plan := s.wanted
	thread := view.snapshot.Thread.ID
	d.runCloseWork(func() {
		var snapshot c.ChatThreadSnapshot
		err := d.client.Request(context.Background(), c.ChatCheckoutPlanMethod, c.ChatCheckoutInput{ThreadID: thread, Checkout: plan}, &snapshot)
		mygo.RunOnMain(func() {
			if err == nil {
				d.acceptChat(view, &snapshot)
			}
			if err == nil && s.wanted != plan {
				d.saveCheckout(view)
				return
			}
			saved := s.saved
			s.saving, s.wanted, s.saved = false, nil, nil
			d.showChatError(d.tr.ErrorTitlesChatSettings(), err)
			d.window.Invalidate()
			if err == nil {
				for _, then := range saved {
					then()
				}
			}
		})
	})
}

// unsentChatTab finds the Tab, or the new-chat page, that shows view's Chat.
func (d *desktop) unsentChatTab(view *chatView) *c.ChatTab {
	thread := view.snapshot.Thread.ID
	for _, l := range d.chat.landing {
		if l.ready() && l.tab.ThreadID == thread {
			return &l.tab
		}
	}
	if session := d.presentedChatView(); session != nil {
		for _, item := range session.Tabs {
			if tab, ok := item.(*c.ChatTab); ok && tab.ThreadID == thread {
				return tab
			}
		}
	}
	return nil
}

// chatCheckingOut reports a draft on its way to its new Worktree, which
// no other new-chat page may take meanwhile.
func (d *desktop) chatCheckingOut() bool {
	for _, view := range d.chat.views {
		if view.checkout.preparing {
			return true
		}
	}
	return false
}

// startCheckout switches the branch the unsent Chat asked for, or creates its
// Worktree and takes the Chat there, then runs then. A failure leaves the Chat
// unsent, and trying again repeats nothing that was done. title heads the
// failure.
func (d *desktop) startCheckout(view *chatView, title string, then func()) {
	s := &view.checkout
	if s.saving {
		s.saved = append(s.saved, func() { d.startCheckout(view, title, then) })
		return
	}
	if view.snapshot != nil && view.plannedCheckout() == nil {
		then()
		return
	}
	tab := d.unsentChatTab(view)
	if tab == nil || view.composerHeld || !canMoveEmptyChat(view) {
		d.toasts.Show(u.ToastError, title, u.ToastOptions{Description: d.tr.UserErrorsBusy()})
		return
	}
	create := func() { d.prepareCheckout(tab, view, title, then) }
	if !view.plannedCheckout().NewWorktree {
		// The Chat stays, with what it has open.
		create()
		return
	}
	if d.isChatLanding(tab) {
		d.leaveDraftPage(tab.WorktreeID, create)
		return
	}
	d.endingChat(tab.WorktreeID, tab.ThreadID, false, create)
}

func (d *desktop) prepareCheckout(tab *c.ChatTab, view *chatView, title string, then func()) {
	s := &view.checkout
	if view.composerHeld || s.saving || !canMoveEmptyChat(view) || view.snapshot.Thread.Checkout == nil {
		d.toasts.Show(u.ToastError, title, u.ToastOptions{Description: d.tr.UserErrorsBusy()})
		return
	}
	var hosts []string
	if project, worktree := d.worktreeByID(tab.WorktreeID); project != nil && worktree != nil {
		if binding := worktreeBinding(*project, *worktree); binding != nil && binding.Host.ConnectionProfileID != nil {
			hosts = append(hosts, *binding.Host.ConnectionProfileID)
		}
	}
	view.composerMenu.close()
	newWorktree := view.snapshot.Thread.Checkout.NewWorktree
	view.composerHeld, s.preparing = true, true
	release := d.authorizeSSH(hosts)
	d.window.Invalidate()
	fail := func(err error) {
		view.composerHeld, s.preparing = false, false
		d.focusRecoveredChat(view)
		if !sshSignInCanceled(err) {
			d.toasts.Show(u.ToastError, title, u.ToastOptions{Description: d.checkoutFailure(err, newWorktree)})
		}
		d.window.Invalidate()
	}
	d.runCloseWork(func() {
		// Runtime reads the files the draft names from what is saved.
		err := view.draft.Flush(context.Background())
		var result c.ChatCheckoutResult
		if err == nil {
			err = d.client.Request(context.Background(), c.ChatCheckoutPrepareMethod, c.ChatCheckoutInput{ThreadID: tab.ThreadID}, &result)
		}
		mygo.RunOnMain(func() {
			release()
			if err != nil {
				fail(err)
				return
			}
			if created := result.Created; created != nil {
				d.adoptProject(created.Project)
				if created.Warning != nil {
					d.toasts.Show(u.ToastWarning, d.tr.UserErrorsWorktreeFetch(), u.ToastOptions{})
				}
				s.created = created.Worktree.ID
				d.enterNewWorktree(tab, view, time.Now().Add(15*time.Second), fail, then)
				return
			}
			if !result.Switched.StatusUnavailable {
				d.applySourceWorktreeRevision(tab.WorktreeID, result.Switched.Status)
			}
			d.invalidateComposerBranches(tab.WorktreeID)
			d.acceptChat(view, result.Snapshot)
			view.composerHeld, s.preparing = false, false
			d.window.Invalidate()
			then()
		})
	})
}

// enterNewWorktree moves the Chat once nothing else changes its Worktree.
func (d *desktop) enterNewWorktree(tab *c.ChatTab, view *chatView, deadline time.Time, fail func(error), then func()) {
	s := &view.checkout
	view.composerHeld = false
	if d.chatMoveBusy(view) || d.worktreeBusy(s.created) || d.worktreeWritePending(s.created) {
		view.composerHeld = true
		if time.Now().After(deadline) {
			fail(&c.RuntimeError{Code: "CHAT_DRAFT_BUSY", Message: "The Chat is busy."})
			return
		}
		time.AfterFunc(50*time.Millisecond, func() {
			mygo.RunOnMain(func() { d.enterNewWorktree(tab, view, deadline, fail, then) })
		})
		return
	}
	d.moveEmptyChat(tab, view, s.created, nil, func(moved bool) {
		s.preparing = false
		if moved {
			then()
		}
	})
}

func (d *desktop) checkoutFailure(err error, newWorktree bool) string {
	var failure *c.RuntimeError
	if errors.As(err, &failure) {
		path, _ := failure.Details["path"].(string)
		switch {
		case failure.Code == "CHAT_WORKTREE_PATH_MISSING":
			return d.tr.ChatCreatedWorktreeFileMissing(path)
		case failure.Code == "WORKTREE_PATH_MISSING" && newWorktree:
			return d.tr.ChatNewWorktreeFileMissing(path)
		case failure.Code == "WORKTREE_PATH_MISSING":
			return d.tr.ChatSwitchFileMissing(path)
		}
	}
	if !newWorktree {
		return d.tr.UserError(err, "userErrors.git")
	}
	return d.tr.UserError(err, "userErrors.project")
}
