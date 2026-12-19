package main

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (view *chatView) invalidateSessionAccess() {
	view.sessionAccessGeneration++
	view.afterSessionAccess = nil
	view.sessionAccessPending = false
	view.sessionAccess = ""
}

// recheckSessionAccessAfterTurn schedules a fresh inspection once a Turn
// settles. A Turn that just ran proves the session was writable, so an
// available or unknown result stays presented while the check runs; clearing
// it would hide the details card and reflow the transcript for one round trip.
func (view *chatView) recheckSessionAccessAfterTurn() {
	switch view.sessionAccess {
	case "", "available", "unknown":
		view.sessionAccessGeneration++
		view.sessionAccessPending = false
		if view.sessionAccess == "" {
			view.sessionAccess = "available"
		}
		view.sessionAccessStale = true
	default:
		view.invalidateSessionAccess()
	}
}

// sessionAccessInspectable reports a Chat whose Provider session can be
// inspected: a local, idle Chat outside the explicit writer-retry flow.
func (view *chatView) sessionAccessInspectable() bool {
	thread := view.snapshot.Thread
	return !view.snapshot.Execution.TranscriptOnly() && thread.ComposerBlock != "active-writer" && thread.Status != "running"
}

// sessionAccessResolving reports a Chat whose first Provider session check is
// still outstanding, so whether it was archived or deleted is not known yet.
func (view *chatView) sessionAccessResolving() bool {
	return view.sessionAccess == "" && view.sessionAccessInspectable() &&
		(view.snapshot.Thread.MessageCount > 0 || view.snapshot.HasConversationActivity())
}

// refreshChatSessionAccess re-checks a Chat that was already inspected, since
// another app may have archived or deleted its Provider session after the last
// check. Writer conflicts keep their explicit retry flow, and a recent result
// is reused so switching tabs does not rerun the inspection each time.
func (d *desktop) refreshChatSessionAccess(view *chatView) {
	if view.sessionAccess != "" && view.sessionAccess != "occupied" && view.sessionAccessInspectable() &&
		time.Since(view.sessionAccessCheckedAt) >= 5*time.Second {
		d.inspectChatSessionAccess(view)
	}
}

// resumeSessionNavigation runs the latest requested departure after a pending
// inspection or restore has established whether this Chat is archived or deleted.
func (view *chatView) resumeSessionNavigation() {
	if next := view.afterSessionAccess; next != nil {
		view.afterSessionAccess = nil
		next()
	}
}

func (d *desktop) inspectChatSessionAccess(view *chatView) {
	if view.sessionAccessPending {
		return
	}
	generation := view.sessionAccessGeneration
	retry := view.snapshot.Thread.ComposerBlock == "active-writer"
	id := view.snapshot.Thread.ID
	view.sessionAccessPending = true
	view.sessionAccessStale = false
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var access c.ChatSessionAccess
		var snapshot *c.ChatThreadSnapshot
		var err error
		if retry {
			snapshot = &c.ChatThreadSnapshot{}
			err = d.client.Request(ctx, "chat.session.retry", map[string]string{"threadId": id}, snapshot)
		} else {
			err = d.client.Request(ctx, "chat.sessionAccess.inspect", map[string]string{"threadId": id}, &access)
		}
		mygo.RunOnMain(func() {
			if d.chat.views[id] != view || generation != view.sessionAccessGeneration {
				return
			}
			view.sessionAccessPending = false
			view.sessionAccessCheckedAt = time.Now()
			if retry && err == nil {
				d.acceptChat(view, snapshot)
				if view.snapshot.Thread.ComposerBlock == "" {
					view.sessionAccess = "available"
					d.focusRecoveredChat(view)
				}
			} else if err == nil {
				if view.sessionAccess == "occupied" && access.Status == "unknown" {
					d.toasts.Show(u.ToastWarning, d.tr.ChatResponseWriterRetryFailed(), u.ToastOptions{})
				} else {
					view.sessionAccess = access.Status
				}
			} else {
				if retry || view.sessionAccess == "occupied" || view.sessionAccess == "account_missing" {
					d.toasts.Show(u.ToastError, d.tr.ChatResponseWriterRetryFailed(), u.ToastOptions{})
				} else if view.sessionAccess != "archived" && view.sessionAccess != "missing" {
					// A failed re-check must not reveal a session already known to be gone.
					view.sessionAccess = "unknown"
				}
			}
			view.resumeSessionNavigation()
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) chatWriterNotice(ctx *n.Context, view *chatView) {
	tr := d.tr
	d.chatNoticeCard(ctx, "SquareLock01Icon", tr.ChatResponseWriterTitle(), tr.ChatResponseWriterDescription(), view.sessionAccessPending, func() {
		t := d.theme
		opts := u.ButtonOptions{Label: tr.ChatResponseWriterRetry(), Variant: u.ButtonGhost, Size: "sm", Disabled: view.sessionAccessPending}
		if view.sessionAccessPending {
			opts.Children = func() { t.Spinner(ctx, tr.ChatResponseWriterRetry()) }
		}
		if t.Button(ctx, opts).Clicked() {
			d.inspectChatSessionAccess(view)
		}
	})
}

// chatNoticeCard replaces the Composer with an explanation of why the Chat
// cannot continue here. action, when set, renders behind a divider.
func (d *desktop) chatNoticeCard(ctx *n.Context, icon, title, description string, busy bool, action func()) {
	t := d.theme
	n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center).Gap(16).Padding(16, 20).
		Margin(0, 0, chatComposerReplacementMargin, 0).
		Radius(u.Radius2XL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("background")).Role(n.RoleStatus).Busy(busy).Children(func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(20, 20).Shrink(0).TextColor(t.Tokens.Color("icon")).AccessHidden(true)
		n.Column(ctx).Grow(1).MinWidth(0).Gap(4).Children(func() {
			n.Text(ctx, title).FontSize(t.UIFontSize).FontWeight(500).Wrap()
			n.Text(ctx, description).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).Wrap()
		})
		if action != nil {
			n.Row(ctx).Shrink(0).Gap(16).AlignItems(n.Center).Children(func() {
				n.Box(ctx).Width(1).AlignSelf(n.Stretch).Background(t.Tokens.Color("edge")).AccessHidden(true)
				action()
			})
		}
	})
}

func (d *desktop) chatMissingAccountNotice(ctx *n.Context, view *chatView) {
	t, tr := d.theme, d.tr
	title, description := tr.ChatComposerAccountUnavailable(), tr.ChatComposerAccountNeedsSignIn()
	n.Row(ctx).FillWidth().Gap(8).Padding(8, 12).AlignItems(n.Center).Role(n.RoleStatus).Children(func() {
		n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
			n.Text(ctx, title).FontWeight(600).Wrap()
			n.Text(ctx, description).TextColor(t.Tokens.Color("muted-foreground")).Wrap()
		})
		if t.Button(ctx, u.ButtonOptions{Label: tr.ChatResponseWriterRetry(), Variant: u.ButtonGhost, Size: "sm", Disabled: view.sessionAccessPending}).Clicked() {
			d.inspectChatSessionAccess(view)
		}
	})
}

// restoreProviderSession unarchives the native session in its Provider, then
// shows the transcript again once the Runtime confirms it is no longer archived.
func (d *desktop) restoreProviderSession(view *chatView) {
	if view.sessionAccessPending {
		return
	}
	id, generation := view.snapshot.Thread.ID, view.sessionAccessGeneration
	view.sessionAccessPending = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		var access c.ChatSessionAccess
		err := d.client.Request(ctx, c.ChatProviderSessionUnarchiveMethod, map[string]string{"threadId": id}, &access)
		mygo.RunOnMain(func() {
			if d.chat.views[id] != view || generation != view.sessionAccessGeneration {
				return
			}
			view.sessionAccessPending = false
			if err == nil {
				view.sessionAccess = access.Status
			}
			if err != nil || access.Status == "archived" {
				d.toasts.Show(u.ToastError, d.tr.ChatResponseProviderRestoreFailed(), u.ToastOptions{})
			}
			view.resumeSessionNavigation()
			d.window.Invalidate()
		})
	}()
}

// chatProviderSessionNotice replaces the transcript of a Chat whose native
// session another app archived or deleted. Only an archived session can return.
func (d *desktop) chatProviderSessionNotice(ctx *n.Context, view *chatView) {
	t, tr := d.theme, d.tr
	archived := view.sessionAccess == "archived"
	icon, title, description := "Delete02Icon", tr.ChatResponseProviderMissingTitle(), tr.ChatResponseProviderMissingDescription()
	if archived {
		icon, title, description = "Archive02Icon", tr.ChatResponseProviderArchivedTitle(), tr.ChatResponseProviderArchivedDescription()
	}
	t.Empty(ctx).Role(n.RoleStatus).Busy(view.sessionAccessPending).Children(func() {
		t.EmptyHeader(ctx).Children(func() {
			t.EmptyMedia(ctx, true).Size(40, 40).Children(func() {
				n.Icon(ctx, icons.Get(icon, false)).Size(20, 20).AccessHidden(true)
			})
			t.EmptyTitle(ctx, title)
			t.EmptyDescription(ctx, description)
		})
		t.EmptyContent(ctx).Children(func() {
			n.Row(ctx).Gap(8).Children(func() {
				// Declining to continue mirrors the Provider state in Hearth.
				busy := view.sessionAccessPending || d.sidebarAgentActionPending(d.providerSessionAgent(view, nil))
				if t.Button(ctx.Key("dismiss"), u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonGhost, Size: "sm", Disabled: busy}).Clicked() {
					d.mirrorProviderSession(view, nil, ctx.Preferences().ReduceMotion, nil)
				}
				if !archived {
					return
				}
				opts := u.ButtonOptions{Label: tr.ChatResponseProviderRestore(), Variant: u.ButtonOutline, Size: "sm", Disabled: busy}
				if view.sessionAccessPending {
					opts.Children = func() {
						t.Spinner(ctx, tr.ChatResponseProviderRestore())
						n.Text(ctx, tr.ChatResponseProviderRestore())
					}
				}
				if t.Button(ctx.Key("restore"), opts).Clicked() {
					d.restoreProviderSession(view)
				}
			})
		})
	})
}

// providerSessionGone reports a local Chat whose Provider session another
// client archived or deleted.
func (view *chatView) providerSessionGone() bool {
	return view != nil && view.snapshot != nil && !view.snapshot.Execution.TranscriptOnly() &&
		(view.sessionAccess == "archived" || view.sessionAccess == "missing")
}

// providerSessionArchived reports a gone session that leaving the Chat may
// mirror. Archiving can be undone; a deleted session, which a Provider may
// also prune on its own, removes the Chat only from its notice.
func (view *chatView) providerSessionArchived() bool {
	return view.providerSessionGone() && view.sessionAccess == "archived"
}

// providerSessionAgent identifies the Chat for the shared navigation actions,
// preferring the navigation summary so its tab binding stays current.
func (d *desktop) providerSessionAgent(view *chatView, tab *c.ChatTab) c.ChatSummary {
	thread := view.snapshot.Thread
	item, ok := d.sidebarChats.active["chat:"+thread.ID]
	if !ok {
		item = c.ChatSummary{Kind: "chat", WorktreeID: thread.WorktreeID, ThreadID: thread.ID, Title: thread.Title}
	}
	if tab != nil {
		item.WorktreeID, item.TabID = tab.WorktreeID, &tab.ID
	}
	return item
}

// mirrorBeforeChatNavigation applies the Provider's archive or deletion to the
// outgoing Chat and releases its view before opening the destination. Terminal
// confirmation and draft flushing belong to the same flow used by the notice's
// Cancel button.
func (d *desktop) mirrorBeforeChatNavigation(targetThread string, navigate func()) bool {
	tab, view := d.mainChatDetails()
	if tab == nil || !view.providerSessionArchived() {
		return false
	}
	view.afterSessionAccess = nil
	generation := d.navigationID.Load()
	latest := func() {
		if generation == d.navigationID.Load() {
			navigate()
		}
	}
	if view.afterMirror != nil {
		view.afterMirror = latest
		return true
	}
	// A running Chat or an in-flight edit leaves without mirroring, as closing
	// its tab does; the notice stays for the next visit.
	if d.chatHoldsThread(view, targetThread) || view.snapshot.Thread.Status == "running" ||
		view.messageEdit.busy || view.messageEdit.writeDone != nil {
		return false
	}
	if view.sessionAccessPending {
		view.afterSessionAccess = func() {
			if _, active := d.mainChatDetails(); active == view && !d.mirrorBeforeChatNavigation(targetThread, navigate) {
				navigate()
			}
		}
		return true
	}
	if d.chatEndings.pending(tab.ThreadID) || d.sidebarAgentActionPending(d.providerSessionAgent(view, tab)) {
		return false
	}
	view.afterMirror = latest
	d.mirrorProviderSession(view, tab, false, view.finishMirrorNavigation)
	return true
}

// chatHoldsThread reports whether id is a Thread the Chat shown by view takes
// with it when archived or removed: its own, one of its side chats, or another
// version of it. Opening one must not first archive or remove the Chat.
func (d *desktop) chatHoldsThread(view *chatView, id string) bool {
	thread := view.snapshot.Thread
	chat := chatVersionRoot(thread)
	if chat == "" {
		chat = thread.ID
	}
	if id == thread.ID || id == chat || slices.ContainsFunc(view.snapshot.SideChats, func(side c.ChatSideChat) bool { return side.ThreadID == id }) {
		return true
	}
	if summary, ok := d.sidebarChats.active["chat:"+id]; ok && summary.ChatID == chat {
		return true
	}
	target := d.chat.views[id]
	if target == nil || target.snapshot == nil {
		return false
	}
	other := target.snapshot.Thread
	if other.IsSideChat() && d.chatHoldsThread(view, *other.ParentThreadID) {
		return true
	}
	return chatVersionRoot(other) == chat
}

// chatVersionRoot names the Thread a version belongs to, or "" when the
// Thread was never edited into versions.
func chatVersionRoot(thread c.ChatThread) string {
	var branch struct {
		Root string `json:"rootThreadId"`
	}
	if json.Unmarshal(thread.Branch, &branch) != nil {
		return ""
	}
	return branch.Root
}

func (view *chatView) finishMirrorNavigation(error) {
	next := view.afterMirror
	view.afterMirror = nil
	// A failed mirror keeps the Chat and its notice; the user still leaves.
	if next != nil {
		next()
	}
}

// mirrorProviderSession applies the Provider's state to the Hearth Chat when
// the user declines to continue it: an archived session is archived in Hearth
// and a deleted one is removed. Both also close the Chat's tabs.
func (d *desktop) mirrorProviderSession(view *chatView, tab *c.ChatTab, reduced bool, done func(error)) {
	if !view.providerSessionGone() || view.sessionAccessPending {
		return
	}
	action := c.ChatMirrorRemove
	if view.sessionAccess == "archived" {
		action = c.ChatMirrorArchive
	}
	item := d.providerSessionAgent(view, tab)
	status := view.sessionAccess
	d.checkChatEnding(item.WorktreeID, item.ThreadID, action == c.ChatMirrorArchive, func(e *chatEnding, confirmed bool) {
		if e.failed {
			view.finishMirrorNavigation(nil)
			return
		}
		// A restore or a new inspection may have superseded the notice while
		// the terminal check or its confirmation was pending.
		if !confirmed || view.sessionAccess != status || view.sessionAccessPending || d.sidebarAgentActionPending(item) {
			view.afterMirror = nil
			return
		}
		var bounds *n.Rect
		if view.snapshot == nil || !view.snapshot.Thread.IsSideChat() {
			bounds = &n.Rect{}
		}
		d.runSidebarChatActionThen(item, action, "", bounds, reduced, done)
	})
}
