package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

func TestSidebarHistoryKeepsVisibleChatWhenNewerRowsArrive(t *testing.T) {
	const workspace = "workspace"
	summary := func(index int) c.WorkspaceAgentSummary {
		key := fmt.Sprintf("%03d", index)
		return c.WorkspaceAgentSummary{WorkspaceID: workspace, Kind: "chat", ThreadID: key, Title: "Chat " + key, SortAt: key}
	}
	history := &sidebarChatHistory{loaded: true, limit: 80}
	for index := 1; index <= 80; index++ {
		history.items = append(history.items, summary(index))
	}
	d := &desktop{data: &app.ActivatedProjects{}, theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	s := &d.sidebarChats
	s.workspaces = map[string]*sidebarChatHistory{workspace: history}
	view := n.NewTesterWith(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		scroll := n.Scroll(ctx).Fill().TrackScroll(&s.scroll)
		s.viewport = scroll.Bounds()
		s.beginSidebarFrame()
		scroll.Children(func() { d.workspaceChatRows(ctx, workspace, true) })
		s.restoreSidebarAnchor(ctx)
	}, 310, 230, n.TesterOptions{Preferences: n.Preferences{ReduceMotion: true}})
	s.scroll.Y = 915
	view.Frame()
	view.Advance(50 * time.Millisecond)
	const title = "Chat 048"
	before, ok := view.AccessByRole(n.RoleButton, title)
	if !ok || before.Bounds.Y < 0 || before.Bounds.Y >= 230 {
		t.Fatalf("reading position was not reached: %+v, scroll=%v", before.Bounds, s.scroll.Y)
	}
	if _, ok := view.AccessByRole(n.RoleButton, "Chat 001"); ok {
		t.Fatal("offscreen history still exposes interactive rows")
	}
	for index := 81; index <= 84; index++ {
		history.items = append(history.items, summary(index))
	}
	history.limit += 4
	view.Frame()
	view.Advance(50 * time.Millisecond)
	after, ok := view.AccessByRole(n.RoleButton, title)
	if !ok || before.Bounds.Y != after.Bounds.Y {
		t.Fatalf("visible Chat jumped from %v to %v, scroll=%v", before.Bounds.Y, after.Bounds.Y, s.scroll.Y)
	}
	history.items = history.items[:80]
	history.limit -= 4
	view.Frame()
	view.Advance(50 * time.Millisecond)
	after, ok = view.AccessByRole(n.RoleButton, title)
	if !ok || before.Bounds.Y != after.Bounds.Y {
		t.Fatalf("visible Chat jumped after removal: %v to %v", before.Bounds.Y, after.Bounds.Y)
	}
}
