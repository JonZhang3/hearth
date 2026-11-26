package main

import (
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

func TestChatTitleProjectChoiceUsesPreferredAvailableWorktree(t *testing.T) {
	for _, reduceMotion := range []bool{false, true} {
		name := "animated"
		if reduceMotion {
			name = "reduced-motion"
		}
		t.Run(name, func(t *testing.T) { testWorktreeTitleSelection(t, reduceMotion) })
	}
}

func testWorktreeTitleSelection(t *testing.T, reduceMotion bool) {
	host, binding := "ssh-host", "binding"
	remote := []c.ProjectHostBinding{{ID: binding, Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &host}}}
	d := &desktop{
		theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"},
		data: &app.ActivatedProjects{
			Session: &c.WorktreeSession{WorktreeID: "source"},
			Projects: []c.ProjectWithWorktrees{
				{Project: c.Project{ID: "current", Name: "Current", IconPreference: c.ProjectIconPreference{Kind: "emoji", Value: "🌱"}},
					Worktrees: []c.Worktree{{ID: "source", Path: "/Source", Availability: "available"}}},
				{Project: c.Project{ID: "next", Name: "Next", IconPreference: c.ProjectIconPreference{Kind: "emoji", Value: "🌿"}},
					HostBindings: &remote,
					Worktrees: []c.Worktree{
						{ID: "offline", Path: "/Offline", Availability: "unavailable"},
						{ID: "first", Path: "/First", Availability: "available"},
						{ID: "second", Path: "/Second", Availability: "available", BindingID: &binding},
					}},
			},
		},
	}
	selected := ""
	view := n.NewTesterWith(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.worktreeTitleSelecting(ctx, func(id string) { selected = id })
	}, 760, 480, n.TesterOptions{Preferences: n.Preferences{ReduceMotion: reduceMotion}})
	view.Frame()
	if err := view.Click(d.tr.ChatChooseProject()); err != nil {
		t.Fatal(err)
	}
	view.Key(0, n.KeyEscape)
	for range 20 {
		view.Advance(16 * time.Millisecond)
	}
	if selected != "" {
		t.Fatal("cancel changed Worktree ownership")
	}
	if err := view.Click(d.tr.ChatChooseProject()); err != nil {
		t.Fatal(err)
	}
	view.Key(0, n.KeyDown)
	view.Key(0, n.KeyEnter)
	for range 20 {
		view.Advance(16 * time.Millisecond)
	}
	// The unavailable checkout is skipped and this computer wins over SSH.
	if selected != "first" {
		t.Fatalf("choosing the Project selected %q, want its preferred available Worktree", selected)
	}
	if !view.Focused(d.tr.ChatChooseProject()) {
		t.Fatal("selection did not return focus to the Project trigger")
	}
}
