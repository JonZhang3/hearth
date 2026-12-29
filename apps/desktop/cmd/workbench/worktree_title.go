package main

import (
	"path/filepath"
	"regexp"
	"strings"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

type worktreeTitleState struct {
	projectOpen, worktreeOpen       bool
	pendingProject                  string
	openFrames                      int
	projectPopover, worktreePopover u.MorphPopoverState
}

var titleParts = regexp.MustCompile(`(<project\s*/>|<worktree\s*/>)`)

func (d *desktop) worktreeTitlePicker(ctx *n.Context, s *worktreeTitleState, onSelect func(string), disabled bool, disabledReason string) {
	var project *c.ProjectWithWorktrees
	var worktree *c.Worktree
	for i := range d.data.Projects {
		p := &d.data.Projects[i]
		for j := range p.Worktrees {
			w := &p.Worktrees[j]
			if w.ID == d.data.Session.WorktreeID {
				project, worktree = p, w
			}
		}
	}
	if project == nil || worktree == nil {
		return
	}
	if project.Standalone() {
		n.Text(ctx, d.tr.ChatLandingTitle()).FontSize(d.theme.UIFontSize * 30 / 14).FontWeight(400).Role(n.RoleHeading).Level(1)
		return
	}
	if disabled || onSelect == nil {
		s.projectOpen, s.worktreeOpen, s.openFrames = false, false, 0
	}
	if s.openFrames > 0 {
		s.openFrames--
		ctx.AnimationFrame()
		if s.openFrames == 0 {
			s.worktreeOpen = true
		}
	}
	var projectAnchor, worktreeAnchor n.Element
	title := d.tr.ChatEmptyTitle()
	n.Row(ctx).Key("worktree-title").Wrap().MaxWidth(768).MaxWidthPercent(100).Justify(n.Center).AlignItems(n.Center).Gap(8).Role(n.RoleHeading).Level(1).Children(func() {
		offset := 0
		text := func(value string) {
			if strings.TrimSpace(value) != "" {
				n.Text(ctx, strings.TrimSpace(value)).FontSize(d.theme.UIFontSize * 30 / 14).FontWeight(400)
			}
		}
		for _, match := range titleParts.FindAllStringIndex(title, -1) {
			text(title[offset:match[0]])
			part := title[match[0]:match[1]]
			name, label, open := projectWorktreeName(*project, *worktree), d.tr.ChatChooseWorktree(), s.worktreeOpen
			if strings.Contains(part, "project") {
				name, label, open = project.Project.Name, d.tr.ChatChooseProject(), s.projectOpen
			}
			if onSelect == nil {
				nameText := n.Text(ctx, name).Key(part).MaxWidth(288).SingleLine().FontSize(d.theme.UIFontSize * 30 / 14).FontWeight(400)
				d.themeTitleUnderline(ctx, nameText)
				offset = match[1]
				continue
			}
			button := d.theme.ButtonBase(ctx, disabled).Key(part).Label(label).HasPopup(n.PopupDialog).Expanded(open).DimDisabled(false).MinWidth(0).MaxWidth(288).Padding(0).FontWeight(400).FontSize(d.theme.UIFontSize * 30 / 14).Background(n.Transparent)
			d.themeTitleUnderline(ctx, button)
			button.Children(func() { n.Text(ctx, name).SingleLine() })
			d.theme.Tooltip(ctx, button, disabledReason)
			if strings.Contains(part, "project") {
				projectAnchor = button
				if button.Clicked() {
					s.projectOpen = !s.projectOpen
					s.worktreeOpen = false
					s.pendingProject = ""
					button.Focus()
				}
			} else {
				worktreeAnchor = button
				if button.Clicked() {
					s.worktreeOpen = !s.worktreeOpen
					s.projectOpen = false
					s.pendingProject = project.Project.ID
					button.Focus()
				}
			}
			offset = match[1]
		}
		text(title[offset:])
	})
	if onSelect == nil {
		// A static title no longer owns popup anchors.
		s.projectPopover, s.worktreePopover = u.MorphPopoverState{}, u.MorphPopoverState{}
		s.pendingProject = ""
		return
	}
	d.theme.MorphPopover(ctx, &s.projectPopover, projectAnchor, &s.projectOpen, 224, d.tr.ChatChooseProject(), func() {
		var options []u.PopoverListOption
		for _, p := range d.data.Projects {
			available := false
			for _, w := range p.Worktrees {
				if w.Availability == "available" {
					available = true
					break
				}
			}
			if !available {
				continue
			}
			options = append(options, u.PopoverListOption{ID: p.Project.ID, Label: p.Project.Name, Icon: func() { d.projectMark(ctx, p.Project.ID, p.Project.IconPreference, false) }})
		}
		if id := d.theme.PopoverOptionsList(ctx, d.tr.ChatChooseProject(), project.Project.ID, s.projectOpen, options); id != "" {
			s.projectOpen = false
			if !worktreeAnchor.Valid() {
				// A title without a Worktree picks the Project's preferred
				// checkout, the one its new Chat button uses.
				projectAnchor.Focus()
				for _, p := range d.data.Projects {
					if p.Project.ID == id && id != project.Project.ID {
						if w := d.projectChatWorktree(p); w != nil {
							onSelect(w.ID)
						}
					}
				}
				return
			}
			s.pendingProject = id
			s.openFrames = 2
			ctx.AnimationFrame()
		}
	})
	pending := project
	for i := range d.data.Projects {
		if d.data.Projects[i].Project.ID == s.pendingProject {
			pending = &d.data.Projects[i]
		}
	}
	d.theme.MorphPopover(ctx, &s.worktreePopover, worktreeAnchor, &s.worktreeOpen, 224, d.tr.ChatChooseWorktree(), func() {
		var options []u.PopoverListOption
		for _, w := range pending.Worktrees {
			if w.Availability != "available" || w.Beside() {
				continue
			}
			badge, status, description := "", "", ""
			binding := worktreeBinding(*pending, w)
			if binding != nil && binding.Host.ConnectionProfileID != nil {
				badge = "remote"
				status = d.sshAuth.connections[*binding.Host.ConnectionProfileID].Status
				description = "SSH · " + d.worktreeSSHStatusLabel(status)
			}
			options = append(options, u.PopoverListOption{ID: w.ID, Label: projectWorktreeName(*pending, w), Description: description, Icon: func() {
				d.sidebarBadgedIcon(ctx, func() n.Element { return drawWorktreeIcon(ctx, worktreeInGit(*pending, w)).Size(16, 16) }, badge, status)
			}})
		}
		if id := d.theme.PopoverOptionsList(ctx, d.tr.ChatChooseWorktree(), worktree.ID, s.worktreeOpen, options); id != "" {
			s.worktreeOpen = false
			s.pendingProject = ""
			worktreeAnchor.Focus()
			onSelect(id)
		}
	})
	if !s.projectOpen && !s.worktreeOpen && s.openFrames == 0 {
		s.pendingProject = ""
	}
}

func (d *desktop) worktreeSSHStatusLabel(status string) string {
	switch status {
	case "connected":
		return d.tr.SshStatusConnected()
	case "connecting":
		return d.tr.SshStatusConnecting()
	case "error":
		return d.tr.SshStatusError()
	default:
		return d.tr.SshStatusDisconnected()
	}
}

// localFolders lists a Project's folders on this computer, the main one first.
func localFolders(project c.ProjectWithWorktrees) []c.ProjectHostBinding {
	var folders []c.ProjectHostBinding
	if project.HostBindings != nil {
		for _, binding := range *project.HostBindings {
			if binding.Host.Kind == "local" {
				folders = append(folders, binding)
			}
		}
	}
	return folders
}

// projectOverSSH tells whether a Project is on an SSH host, where it can have only one
// folder.
func projectOverSSH(project c.ProjectWithWorktrees) bool {
	return project.HostBindings != nil && len(*project.HostBindings) > len(localFolders(project))
}

// worktreeFolderName names the main checkout of a Project with several folders by its
// folder, as all of them may be on the same branch. It is empty for any other Worktree.
func worktreeFolderName(project c.ProjectWithWorktrees, w c.Worktree) string {
	if !w.IsMainWorktree || len(localFolders(project)) < 2 {
		return ""
	}
	return filepath.Base(w.Path)
}

// projectWorktreeName is worktreeName where a Project's Worktrees are told apart.
func projectWorktreeName(project c.ProjectWithWorktrees, w c.Worktree) string {
	if folder := worktreeFolderName(project, w); folder != "" && (w.DisplayName == nil || *w.DisplayName == nil || **w.DisplayName == "") {
		return folder
	}
	return worktreeName(w)
}

// worktreeInGit tells whether a Worktree is a checkout of a repository. A Project can
// have both repositories and plain folders.
func worktreeInGit(project c.ProjectWithWorktrees, w c.Worktree) bool {
	if binding := worktreeBinding(project, w); binding != nil {
		return binding.VCS == "git"
	}
	return project.Project.VCS == "git"
}

func worktreeBinding(project c.ProjectWithWorktrees, w c.Worktree) *c.ProjectHostBinding {
	if w.BindingID == nil || project.HostBindings == nil {
		return nil
	}
	for i := range *project.HostBindings {
		binding := &(*project.HostBindings)[i]
		if binding.ID == *w.BindingID {
			return binding
		}
	}
	return nil
}
func (d *desktop) themeTitleUnderline(ctx *n.Context, e n.Element) {
	color := d.theme.Tokens.Color("muted-foreground")
	if e.Hovered() || e.Focused() {
		color = d.theme.Tokens.Color("foreground")
	}
	e.DrawOver(func(p *n.Painter, r n.Rect) {
		for x := r.X; x < r.X+r.W; x += 3 {
			p.Fill(n.Rect{X: x, Y: r.Y + r.H - 1, W: 1, H: 1}, color, 0)
		}
	})
}
