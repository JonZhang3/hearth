package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// projectAddState is one opening of the dialog that puts a new Project together. Work
// that ends later belongs to the opening that began it and never changes another one.
type projectAddState struct {
	dialog u.DialogState
	// name follows the folders, as suggested, until the person changes it.
	name, suggested string
	icon            c.ProjectIconPreference
	iconPicker      u.ProjectIconPickerState
	menu            u.ContextMenuState
	sources         []*projectSource
	// together is what several folders on this computer suggest as a name.
	together string
	// inside is the plain folder that was chosen and holds the repositories listed
	// instead, if any. It can be taken by itself.
	inside string
}

func (d *desktop) projectAddBlocked() bool {
	return d.projectAdding
}

func (d *desktop) openProject() {
	if d.projectAddBlocked() || d.projectAddOpen {
		return
	}
	d.projectAdd = &projectAddState{icon: c.ProjectIconPreference{Kind: "automatic"}}
	d.projectAddOpen = true
	d.failure = i18n.UserMessage{}
}

// closeProjectAdd closes the dialog. Its clones are deleted unless a Project has them.
func (d *desktop) closeProjectAdd() {
	if s := d.newProject(); s != nil {
		d.projectAddOpen = false
		for _, source := range s.sources {
			d.discardSource(source)
		}
	}
}

// newProject is the Project being put together, or nil.
func (d *desktop) newProject() *projectAddState {
	if !d.projectAddOpen {
		return nil
	}
	return d.projectAdd // Kept after closing, as the dialog still shows it while it leaves.
}

// A project submission owns a selection intent before its asynchronous work
// starts. Earlier Worktree reads must not commit over the new project.
func (d *desktop) beginProjectNavigation() func() bool {
	d.clearDeferredWorktreeNavigation()
	return d.beginWorktreeNavigation()
}

func (d *desktop) projectNavigationResult(ctx context.Context, current func() bool, data *app.ActivatedProjects) *app.ActivatedProjects {
	if data == nil && current() {
		data, _ = d.owner.Load(ctx)
	}
	return data
}

func (d *desktop) finishProjectNavigation(current func() bool, data *app.ActivatedProjects, project *c.ProjectWithWorktrees) {
	if project != nil && d.data != nil {
		i := slices.IndexFunc(d.data.Projects, func(item c.ProjectWithWorktrees) bool { return item.Project.ID == project.Project.ID })
		if i < 0 {
			d.data.Projects = append(d.data.Projects, *project)
		} else if current() {
			d.data.Projects[i] = *project
		}
		if d.collapsed[sidebarProjectsGroup] {
			d.toggleSidebarDisclosure(sidebarProjectsGroup)
		}
	}
	if current() {
		d.sidebarNavigating = false
		d.applyNavigation(data)
	}
}

// pickFolders lets the person choose folders in the system's dialog, and hands them on.
func (d *desktop) pickFolders(chosen func(paths []string)) {
	if d.projectAddBlocked() {
		return
	}
	d.projectAdding = true
	d.failure = i18n.UserMessage{}
	d.runCloseWork(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: d.tr.ProjectFoldersChoose(), Directory: true, Multiple: true})
		mygo.RunOnMain(func() {
			d.projectAdding = false
			if err != nil {
				d.foldersFailed(err)
			} else if len(paths) > 0 {
				chosen(paths)
			}
			d.window.Invalidate()
		})
	})
}

// offerFolders puts folders on this computer in the dialog, which opens if it is not. A
// plain folder with several repositories is offered as these.
func (d *desktop) offerFolders(paths []string) {
	d.openProject()
	s := d.newProject()
	if s == nil || d.projectAddBlocked() {
		return
	}
	d.projectAdding = true
	d.failure = i18n.UserMessage{}
	var listed []string
	for _, source := range s.sources {
		if source.host == "" && source.kind != sourceCreate && !source.unfinished() {
			listed = append(listed, source.path)
		}
	}
	d.runCloseWork(func() {
		ctx := context.Background()
		found, err := d.client.InspectProjectFolders(ctx, append(listed, paths...))
		inside := ""
		if err == nil && len(found.Folders) == 1 && len(found.Folders[0].Repositories) > 0 {
			inside = found.Folders[0].Path
			found, err = d.client.InspectProjectFolders(ctx, found.Folders[0].Repositories)
		}
		mygo.RunOnMain(func() {
			defer d.window.Invalidate()
			d.projectAdding = false
			if d.newProject() != s {
				return
			}
			if err != nil {
				d.foldersFailed(err)
				return
			}
			add := func() {
				s.inside, s.together = inside, ""
				if len(found.Folders) > 1 {
					s.together = found.Name
				}
				for _, folder := range found.Folders {
					if !slices.Contains(listed, folder.Path) {
						s.sources = append(s.sources, &projectSource{kind: sourceLocal, path: folder.Path, vcs: folder.VCS})
					}
				}
				s.suggest()
			}
			if found.Relink != nil && len(listed) == 0 {
				d.projectRelink = &projectRelinkState{question: relinkOffered, open: true, activate: true, projects: []c.ProjectRelinkCandidate{*found.Relink}, declined: add}
				return
			}
			add()
		})
	})
}

// suggest names the Project after its folders, unless the person named it.
func (s *projectAddState) suggest() {
	suggested := ""
	if len(s.sources) > 0 {
		suggested = s.sources[0].name()
	}
	if s.together != "" && len(s.sources) > 1 {
		suggested = s.together
	}
	if s.name == s.suggested {
		s.name = suggested
	}
	s.suggested = suggested
}

// drop takes a source off the list. From here on the list is the person's own choice, no
// longer what a folder holds.
func (s *projectAddState) drop(source *projectSource) {
	s.sources = slices.DeleteFunc(slices.Clone(s.sources), func(other *projectSource) bool { return other == source })
	s.inside = ""
	s.suggest()
}

// submission is what the dialog asks for, or nil while something is missing.
func (s *projectAddState) submission() *projectSubmission {
	name := strings.TrimSpace(s.name)
	if name == "" || len(s.sources) == 0 || slices.ContainsFunc(s.sources, (*projectSource).unfinished) {
		return nil
	}
	return &projectSubmission{name: name, icon: s.icon, sources: s.sources}
}

func (d *desktop) projectAddDialog(ctx *n.Context) {
	s, t, tr := d.projectAdd, d.theme, d.tr
	if s == nil {
		return
	}
	options := u.DialogOptions{
		Title: tr.NavigationAddProject(), Width: 560, HideCloseButton: true,
		AllowDismiss: func(reason u.DialogDismissReason) bool {
			// A click beside the dialog must not delete what was cloned.
			return !d.projectAdding && !d.relinkAsked() && (reason != u.DialogOutside || len(s.sources) == 0)
		},
	}
	open := d.projectAddOpen
	t.DialogContent(ctx, &s.dialog, &open, options, func(panel n.Element) {
		busy := d.projectAdding
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, tr.NavigationAddProject()) })
		var name n.Element
		t.InputGroup(ctx, u.InputGroupOptions{Label: tr.NavigationProjectName(), Disabled: busy}, func(group *u.InputGroupContent) {
			group.Addon(u.InlineStart, func() {
				t.ProjectIconPicker(ctx, &s.iconPicker, &s.icon, tr, busy, func() { d.projectMark(ctx, "", s.icon, false) })
			}).PaddingEnd(0)
			name = group.Input(&s.name, u.FieldOptions{Label: tr.NavigationProjectName(), Placeholder: tr.NavigationProjectName()}).MaxLength(160).AutoFocus()
		})
		n.Column(ctx).FillWidth().Gap(8).Children(func() {
			n.Row(ctx).FillWidth().AlignItems(n.Center).Justify(n.SpaceBetween).Children(func() {
				n.Text(ctx, tr.ProjectSourcesTitle()).TextColor(t.Tokens.Color("muted-foreground"))
				d.addSource(d.projectSourceButton(ctx, s, busy), nil)
			})
			d.projectSourceList(ctx, s, busy)
		})
		if d.failure.Text != "" {
			d.failureNotice(ctx, tr.ErrorTitlesAddFolder(), d.failure)
		}
		submission := s.submission()
		ready := submission != nil && !busy && !d.runtimeRecovering
		submitted := name.Submitted()
		t.DialogFooter(ctx).Children(func() {
			if s.inside != "" {
				if t.Button(ctx.Key("only"), u.ButtonOptions{Label: tr.ProjectSourcesOnly(filepath.Base(s.inside)), Variant: u.ButtonGhost, Disabled: busy}).Clicked() {
					s.sources = []*projectSource{{kind: sourceLocal, path: s.inside, vcs: "none"}}
					s.inside = ""
					s.suggest()
				}
				n.Box(ctx).Grow(1)
			}
			t.DialogClose(ctx, &open, options, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: busy})
			if t.Button(ctx.Key("submit"), u.ButtonOptions{Label: tr.ProjectAddAddTitle(), Disabled: !ready}).Clicked() {
				submitted = true
			}
		})
		if submitted && ready {
			d.submitSources(submission)
		}
	})
	if d.projectAddOpen && !open {
		d.closeProjectAdd()
	}
}

// projectSourceButton adds a folder from this computer, or in another way from its menu.
// It returns the way that was chosen.
func (d *desktop) projectSourceButton(ctx *n.Context, s *projectAddState, busy bool) (chosen string) {
	t, tr, menu := d.theme, d.tr, &s.menu
	menu.AlignEnd, menu.FitContent = true, true
	t.ButtonGroup(ctx, tr.ProjectSourcesTitle(), false, func(group *u.ButtonGroupContent) {
		if group.Button(u.ButtonOptions{Label: tr.ProjectSourcesLocal(), Variant: u.ButtonOutline, Size: "sm", InlineStart: true, Disabled: busy, Children: func() {
			n.Icon(ctx, icons.Get("Add01Icon", false)).Size(14, 14)
			n.Text(ctx, tr.ProjectSourcesLocal()).SingleLine()
		}}).Clicked() {
			chosen = sourceLocal
		}
		more := group.Button(u.ButtonOptions{Label: tr.ProjectSourcesMore(), Variant: u.ButtonOutline, Size: "icon-sm", Disabled: busy, Popup: n.PopupMenu, Expanded: menu.Open, Children: func() {
			n.Icon(ctx, icons.Get("ArrowDown01Icon", true)).Size(14, 14)
		}})
		// The button beside the menu is the first way.
		if action := t.ContextMenu(ctx, menu, more, d.projectSourceActions()[1:]); action != "" {
			chosen = action
		}
	})
	return chosen
}

// projectSourceList shows what the new Project will have.
func (d *desktop) projectSourceList(ctx *n.Context, s *projectAddState, busy bool) {
	t, tr := d.theme, d.tr
	var leaving *projectSource
	list := n.Scroll(ctx).Column().FillWidth().MaxHeight(276).Radius(u.RadiusLG).Border(1, t.Tokens.Color("border"))
	list.Children(func() {
		if len(s.sources) == 0 {
			n.Row(ctx).FillWidth().Height(64).Center().Children(func() {
				n.Text(ctx, tr.ProjectSourcesEmpty()).TextColor(t.Tokens.Color("muted-foreground"))
			})
		}
		for i, source := range s.sources {
			ctx := ctx.Key(source)
			if i > 0 {
				t.Separator(ctx, false, true)
			}
			d.projectSourceRow(ctx, source, source.name(), 12, func() {
				if source.kind == sourceLocal && source.vcs == "none" && !source.initialize &&
					t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddInitialize(), Variant: u.ButtonGhost, Size: "sm", Disabled: busy}).Clicked() {
					source.initialize = true
				}
				if source.failure.Text != "" && t.Button(ctx, u.ButtonOptions{Label: tr.NavigationRetryAgents(), Variant: u.ButtonGhost, Size: "sm", Disabled: busy}).Clicked() {
					d.cloneSource(source, s.suggest)
				}
				if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectFoldersLeaveOut(source.name()), Variant: u.ButtonGhost, Size: "icon-sm", Disabled: busy, Children: func() {
					n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(14, 14)
				}}).Clicked() {
					leaving = source
				}
			})
		}
	})
	if leaving != nil {
		d.discardSource(leaving)
		s.drop(leaving)
	}
}

// projectSourceRow draws a folder called name with its place, or the progress of its clone,
// and what can be done with it.
func (d *desktop) projectSourceRow(ctx *n.Context, source *projectSource, name string, padding float32, actions func()) {
	t, tr := d.theme, d.tr
	icon, detail, color := "FolderGitTwoIcon", source.place(tr), t.Tokens.Color("muted-foreground")
	switch {
	case source.kind == sourceCreate:
		icon = "FolderAddIcon"
	case source.host != "":
		icon = "FolderCloudIcon"
	case source.vcs == "none" && !source.initialize:
		icon = "Folder01Icon"
	}
	if source.failure.Text != "" {
		detail, color = source.failure.Text, t.Tokens.Color("destructive")
	}
	n.Row(ctx).FillWidth().MinHeight(54).Shrink(0).Padding(8, padding).Gap(11).AlignItems(n.Center).Role(n.RoleGroup).Label(name).Children(func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(18, 18).Shrink(0).TextColor(t.Tokens.Color("icon")).AccessHidden(true)
		n.Column(ctx).Grow(1).Width(0).Gap(1).Children(func() {
			n.Text(ctx, name).SingleLine()
			if source.cloning {
				d.cloneProgress(ctx, source)
				return
			}
			line := n.Text(ctx, detail).FillWidth().SingleLine().FontSize(t.CaptionFontSize()).TextColor(color)
			t.TooltipIfTruncated(ctx, line, line, strings.TrimSpace(detail+"\n"+source.failure.Detail))
		})
		n.Row(ctx).Shrink(0).Gap(4).AlignItems(n.Center).Children(actions)
	})
}

// cloneProgress shows how far a clone is, in one line.
func (d *desktop) cloneProgress(ctx *n.Context, source *projectSource) {
	t := d.theme
	phase, percent, value := d.tr.ClonePhaseLabel(source.phase), fmt.Sprintf("%d%%", source.percent), float64(source.percent)
	n.Row(ctx).FillWidth().Gap(10).AlignItems(n.Center).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
		n.Text(ctx, phase).Shrink(0).SingleLine()
		n.Box(ctx).Grow(1).Width(0).Children(func() { t.ProgressHeight(ctx, &value, phase+" "+percent, 4) })
		n.Text(ctx, percent).Shrink(0).FontFeatures("tnum")
	})
}
