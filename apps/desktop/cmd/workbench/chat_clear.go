package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) chatProviderKind(view *chatView) string {
	if id := view.snapshot.Thread.ProviderInstanceID; id != nil {
		for _, entry := range d.chatCatalogEntries(view) {
			if entry.InstanceID == *id {
				return entry.Kind
			}
		}
	}
	return ""
}

func chatAccountID(raw json.RawMessage) string {
	var id string
	_ = json.Unmarshal(raw, &id)
	return id
}

func (d *desktop) canClearChat(view *chatView) bool {
	if view == nil || view.unbound || view.snapshot == nil {
		return false
	}
	thread := view.snapshot.Thread
	return !thread.IsSideChat() && thread.CreatedBy != "agent" && (thread.MessageCount > 0 || thread.Status == "running") &&
		d.worktreeAvailable(d.newChatWorktree(thread.WorktreeID))
}

// clearChat continues in a new Chat with the settings of the one on screen,
// which stays as it is in the Sidebar. The new Chat is made ready behind the
// current one, so presenting it only changes what the window shows.
func (d *desktop) clearChat(view *chatView) {
	if view.clearing || d.sidebarNavigating || !d.canClearChat(view) {
		return
	}
	source := view.snapshot.Thread.WorktreeID
	worktree := d.newChatWorktree(source)
	if d.worktreeBusy(source) || d.worktreeBusy(worktree) {
		return
	}
	prepare := func() {
		if d.chat.landing == nil {
			d.chat.landing = map[string]*chatLanding{}
		}
		l := d.chat.landing[worktree]
		if l == nil {
			l = &chatLanding{}
			d.chat.landing[worktree] = l
		}
		if l.loading || l.promoting || view.clearing {
			return
		}
		l.loading, view.clearing = true, true
		intent := d.navigationID.Load()
		current := func() bool { return d.navigationID.Load() == intent }
		selection := chatConfigurationInput(view)
		l.prepared = func(ok bool) {
			if !ok {
				// The page tries again when it is next shown.
				view.clearing, l.failed = false, false
				return
			}
			d.configureClearedChat(l, selection, func(ok bool) {
				view.clearing = false
				if !ok || !current() || d.chat.landing[worktree] != l {
					return
				}
				from := ""
				if session := d.presentedChatView(); session != nil && session.WorktreeID == worktree {
					from = session.ViewID
				}
				l.cleared = view.snapshot.Thread.ID
				d.showChatLandingFrom(worktree, from)
			})
		}
		d.requestChatLanding(worktree, l, func(context.Context) (c.ChatTabCreateInput, error) {
			input := c.ChatTabCreateInput{WorktreeID: worktree, Landing: true, ProviderAccountID: selection.ProviderAccountID, ModelOptions: selection.ModelOptions,
				RuntimeMode: *selection.RuntimeMode, InteractionMode: *selection.InteractionMode, AutoAcceptPermissions: *selection.AutoAcceptPermissions}
			if selection.ProviderInstanceID != "" && selection.ModelID != "" {
				input.ProviderInstanceID, input.ModelID = &selection.ProviderInstanceID, &selection.ModelID
			} else {
				input.ProviderAccountID, input.ModelOptions = nil, nil
			}
			return input, nil
		}, current)
	}
	if !d.mirrorBeforeChatNavigation("", prepare) {
		prepare()
	}
}

// configureClearedChat gives a draft that already existed the settings of the
// cleared Chat, keeping what was typed in it.
func (d *desktop) configureClearedChat(l *chatLanding, selection c.ChatThreadConfigurationInput, done func(bool)) {
	view := d.chat.views[l.tab.ThreadID]
	if view == nil || view.snapshot == nil {
		done(false)
		return
	}
	have := chatConfigurationInput(view)
	selection.ThreadID = have.ThreadID
	same := have.ProviderInstanceID == selection.ProviderInstanceID && have.ModelID == selection.ModelID &&
		(len(have.ModelOptions) == 0 && len(selection.ModelOptions) == 0 || reflect.DeepEqual(have.ModelOptions, selection.ModelOptions)) &&
		chatAccountID(have.ProviderAccountID) == chatAccountID(selection.ProviderAccountID) &&
		*have.RuntimeMode == *selection.RuntimeMode && *have.InteractionMode == *selection.InteractionMode &&
		*have.AutoAcceptPermissions == *selection.AutoAcceptPermissions
	if same || l.defaulted || selection.ProviderInstanceID == "" || selection.ModelID == "" {
		done(true)
		return
	}
	go func() {
		snapshot, err := d.client.ConfigureChat(context.Background(), selection)
		mygo.RunOnMain(func() {
			if err != nil {
				d.showChatError(d.tr.ErrorTitlesChatSettings(), err)
			} else {
				d.acceptChat(view, snapshot)
			}
			done(err == nil)
			d.window.Invalidate()
		})
	}()
}

// discardComposerDraft empties the Composer that `/clear` was typed in. The
// command takes no attachments, so any there go with it.
func (d *desktop) discardComposerDraft(view *chatView) {
	view.composerMenu.close()
	d.saveComposerDocument(view, "", nil)
}

// runClearCommand clears the Chat when the text to send is `/clear`. discard
// drops what the command was typed in.
func (d *desktop) runClearCommand(view *chatView, text string, discard func()) bool {
	if !core.ChatClearCommand(text, d.chatProviderKind(view), view.composerMenu.skills) {
		return false
	}
	if thread := view.snapshot.Thread; thread.IsSideChat() || thread.CreatedBy == "agent" {
		d.toasts.Show(u.ToastWarning, d.tr.ChatComposerClearUnavailable(), u.ToastOptions{})
		return true
	}
	discard()
	d.clearChat(view) // A Chat without messages has nothing else to clear.
	return true
}

// undoClearButton goes back to the Chat that a Clear replaced with this page.
func (d *desktop) undoClearButton(ctx *n.Context, tab *c.ChatTab) {
	l := d.chat.landing[tab.WorktreeID]
	if l == nil || l.tab.ID != tab.ID || l.cleared == "" {
		return
	}
	if item, ok := d.sidebarChats.active["chat:"+l.cleared]; ok &&
		d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.ChatComposerClearUndo(), Variant: u.ButtonSecondary}).Clicked() {
		d.openSidebarChat(item)
	}
}

// requestChatLanding asks Runtime for the Worktree's reusable new-chat page.
// input runs off the UI thread. A model that is no longer offered gives way to
// the one a new Chat gets by default.
func (d *desktop) requestChatLanding(worktree string, l *chatLanding, input func(context.Context) (c.ChatTabCreateInput, error), current func() bool) {
	go func() {
		ctx := context.Background()
		var result *c.ChatTabCreateResult
		defaulted := false
		request, err := input(ctx)
		var failure *c.RuntimeError
		if err == nil {
			result, err = d.client.CreateChatTab(ctx, request)
			if request.ModelID != nil && errors.As(err, &failure) && failure.Code == "PROVIDER_MODEL_UNAVAILABLE" {
				defaulted = true
				result, err = d.client.CreateChatTab(ctx, c.ChatTabCreateInput{WorktreeID: worktree, Landing: true})
			}
		}
		mygo.RunOnMain(func() {
			l.defaulted = defaulted
			if errors.As(err, &failure) && failure.Code == "CHAT_DRAFT_ELSEWHERE" {
				thread, _ := failure.Details["threadId"].(string)
				d.bringChatLanding(worktree, l, thread, current)
				return
			}
			d.finishChatLanding(worktree, l, result, err)
		})
	}()
}
