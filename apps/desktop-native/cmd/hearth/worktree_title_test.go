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

func TestWorktreeTitleKeyboardCommitsOnlyAvailableWorktree(t *testing.T) {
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
	chooseNextProject := func() {
		t.Helper()
		if err := view.Click(d.tr.ChatChooseProject()); err != nil {
			t.Fatal(err)
		}
		view.Key(0, n.KeyDown)
		view.Key(0, n.KeyEnter)
		for range 20 {
			view.Advance(16 * time.Millisecond)
		}
		if selected != "" || !d.title.worktreeOpen || d.title.pendingProject != "next" {
			t.Fatal("choosing the project did not wait for Worktree confirmation")
		}
	}
	view.Frame()
	chooseNextProject()
	view.Key(0, n.KeyEscape)
	for range 20 {
		view.Advance(16 * time.Millisecond)
	}
	if selected != "" {
		t.Fatal("cancel changed Worktree ownership")
	}
	if !view.Focused(d.tr.ChatChooseWorktree()) {
		t.Fatal("cancel did not return focus to the Worktree trigger")
	}
	chooseNextProject()
	first, ok := view.AccessByRole(n.RoleOption, "First")
	if !ok {
		t.Fatal("first available Worktree is missing")
	}
	second, ok := view.AccessByRole(n.RoleOption, "Second")
	if !ok || second.Description != "SSH · "+d.tr.SshStatusDisconnected() {
		t.Fatal("SSH status was missing from the Worktree option")
	}
	view.Move(first.Bounds.X+first.Bounds.W/2, first.Bounds.Y+first.Bounds.H/2)
	view.Key(0, n.KeyDown)
	if !view.Focused("Second") {
		t.Fatal("pointer hover prevented keyboard navigation")
	}
	view.Key(0, n.KeyEnter)
	if selected != "second" {
		t.Fatalf("activated %q instead of the second available Worktree", selected)
	}
	if !view.Focused(d.tr.ChatChooseWorktree()) {
		t.Fatal("selection did not return focus to the Worktree trigger")
	}
}
