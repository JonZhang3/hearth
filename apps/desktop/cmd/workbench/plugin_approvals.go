package main

import (
	"context"
	"slices"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// pluginApprovalGap keeps the second click of a double click from answering the
// next question, whose buttons are in the same place.
const pluginApprovalGap = 600 * time.Millisecond

// pluginApprovalState are the calls of plugin tools that wait for the user and
// have no Chat to ask in, such as those of an agent in a Terminal.
type pluginApprovalState struct {
	waiting []c.ServicePluginApproval
	// shown stays as it is while its dialog closes.
	shown    c.ServicePluginApproval
	open     bool
	dialog   u.DialogState
	answered time.Time
	loading  bool
	// stale asks for another read after the one that is loading.
	stale bool
}

// loadPluginApprovals reads which calls wait now.
func (d *desktop) loadPluginApprovals() {
	s := &d.pluginApprovals
	if d.client == nil {
		return
	}
	if s.loading {
		s.stale = true
		return
	}
	s.loading, s.stale = true, false
	go func() {
		var waiting []c.ServicePluginApproval
		err := d.client.Request(context.Background(), "plugins.approvals", map[string]any{}, &waiting)
		mygo.RunOnMain(func() {
			s.loading = false
			if err == nil {
				s.waiting = waiting
			}
			if s.stale {
				d.loadPluginApprovals()
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

// answerPluginApproval sends the user's decision and makes room for the next
// question.
func (d *desktop) answerPluginApproval(ctx *n.Context, allow bool) {
	s := &d.pluginApprovals
	id := s.shown.ID
	s.open, s.answered = false, ctx.Now()
	s.waiting = slices.DeleteFunc(slices.Clone(s.waiting), func(ask c.ServicePluginApproval) bool { return ask.ID == id })
	go func() {
		err := d.client.Request(context.Background(), "plugins.answer", c.ServicePluginAnswer{ID: id, Allow: allow}, nil)
		if err != nil {
			mygo.RunOnMain(func() {
				d.toastError(d.tr.ErrorTitlesTogglePlugin(), err, "userErrors.settings")
				d.loadPluginApprovals() // The call still waits.
			})
		}
	}()
}

// pluginApprovalDialog asks about one call at a time, the oldest first.
func (d *desktop) pluginApprovalDialog(ctx *n.Context) {
	s, t, tr := &d.pluginApprovals, d.theme, d.tr
	switch {
	case s.open:
		// The agent gave up, or another window answered.
		s.open = slices.ContainsFunc(s.waiting, func(ask c.ServicePluginApproval) bool { return ask.ID == s.shown.ID })
	case len(s.waiting) > 0:
		if wait := pluginApprovalGap - ctx.Now().Sub(s.answered); wait > 0 {
			ctx.After(wait)
		} else {
			s.shown, s.open = s.waiting[0], true
		}
	}
	if s.shown.ID == "" {
		return
	}
	ask := s.shown
	wasOpen, allow := s.open, false
	options := u.AlertDialogOptions{Title: tr.PluginApprovalTitle(ask.ProviderName, ask.PluginName), Description: ask.Tool}
	options.Footer = func() {
		t.AlertDialogCancel(ctx, &s.open, options, u.ButtonOptions{Label: tr.ChatResponseDecline()})
		allow = t.AlertDialogAction(ctx.Key("allow"), &s.open, options, u.ButtonOptions{Label: tr.ChatResponseAccept()}, false).Clicked()
	}
	t.AlertDialogContent(ctx.Key("plugin-approval"), &s.dialog, &s.open, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, options.Title)
			t.AlertDialogDescription(ctx, ask.Tool)
		})
		if ask.Arguments == "" {
			return
		}
		n.Scroll(ctx.Key(ask.ID)).FillWidth().MaxHeight(240).Radius(u.RadiusLG).Background(t.Tokens.Color("sunken")).Children(func() {
			n.Text(ctx, ask.Arguments).FillWidth().Padding(10, 12).Wrap().Selectable().Font(t.CodeFont).FontSize(t.CodeFontSize)
		})
	})
	// Closing it in any other way than with its button is a refusal.
	if wasOpen && !s.open {
		d.answerPluginApproval(ctx, allow)
	}
}
