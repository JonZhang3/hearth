package ui

import (
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	native "github.com/egoist/mygo/ui"
)

// WorktreeSidebarOptions keeps tree rows, updates and settings actions owned by
// their existing feature controllers; the shell never substitutes those flows.
type WorktreeSidebarOptions struct {
	Translate                          i18n.Translator
	SearchShortcut                     string
	OnSearch, OnAddProject             func()
	GithubEnabled, TasksOpen           bool
	OnTasks                            func()
	ProjectCount                       int
	Pins, ProjectRows, AgentListStatus func()
	Updates, SettingsActions           func()
}

func (t *Theme) WorktreeSidebar(c *native.Context, o WorktreeSidebarOptions) {
	if o.OnSearch == nil || o.OnAddProject == nil || o.SettingsActions == nil || o.ProjectCount > 0 && o.ProjectRows == nil || o.GithubEnabled && o.OnTasks == nil {
		panic("worktree sidebar requires feature action owners")
	}
	native.Column(c).Fill().Children(func() {
		native.Box(c).Height(52).Shrink(0).FillWidth().DragWindow()
		native.Column(c).FillWidth().Padding(0, 8, 8, 8).Gap(6).Children(func() {
			if t.SidebarMenuButton(c, o.Translate.NavigationSearch(), false, false, func() {
				native.Icon(c, icons.Get("Search01Icon", false)).Size(16, 16)
				native.Text(c, o.Translate.NavigationSearch()).Grow(1)
				t.Kbd(c, o.SearchShortcut, false)
			}).Clicked() {
				o.OnSearch()
			}
			if o.GithubEnabled && t.SidebarMenuButton(c, o.Translate.GithubTasks(), o.TasksOpen, false, func() {
				native.Icon(c, icons.Get("Task01Icon", false)).Size(16, 16)
				native.Text(c, o.Translate.GithubTasks())
			}).Clicked() {
				o.OnTasks()
			}
		})
		native.Scroll(c).Key("sidebar-scroll").Grow(1).MinHeight(0).FillWidth().Scrollbars(c.Preferences().ScrollbarMode != native.ScrollbarDefault).Children(func() {
			if o.Pins != nil {
				o.Pins()
			}
			native.Column(c).FillWidth().Padding(8).Children(func() {
				t.SidebarGroupLabel(c, o.Translate.NavigationProjects())
				native.Box(c).Absolute().Top(12).Right(12).Children(func() {
					if t.Button(c, ButtonOptions{Label: o.Translate.NavigationAddProject(), Variant: ButtonGhost, Size: "icon-sm", Children: func() { native.Icon(c, icons.Get("FolderAddIcon", false)).Size(16, 16) }}).Clicked() {
						o.OnAddProject()
					}
				})
				if o.ProjectCount == 0 {
					native.Text(c, o.Translate.NavigationNoProjects()).Padding(4, 8).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				} else {
					o.ProjectRows()
				}
				if o.AgentListStatus != nil {
					o.AgentListStatus()
				}
			})
		})
		native.Column(c).Key("sidebar-footer").FillWidth().Padding(8).Gap(8).Children(func() {
			if o.Updates != nil {
				o.Updates()
			}
			o.SettingsActions()
		})
	})
}
