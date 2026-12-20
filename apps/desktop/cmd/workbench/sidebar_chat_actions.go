package main

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type sidebarChatActions struct {
	menus   map[string]*u.ContextMenuState
	pending map[string]*sidebarChatDeparture
	// closingTerminals holds the rows of Terminal agents closed from the
	// Sidebar until their Terminal retires and they leave like a removed Chat.
	closingTerminals   map[string]*sidebarChatDeparture
	changing           map[string]bool
	rename             c.ChatSummary
	renameOpen, saving bool
	title              string
	err                error
	dialog             u.DialogState
	root               n.Rect
}

type sidebarChatDeparture struct {
	item             c.ChatSummary
	kind, title      string
	rect             n.Rect
	began, settled   time.Time
	success, reduced bool
	selected         bool
}

func (d *desktop) sidebarChatMenu(ctx *n.Context, anchor n.Element, item c.ChatSummary, bounds n.Rect, archive bool) {
	d.chatRowMenu(ctx, anchor, item, &bounds, archive, item.Key(), true)
}

func (d *desktop) chatRowMenu(ctx *n.Context, anchor n.Element, item c.ChatSummary, bounds *n.Rect, archive bool, key string, showClose bool) {
	s, t, tr := &d.sidebarChatActions, d.theme, d.tr
	if s.menus == nil {
		s.menus = map[string]*u.ContextMenuState{}
	}
	if s.menus[key] == nil {
		s.menus[key] = &u.ContextMenuState{}
	}
	busy := d.sidebarAgentActionPending(item)
	canArchive := item.CanArchive != nil && *item.CanArchive
	action := t.SecondaryContextMenuDynamic(ctx, s.menus[key], anchor, func(bool) []u.ContextMenuAction {
		actions := []u.ContextMenuAction{}
		if !item.ReadOnly {
			actions = append(actions, u.ContextMenuAction{ID: "rename", Label: tr.NavigationRenameAgent(), Icon: "PencilEdit01Icon", Disabled: busy})
		}
		if item.Kind == "chat" && !item.ReadOnly {
			actions = append(actions, u.ContextMenuAction{ID: "archive", Label: tr.NavigationArchiveChat(), Icon: "Archive02Icon", Disabled: busy || !canArchive})
			actions = append(actions, u.ContextMenuAction{})
			actions = append(actions, u.ContextMenuAction{ID: "remove", Label: tr.NavigationRemoveChat(), Icon: "Delete02Icon", Disabled: busy})
		} else if showClose && !item.ReadOnly {
			actions = append(actions, u.ContextMenuAction{})
		}
		if showClose {
			actions = append(actions, u.ContextMenuAction{ID: "close", Label: tr.CommonClose(), Icon: "CancelSquareIcon", Disabled: busy || item.TabID == nil})
		}
		return actions
	})
	if archive && canArchive && !busy {
		action = "archive"
	}
	d.applyChatMenuAction(ctx, item, action, bounds)
}

func (d *desktop) applyChatMenuAction(ctx *n.Context, item c.ChatSummary, action string, bounds *n.Rect) {
	s := &d.sidebarChatActions
	switch action {
	case "rename":
		s.rename, s.title, s.err, s.renameOpen = item, item.Title, nil, true
	case "archive", "remove":
		reduced := ctx.Preferences().ReduceMotion
		d.endingChat(item.WorktreeID, item.ThreadID, action == "archive", func() { d.runSidebarChatActionThen(item, action, "", bounds, reduced, nil) })
	case "close":
		if item.Kind == "terminal" {
			reduced := ctx.Preferences().ReduceMotion
			d.closeTerminalChat(item.WorktreeID, *item.TabID, func() {
				if bounds == nil || bounds.W <= 0 {
					return
				}
				if s.closingTerminals == nil {
					s.closingTerminals = map[string]*sidebarChatDeparture{}
				}
				fx := &sidebarChatDeparture{item: item, kind: "remove", title: item.Title, rect: *bounds, reduced: reduced}
				if session := d.data.Session; session != nil && session.ActiveTabID != nil {
					fx.selected = *session.ActiveTabID == *item.TabID
				}
				s.closingTerminals[*item.TabID] = fx
			})
			return
		}
		d.inspectChatClose(&c.ChatTab{ViewTabBase: c.ViewTabBase{ID: *item.TabID, Title: item.Title}, WorktreeID: item.WorktreeID, ThreadID: item.ThreadID})
	}
}

func (d *desktop) sidebarAgentActionPending(item c.ChatSummary) bool {
	if d.worktreeBusy(item.WorktreeID) || d.sidebarChatActions.changing[item.Key()] || d.sidebarChatActions.pending[item.Key()] != nil {
		return true
	}
	if item.TabID != nil {
		target := viewTabTarget{item.WorktreeID, *item.TabID}
		if item.Kind == "terminal" {
			return d.closingTerminals[target] || d.terminatingTerminals[target] || d.terminalClose.awaiting(target) || d.chatEndings.pending(*item.TabID)
		}
		_, closing := d.closingChats[target]
		return closing || d.chatEndings.pending(item.ThreadID)
	}
	return false
}

func (d *desktop) runSidebarChatAction(item c.ChatSummary, action, title string, bounds n.Rect, reduced bool) {
	d.runSidebarChatActionThen(item, action, title, &bounds, reduced, nil)
}

// runSidebarChatActionThen runs a Chat action and, when set, calls done on the
// UI thread after the action's own completion handling.
func (d *desktop) runSidebarChatActionThen(item c.ChatSummary, action, title string, bounds *n.Rect, reduced bool, done func(error)) {
	s := &d.sidebarChatActions
	if d.sidebarAgentActionPending(item) {
		return
	}
	if s.pending == nil {
		s.pending = map[string]*sidebarChatDeparture{}
	}
	requestAction := action
	switch action {
	case c.ChatMirrorArchive:
		action = "archive"
	case c.ChatMirrorRemove:
		action = "remove"
	}
	var fx *sidebarChatDeparture
	if bounds != nil && (action == "archive" || action == "remove") {
		fx = &sidebarChatDeparture{item: item, kind: action, title: item.Title, rect: *bounds, began: time.Now(), reduced: reduced}
		if session := d.data.Session; session != nil && session.WorktreeID == item.WorktreeID && item.TabID != nil {
			fx.selected = session.ActiveTabID != nil && *session.ActiveTabID == *item.TabID
		}
		s.pending[item.Key()] = fx
	}
	if s.changing == nil {
		s.changing = make(map[string]bool)
	}
	s.changing[item.Key()] = true
	if action == "rename" {
		s.saving = true
	}
	var keptActive bool
	var closedThreads []string
	var draft *app.ChatDraftOwner
	if view := d.chat.views[item.ThreadID]; view != nil {
		draft = view.draft
	}
	d.enqueueWorktreeOperation(item.WorktreeID, func(ctx context.Context) (*c.ChatView, error) {
		if action == "archive" {
			if err := d.flushChatTabDrafts(ctx, item.ThreadID); err != nil {
				return nil, err
			}
		} else if draft != nil && action != "remove" {
			if err := draft.Flush(ctx); err != nil {
				return nil, err
			}
		}
		result, err := d.client.ManageChat(ctx, c.ChatManageInput{Action: requestAction, ThreadID: item.ThreadID, Title: title})
		if err != nil {
			return nil, err
		}
		keptActive = requestAction == c.ChatMirrorArchive && result.Thread.ArchivedAt == nil ||
			requestAction == c.ChatMirrorRemove && len(result.ClosedThreadIDs) == 0
		closedThreads = []string{item.ThreadID}
		if len(result.ClosedThreadIDs) > 1 {
			mygo.RunOnMain(func() {
				// An SSH result can only release loaded views in its Worktree.
				for _, id := range result.ClosedThreadIDs {
					if view := d.chat.views[id]; id != item.ThreadID && view != nil && view.worktreeID == item.WorktreeID {
						closedThreads = append(closedThreads, id)
					}
				}
			})
		}
		if action == "archive" && !keptActive {
			// Draft updates remain valid after archive. Finish any save the
			// user started while the archive RPC was in flight. A failed
			// save leaves its draft owner available for recovery.
			for _, id := range closedThreads {
				_ = d.flushChatTabDrafts(ctx, id)
			}
		}
		return result.ChatView, nil
	}, func(err error) {
		delete(s.changing, item.Key())
		if action == "rename" {
			s.saving = false
		}
		if keptActive {
			delete(s.pending, item.Key())
			if v := d.chat.views[item.ThreadID]; v != nil {
				v.invalidateSessionAccess()
			}
		} else if fx != nil {
			fx.settled, fx.success = time.Now(), err == nil
		}
		if err != nil || keptActive {
			delete(d.chatEndings.tabs, item.ThreadID)
		}
		if err != nil {
			if action == "rename" {
				s.err = err
			} else {
				d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.chat"), u.ToastOptions{})
			}
		} else if !keptActive {
			switch action {
			case "rename":
				s.renameOpen = false
			case "archive", "remove":
				if d.archived.active {
					d.loadArchivedChats()
				}
				delete(d.sidebarChats.active, item.Key())
				delete(d.notifications.unread, item.ThreadID)
				if h := d.sidebarChats.projects[d.sidebarProjectID(item.WorktreeID)]; h != nil {
					h.items = slices.DeleteFunc(h.items, func(i c.ChatSummary) bool { return i.Key() == item.Key() })
				}
				d.invalidateSidebarHistory(item.WorktreeID)
				d.releaseDepartedChatViews(closedThreads, action == "archive")
				d.releaseEndedChat(item.ThreadID)
				if !d.sidebarNavigating && d.data.Session != nil && d.data.Session.WorktreeID == item.WorktreeID && d.viewTabSelection[item.WorktreeID] == nil {
					d.projectMenu.focusProject = d.sidebarProjectID(item.WorktreeID)
				}
			}
		}
		if done != nil {
			done(err)
		}
	})
}

func (d *desktop) releaseDepartedChatViews(closedThreads []string, archived bool) {
	for _, id := range closedThreads {
		for tabID, state := range d.simulators {
			if state.threadID == id {
				d.releaseSimulatorView(tabID, state)
			}
		}
		if d.notifications.chats != nil {
			d.notifications.chats.Remove("chat:" + id)
		}
		view := d.chat.views[id]
		// Related versions and side Chats can still have a local save pending.
		// Keep its owner available for recovery if the draft is not yet durable.
		if archived && view != nil && (view.messageEdit.writeDone != nil || view.messageEdit.saveError != nil ||
			view.draft != nil && view.draft.ViewSnapshot().Dirty) {
			continue
		}
		d.releaseChatView(id)
	}
}

func (d *desktop) releaseChatView(id string) {
	if view := d.chat.views[id]; view != nil {
		if view.saveTimer != nil {
			view.saveTimer.Stop()
			view.saveTimer = nil
		}
		if view.reloadTimer != nil {
			view.reloadTimer.Stop()
			view.reloadTimer = nil
		}
		view.composerMenu.invalidateResources()
		view.composerMenu.imports.stop()
		view.messageEdit.imports.stop()
		view.clearChatMarkdown()
	}
	delete(d.chat.views, id)
	d.chat.images.dropThread(id)
	delete(d.chat.mcpAuthRequired, chatMcpScope{threadID: id})
	delete(d.chat.mcpAuthDismissed, id)
}

func (d *desktop) sidebarChatDialogs(ctx *n.Context) {
	s, t, tr := &d.sidebarChatActions, d.theme, d.tr
	for _, menu := range s.menus {
		t.ContextMenuExit(ctx, menu)
	}
	chat := s.rename.Kind == "chat"
	opts := u.DialogOptions{Title: tr.NavigationRenameAgent(), CloseLabel: tr.CommonClose(), AllowDismiss: func(u.DialogDismissReason) bool { return !s.saving }}
	if chat {
		opts.Title = tr.NavigationRenameChat()
		opts.Description = tr.NavigationRenameChatDescription()
	}
	t.DialogContent(ctx, &s.dialog, &s.renameOpen, opts, func(n.Element) {
		limit := 80
		if chat {
			t.DialogHeader(ctx).Children(func() {
				t.DialogTitle(ctx, opts.Title)
				t.DialogDescription(ctx, opts.Description)
			})
			limit = 160
		} else {
			t.DialogTitle(ctx, opts.Title)
		}
		input := t.Input(ctx, &s.title, u.FieldOptions{Label: tr.NavigationAgentTitle()}).MaxLength(limit)

		if s.err != nil {
			t.FieldError(ctx, tr.UserError(s.err, "userErrors.chat"))
		}
		save := false
		disabled := s.saving || d.sidebarAgentActionPending(s.rename) || strings.TrimSpace(s.title) == ""
		t.DialogFooter(ctx).Children(func() {
			label := tr.NavigationRenameAgent()
			if chat {
				t.DialogClose(ctx, &s.renameOpen, opts, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: s.saving})
				label = tr.CommonSave()
			}
			save = t.Button(ctx, u.ButtonOptions{Label: label, Disabled: disabled}).Clicked()
		})
		if (save || input.Submitted()) && !disabled && s.renameOpen {
			if s.rename.Kind == "terminal" {
				d.renameSidebarTerminal(s.rename, s.title)
				s.renameOpen = false
				return
			}
			d.runSidebarChatAction(s.rename, "rename", s.title, n.Rect{}, false)
		}
	})
}

// departSidebarTerminal starts the removal of a Terminal agent's row once its
// Terminal has retired, when the Sidebar closed it.
func (d *desktop) departSidebarTerminal(tab string) {
	s := &d.sidebarChatActions
	fx := s.closingTerminals[tab]
	if fx == nil {
		return
	}
	delete(s.closingTerminals, tab)
	if s.pending == nil {
		s.pending = map[string]*sidebarChatDeparture{}
	}
	fx.began = time.Now()
	fx.settled, fx.success = fx.began, true
	s.pending[fx.item.Key()] = fx
}

// A close that was cancelled, failed or never started leaves its row in place.
func (d *desktop) forgetUnclosedSidebarTerminals() {
	for tab := range d.sidebarChatActions.closingTerminals {
		closing := d.terminalClose.open && d.terminalClose.tabID == tab ||
			slices.ContainsFunc(d.terminalClose.queue, func(r terminalCloseRequest) bool { return r.tabID == tab })
		for target := range d.closingTerminals {
			closing = closing || target.tab == tab
		}
		for target := range d.terminatingTerminals {
			closing = closing || target.tab == tab
		}
		if !closing {
			delete(d.sidebarChatActions.closingTerminals, tab)
		}
	}
}

func (d *desktop) sidebarChatDepartureLayer(ctx *n.Context) {
	s, t := &d.sidebarChatActions, d.theme
	d.forgetUnclosedSidebarTerminals()
	if len(s.pending) == 0 {
		return
	}
	now := time.Now()
	n.Overlay(ctx, func() {
		for key, fx := range s.pending {
			elapsed := float32(now.Sub(fx.began).Seconds())
			duration := fx.duration()
			phase := min(1, elapsed/duration)
			if fx.settled.IsZero() && phase >= 1 {
				continue
			}
			failed := !fx.settled.IsZero() && !fx.success
			landed := fx.landed()
			if failed && fx.kind == "remove" && !fx.reduced {
				front := min(1, float32(fx.settled.Sub(fx.began).Seconds())/duration)
				phase = max(0, front-float32(now.Sub(fx.settled).Seconds())/duration*1.6)
				if phase <= 0 {
					delete(s.pending, key)
					ctx.AnimationFrame()
					continue
				}
			}
			if !fx.settled.IsZero() && (fx.success && phase >= 1 || failed && elapsed >= landed+fx.returnDuration() && now.Sub(fx.settled) >= time.Duration(fx.returnDuration()*float32(time.Second))) {
				delete(s.pending, key)
				ctx.AnimationFrame()
				continue
			}
			ctx.AnimationFrame()
			if fx.rect.W <= 0 {
				continue
			}
			r := fx.rect
			binX, binY := s.root.X+14, s.root.Y+s.root.H-40-8-archiveBinHeight
			if failed && elapsed >= landed {
				returning := min(1, min((elapsed-landed)/fx.returnDuration(), float32(now.Sub(fx.settled).Seconds())/fx.returnDuration()))
				if fx.kind == "archive" && !fx.reduced {
					e := n.CubicBezier(.22, 1, .36, 1)(returning)
					d.sidebarArchiveBin(ctx.Key(key+"-bin"), binX, binY, restingBin(1-returning, 1-returning), func() {
						x, y := binX+archiveBinMouthX+(r.X-binX-archiveBinMouthX)*e, binY+archiveBinMouthY+(r.Y-binY-archiveBinMouthY)*e
						d.sidebarChatGhost(ctx.Key(key), fx, x, y, r.W, 1, .26+.74*e, -10*(1-e), true)
					})
				}
				continue
			}
			if fx.kind == "remove" && !fx.reduced {
				ghost := d.sidebarChatGhost(ctx.Key(key), fx, r.X, r.Y, r.W, 1, 1, 0, false)
				if fx.selected {
					ghost.Background(t.Tokens.Color("raised")).Radius(u.RadiusLG)
				}
				ghost.Effect(sidebarDissolveEffect{progress: phase, seed: uint32(fx.began.UnixNano()), ash: t.Tokens.Color("muted-foreground")})
				continue
			}
			if fx.reduced {
				d.sidebarChatGhost(ctx.Key(key), fx, r.X, r.Y, r.W, 1-phase, 1, 0, false)
				if fx.kind == "archive" {
					d.sidebarArchiveBin(ctx.Key(key+"-bin"), binX, binY, restingBin(1-phase, 0), nil)
				}
				continue
			}
			standard := n.CubicBezier(.22, 1, .36, 1)
			flight := min(1, max(0, (elapsed-archiveShrinks)/(archiveThrowEnds-archiveShrinks)))
			width := r.W + (min(150, r.W)-r.W)*standard(min(1, elapsed/archiveShrinks))
			dx := binX + archiveBinMouthX - (r.X + width/2)
			dy := binY + archiveBinMouthY - 16 - (r.Y + r.H/2)
			peak, bottom := min(0, dy)-30, dy+34
			x := r.X + dx*n.CubicBezier(.42, 0, .58, 1)(min(1, flight/.78))
			y, scale, angle := r.Y, float32(1), float32(0)
			if flight <= .38 {
				p := n.CubicBezier(0, 0, .58, 1)(flight / .38)
				y, scale, angle = y+peak*p, 1-.4*p, -6*p
			} else {
				p := n.CubicBezier(.5, 0, .9, .6)((flight - .38) / .62)
				y, scale, angle = y+peak+(bottom-peak)*p, .6-.34*p, -6-4*p
			}
			d.sidebarArchiveBin(ctx.Key(key+"-bin"), binX, binY, archiveBinAt(elapsed), func() {
				if flight < 1 {
					d.sidebarChatGhost(ctx.Key(key), fx, x, y, width, 1, scale, angle, true)
				}
			})
		}
	})
}

func (d *desktop) sidebarChatGhost(ctx *n.Context, fx *sidebarChatDeparture, x, y, w, opacity, scale, rotation float32, capsule bool) n.Element {
	t := d.theme
	row := n.Row(ctx).Absolute().Left(x).Top(y).Width(w).Height(fx.rect.H).Padding(0, 8).Gap(8).
		AlignItems(n.Center).Clip().IgnoreInput(true).AccessHidden(true).Opacity(opacity).Scale(scale, scale).Rotate(rotation)
	if capsule {
		row.Radius(min(w, fx.rect.H) / 2).Background(t.Tokens.Color("secondary"))
	}
	row.Children(func() {
		d.sidebarChatMark(ctx, fx.item, true)
		n.Text(ctx, fx.title).SingleLine().Grow(1).MinWidth(0).FontSize(t.UIFontSize)
	})
	return row
}

func (fx *sidebarChatDeparture) duration() float32 {
	if fx.reduced {
		return .15
	}
	if fx.kind == "archive" {
		return archiveEnds
	}
	return .9
}

// departing reports whether the Chat with key is still leaving the Sidebar:
// an archived one has left once its capsule is in the bin and the archive
// succeeded, while the bin finishes on its own.
func (s *sidebarChatActions) departing(key string) bool {
	fx := s.pending[key]
	if fx == nil {
		return false
	}
	return !fx.success || fx.settled.IsZero() || float32(time.Since(fx.began).Seconds()) < fx.landed()
}

// landed returns when the row has gone, as a failed action brings it back
// from there: an archive's capsule is in the bin before the bin goes.
func (fx *sidebarChatDeparture) landed() float32 {
	if fx.kind == "archive" && !fx.reduced {
		return archiveThrowEnds
	}
	return fx.duration()
}
func (fx *sidebarChatDeparture) returnDuration() float32 {
	if fx.kind == "archive" && !fx.reduced {
		return .5
	}
	return .15
}
