package main

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

type sidebarChatActions struct {
	menus              map[string]*u.ContextMenuState
	pending            map[string]*sidebarChatDeparture
	changing           map[string]bool
	rename             c.WorktreeAgentSummary
	renameOpen, saving bool
	title              string
	err                error
	dialog             u.DialogState
	root               n.Rect
}

type sidebarChatDeparture struct {
	item             c.WorktreeAgentSummary
	kind, title      string
	rect             n.Rect
	began, settled   time.Time
	success, reduced bool
	selected         bool
}

func (d *desktop) sidebarChatMenu(ctx *n.Context, anchor n.Element, item c.WorktreeAgentSummary, bounds n.Rect, archive bool) {
	s, t, tr := &d.sidebarChatActions, d.theme, d.tr
	if s.menus == nil {
		s.menus = map[string]*u.ContextMenuState{}
	}
	key := item.Key()
	if s.menus[key] == nil {
		s.menus[key] = &u.ContextMenuState{}
	}
	busy := d.sidebarAgentActionPending(item)
	canArchive := item.CanArchive != nil && *item.CanArchive
	actions := []u.ContextMenuAction{}
	if !item.ReadOnly {
		actions = append(actions, u.ContextMenuAction{ID: "rename", Label: tr.NavigationRenameAgent(), Icon: "PencilEdit01Icon", Disabled: busy})
	}
	if item.Kind == "chat" && !item.ReadOnly {
		actions = append(actions, u.ContextMenuAction{ID: "archive", Label: tr.NavigationArchiveChat(), Icon: "Archive02Icon", Disabled: busy || !canArchive})
		actions = append(actions, u.ContextMenuAction{})
		actions = append(actions, u.ContextMenuAction{ID: "remove", Label: tr.NavigationRemoveChat(), Icon: "Delete02Icon", Disabled: busy})
	} else if !item.ReadOnly {
		actions = append(actions, u.ContextMenuAction{})
	}
	actions = append(actions, u.ContextMenuAction{ID: "close", Label: tr.CommonClose(), Icon: "Cancel01Icon", Disabled: busy || item.TabID == nil})
	action := t.SecondaryContextMenu(ctx, s.menus[key], anchor, actions)
	if archive && canArchive && !busy {
		action = "archive"
	}
	switch action {
	case "rename":
		s.rename, s.title, s.err, s.renameOpen = item, item.Title, nil, true
	case "archive", "remove":
		reduced := ctx.Preferences().ReduceMotion
		d.endingChatTerminals(item.WorktreeID, item.ThreadID, func() { d.runSidebarChatAction(item, action, "", bounds, reduced) })
	case "close":
		if item.Kind == "terminal" {
			d.closeTerminalTab(item.WorktreeID, *item.TabID, false)
			return
		}
		d.inspectChatClose(&c.ChatTab{WorktreeTabBase: c.WorktreeTabBase{ID: *item.TabID, Title: item.Title}, WorktreeID: item.WorktreeID, ThreadID: item.ThreadID})
	}
}

func (d *desktop) sidebarAgentActionPending(item c.WorktreeAgentSummary) bool {
	if d.worktreeBusy(item.WorktreeID) || d.sidebarChatActions.changing[item.Key()] || d.sidebarChatActions.pending[item.Key()] != nil {
		return true
	}
	if item.TabID != nil {
		_, closing := d.closingChats[worktreeTabTarget{item.WorktreeID, *item.TabID}]
		return closing || d.chatCloseConfirmationPending(*item.TabID)
	}
	return false
}

func (d *desktop) runSidebarChatAction(item c.WorktreeAgentSummary, action, title string, bounds n.Rect, reduced bool) {
	d.runSidebarChatActionThen(item, action, title, bounds, reduced, nil)
}

// runSidebarChatActionThen runs a Chat action and, when set, calls done on the
// UI thread after the action's own completion handling.
func (d *desktop) runSidebarChatActionThen(item c.WorktreeAgentSummary, action, title string, bounds n.Rect, reduced bool, done func(error)) {
	s := &d.sidebarChatActions
	if d.sidebarAgentActionPending(item) {
		return
	}
	if s.pending == nil {
		s.pending = map[string]*sidebarChatDeparture{}
	}
	var fx *sidebarChatDeparture
	if action == "archive" || action == "remove" {
		fx = &sidebarChatDeparture{item: item, kind: action, title: item.Title, rect: bounds, began: time.Now(), reduced: reduced}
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
	var draft *app.ChatDraftOwner
	if view := d.chat.views[item.ThreadID]; view != nil {
		draft = view.draft
	}
	d.enqueueWorktreeOperation(item.WorktreeID, func(ctx context.Context) (*c.WorktreeSession, error) {
		if draft != nil && action != "remove" {
			if err := draft.Flush(ctx); err != nil {
				return nil, err
			}
		}
		result, err := d.client.ManageChat(ctx, c.ChatManageInput{Action: action, ThreadID: item.ThreadID, Title: title})
		if err != nil {
			return nil, err
		}
		return result.WorktreeSession, nil
	}, func(err error) {
		delete(s.changing, item.Key())
		if action == "rename" {
			s.saving = false
		}
		if fx != nil {
			fx.settled, fx.success = time.Now(), err == nil
		}
		if err != nil {
			if action == "rename" {
				s.err = err
			} else {
				d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.chat"), u.ToastOptions{})
			}
		} else {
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
					h.items = slices.DeleteFunc(h.items, func(i c.WorktreeAgentSummary) bool { return i.Key() == item.Key() })
				}
				d.invalidateSidebarHistory(item.WorktreeID)
				if action == "remove" {
					if view := d.chat.views[item.ThreadID]; view != nil {
						view.composerMenu.invalidateResources()
					}
					delete(d.chat.views, item.ThreadID)
				}
				if !d.sidebarNavigating && d.data.Session != nil && d.data.Session.WorktreeID == item.WorktreeID && d.worktreeTabSelection[item.WorktreeID] == nil {
					d.projectMenu.focusProject = d.sidebarProjectID(item.WorktreeID)
				}
			}
		}
		if done != nil {
			done(err)
		}
	})
}

func (d *desktop) sidebarChatDialogs(ctx *n.Context) {
	s, t, tr := &d.sidebarChatActions, d.theme, d.tr
	for _, menu := range s.menus {
		t.ContextMenuExit(ctx, menu)
	}
	t.DialogContent(ctx, &s.dialog, &s.renameOpen, u.DialogOptions{Title: tr.NavigationRenameAgent(), CloseLabel: tr.CommonClose(), AllowDismiss: func(u.DialogDismissReason) bool { return !s.saving }}, func(n.Element) {
		t.DialogTitle(ctx, tr.NavigationRenameAgent())
		limit := 160
		if s.rename.Kind == "terminal" {
			limit = 80
		}
		input := t.Input(ctx, &s.title, u.FieldOptions{Label: tr.NavigationAgentTitle()}).MaxLength(limit)
		if s.err != nil {
			t.FieldError(ctx, tr.UserError(s.err, "userErrors.chat"))
		}
		save := false
		t.DialogFooter(ctx).Children(func() {
			save = t.Button(ctx, u.ButtonOptions{Label: tr.NavigationRenameAgent(), Disabled: s.saving || d.sidebarAgentActionPending(s.rename) || strings.TrimSpace(s.title) == ""}).Clicked()
		})
		if (save || input.Submitted()) && !d.sidebarAgentActionPending(s.rename) && strings.TrimSpace(s.title) != "" {
			if s.rename.Kind == "terminal" {
				d.renameSidebarTerminal(s.rename, s.title)
				s.renameOpen = false
				return
			}
			d.runSidebarChatAction(s.rename, "rename", s.title, n.Rect{}, false)
		}
	})
}

func (d *desktop) sidebarChatDepartureLayer(ctx *n.Context) {
	s, t := &d.sidebarChatActions, d.theme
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
			if failed && fx.kind == "remove" && !fx.reduced {
				front := min(1, float32(fx.settled.Sub(fx.began).Seconds())/duration)
				phase = max(0, front-float32(now.Sub(fx.settled).Seconds())/duration*1.6)
				if phase <= 0 {
					delete(s.pending, key)
					ctx.AnimationFrame()
					continue
				}
			}
			if !fx.settled.IsZero() && phase >= 1 && (fx.success || elapsed >= duration+fx.returnDuration() && now.Sub(fx.settled) >= time.Duration(fx.returnDuration()*float32(time.Second))) {
				delete(s.pending, key)
				ctx.AnimationFrame()
				continue
			}
			ctx.AnimationFrame()
			if fx.rect.W <= 0 {
				continue
			}
			r := fx.rect
			if failed && phase >= 1 {
				returning := min(1, min((elapsed-duration)/fx.returnDuration(), float32(now.Sub(fx.settled).Seconds())/fx.returnDuration()))
				if fx.kind == "archive" && !fx.reduced {
					bx, by := s.root.X+14, s.root.Y+s.root.H-106
					e := n.CubicBezier(.22, 1, .36, 1)(returning)
					d.sidebarArchiveBin(ctx.Key(key+"-bin"), bx, by, 1-returning, 1-returning, func() {
						x, y := bx+36+(r.X-bx-36)*e, by+26+(r.Y-by-26)*e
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
			binX, binY := s.root.X+14, s.root.Y+s.root.H-40-8-58
			if fx.reduced {
				d.sidebarChatGhost(ctx.Key(key), fx, r.X, r.Y, r.W, 1-phase, 1, 0, false)
				if fx.kind == "archive" {
					d.sidebarArchiveBin(ctx.Key(key+"-bin"), binX, binY, 1-phase, 0, nil)
				}
				continue
			}
			standard := n.CubicBezier(.22, 1, .36, 1)
			flight := min(1, max(0, (elapsed-.14)/.72))
			lid := standard(min(1, elapsed/.20)) * (1 - standard(max(0, (flight-.94)/.06)))
			width := r.W + (min(150, r.W)-r.W)*standard(min(1, elapsed/.14))
			dx := binX + 36 - (r.X + width/2)
			dy := binY + 26 - 16 - (r.Y + r.H/2)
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
			d.sidebarArchiveBin(ctx.Key(key+"-bin"), binX, binY, min(1, min(elapsed*10, (1-phase)*8)), lid, func() {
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
		row.Radius(u.RadiusFull).Background(t.Tokens.Color("secondary"))
	}
	row.Children(func() {
		d.sidebarChatMark(ctx, fx.item, true)
		n.Text(ctx, fx.title).SingleLine().Grow(1).MinWidth(0).FontSize(t.UIFontSize)
	})
	return row
}

// sidebarArchiveBin paints separate back and front walls, so the capsule falls
// behind the rim. Geometry follows the workbench's archive bin.
func (d *desktop) sidebarArchiveBin(ctx *n.Context, x, y, opacity, lid float32, inside func()) {
	t := d.theme
	color, edge := t.Tokens.Color("secondary"), t.Tokens.Color("edge")
	piece := func(left, top, width, height float32) n.Element {
		return n.Box(ctx).Absolute().Left(x + left).Top(y + top).Width(width).Height(height).
			IgnoreInput(true).AccessHidden(true).Opacity(opacity)
	}
	piece(14, 55, 36, 4).Radius(3).Background(t.Tokens.Color("foreground").Alpha(.12))
	piece(6, 20, 52, 36).Radius(7).Background(color)
	piece(8, 22, 48, 10).Radius(3).Background(t.Tokens.Color("foreground").Alpha(.33 * lid))
	piece(6, 20, 52, 12).Radius(u.RadiusXS).Background(color).Border(1, edge).TransformOrigin(0, .5).
		Rotate(-42*lid).Scale(1-.45*lid, 1).Translate(0, -7*lid)
	if inside != nil {
		inside()
	}
	piece(6, 31, 52, 25).Radius(7).Background(color).Border(1, edge)
	piece(21, 38, 22, 5).Radius(3).Background(t.Tokens.Color("foreground").Alpha(.25))
}

func (fx *sidebarChatDeparture) duration() float32 {
	if fx.reduced {
		return .15
	}
	if fx.kind == "archive" {
		return 1.04
	}
	return .9
}
func (fx *sidebarChatDeparture) returnDuration() float32 {
	if fx.kind == "archive" && !fx.reduced {
		return .5
	}
	return .15
}
