package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	native "github.com/egoist/mygo/ui"
)

// WorktreeEmptyOptions represents both original empty surfaces. The worktree
// title is rendered by its real owner so switching worktrees keeps its behavior.
type WorktreeEmptyOptions struct {
	Translate           i18n.Translator
	ShowWorktreeActions bool
	CreateDisabled      bool
	WorktreeTitle       func()
	OnAddProject        func()
	OnCreateChat        func()
}

func (t *Theme) WorktreeEmpty(c *native.Context, logo *assets.LogoState, o WorktreeEmptyOptions) {
	if logo == nil || o.OnAddProject == nil || o.ShowWorktreeActions && o.OnCreateChat == nil && !o.CreateDisabled {
		panic("worktree empty actions require their business owners")
	}
	type action struct {
		id, icon, label string
		run             func()
	}
	actions := []action{{"add-project", "Add01Icon", o.Translate.NavigationAddProject(), o.OnAddProject}}
	if o.ShowWorktreeActions {
		actions = append(actions, action{"chat", "Chat01Icon", o.Translate.TabsNewChat(), o.OnCreateChat})
	}
	native.Column(c).Key("worktree-empty").Grow(1).FillWidth().MinHeight(0).Padding(24).AlignItems(native.Center).Justify(native.Center).Children(func() {
		native.Column(c).FillWidth().AlignItems(native.Center).Gap(32).Children(func() {
			native.Column(c).AlignItems(native.Center).Gap(16).Children(func() {
				logo.Render(c, 72)
				if o.ShowWorktreeActions && o.WorktreeTitle != nil {
					o.WorktreeTitle()
				} else {
					label := o.Translate.WorktreeNoActiveActionPrompt()
					if o.ShowWorktreeActions {
						label = o.Translate.WorktreeEmptyActionPrompt()
					}
					native.Text(c, label).FontSize(t.UIFontSize * 1.125).TextColor(t.Tokens.Color("muted-foreground"))
				}
			})
			maximum, columns := float32(212), 1
			if o.ShowWorktreeActions {
				maximum, columns = 440, 2
			}
			native.Column(c).FillWidth().MaxWidth(maximum).Gap(12).Children(func() {
				for row := 0; row < len(actions); row += columns {
					native.Row(c).Key(row).FillWidth().Gap(12).Children(func() {
						for i := row; i < min(row+columns, len(actions)); i++ {
							a := actions[i]
							e := t.worktreeAction(c, a.id, a.label, a.icon)
							if a.id != "add-project" && o.CreateDisabled {
								e.Disabled(true).DimDisabled(false)
							}
							if e.Clicked() {
								a.run()
							}
						}
					})
				}
			})
		})
	})
}

func (t *Theme) worktreeAction(c *native.Context, id, label, icon string) native.Element {
	e := t.ButtonBase(c, false).Key(id).Label(label).Column().Grow(1).Basis(0).MinWidth(0).MinHeight(96).Padding(16).Radius(RadiusXL).AlignItems(native.Start).Justify(native.SpaceBetween)
	background, border, shadow := t.Tokens.Color("raised"), t.Tokens.Color("edge"), "whisper"
	foreground := t.Tokens.Color("muted-foreground")
	if e.Hovered() {
		background, border, shadow = t.Tokens.Color("raised-hover"), t.Tokens.Color("edge-strong"), "raised"
		foreground = t.Tokens.Color("foreground")
	}
	e.Background(t.color(e, "fill", background, e.Pressed())).Border(1, t.color(e, "edge", border, e.Pressed())).TextColor(t.Tokens.Color("foreground"))
	t.Tokens.Elevate(e, shadow)
	t.focus(e, false)
	scale := float32(1)
	if e.Pressed() {
		scale = .98
	}
	e.AnimatePose(native.Pose{Scale: scale}, t.Tokens.Animation("motion-fast", "easing-standard"))
	e.Children(func() {
		native.Icon(c, icons.Get(icon, false)).Size(20, 20).TextColor(foreground)
		native.Text(c, label).FontSize(t.UIFontSize).FontWeight(500)
	})
	return e
}
