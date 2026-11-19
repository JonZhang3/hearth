package main

import (
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
	"regexp"
	"strings"
)

type workspaceTitleState struct {
	projectOpen, workspaceOpen       bool
	pendingProject                   string
	openFrames                       int
	projectPopover, workspacePopover u.MorphPopoverState
}

var titleParts = regexp.MustCompile(`(<project\s*/>|<workspace\s*/>)`)

func (d *desktop) workspaceTitle(ctx *n.Context) {
	d.workspaceTitleSelecting(ctx, d.selectWorkspace)
}

func (d *desktop) workspaceTitleSelecting(ctx *n.Context, onSelect func(string)) {
	d.workspaceTitlePicker(ctx, &d.title, onSelect, d.busy, "")
}

func (d *desktop) workspaceTitlePicker(ctx *n.Context, s *workspaceTitleState, onSelect func(string), disabled bool, disabledReason string) {
	var project *c.ProjectWithWorkspaces
	var workspace *c.Workspace
	for i := range d.data.Projects {
		p := &d.data.Projects[i]
		for j := range p.Workspaces {
			w := &p.Workspaces[j]
			if w.ID == d.data.Session.WorkspaceID {
				project, workspace = p, w
			}
		}
	}
	if project == nil || workspace == nil {
		return
	}
	if disabled || onSelect == nil {
		s.projectOpen, s.workspaceOpen, s.openFrames = false, false, 0
	}
	if s.openFrames > 0 {
		s.openFrames--
		ctx.AnimationFrame()
		if s.openFrames == 0 {
			s.workspaceOpen = true
		}
	}
	var projectAnchor, workspaceAnchor n.Element
	title := d.tr.ChatEmptyTitle()
	n.Row(ctx).Key("workspace-title").Wrap().MaxWidth(768).MaxWidthPercent(100).Justify(n.Center).AlignItems(n.Center).Gap(8).Role(n.RoleHeading).Level(1).Children(func() {
		offset := 0
		text := func(value string) {
			if strings.TrimSpace(value) != "" {
				n.Text(ctx, strings.TrimSpace(value)).FontSize(d.theme.UIFontSize * 30 / 14).FontWeight(400)
			}
		}
		for _, match := range titleParts.FindAllStringIndex(title, -1) {
			text(title[offset:match[0]])
			part := title[match[0]:match[1]]
			name, label, open := workspaceName(*workspace), d.tr.ChatChooseWorkspace(), s.workspaceOpen
			if strings.Contains(part, "project") {
				name, label, open = project.Project.Name, d.tr.ChatChooseProject(), s.projectOpen
			}
			if onSelect == nil {
				nameText := n.Text(ctx, name).Key(part).MaxWidth(288).SingleLine().FontSize(d.theme.UIFontSize * 30 / 14).FontWeight(400)
				d.themeTitleUnderline(ctx, nameText)
				offset = match[1]
				continue
			}
			button := n.ButtonBase(ctx).Key(part).Label(label).HasPopup(n.PopupDialog).Expanded(open).Disabled(disabled).DimDisabled(false).MinWidth(0).MaxWidth(288).Padding(0).FontWeight(400).FontSize(d.theme.UIFontSize * 30 / 14).Background(n.Transparent)
			d.themeTitleUnderline(ctx, button)
			button.Children(func() { n.Text(ctx, name).SingleLine() })
			d.theme.Tooltip(ctx, button, disabledReason)
			if strings.Contains(part, "project") {
				projectAnchor = button
				if button.Clicked() {
					s.projectOpen = !s.projectOpen
					s.workspaceOpen = false
					s.pendingProject = ""
					button.Focus()
				}
			} else {
				workspaceAnchor = button
				if button.Clicked() {
					s.workspaceOpen = !s.workspaceOpen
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
		s.projectPopover, s.workspacePopover = u.MorphPopoverState{}, u.MorphPopoverState{}
		s.pendingProject = ""
		return
	}
	d.theme.MorphPopover(ctx, &s.projectPopover, projectAnchor, &s.projectOpen, 224, d.tr.ChatChooseProject(), func() {
		var options []u.PopoverListOption
		for _, p := range d.data.Projects {
			available := false
			for _, w := range p.Workspaces {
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
			s.pendingProject = id
			s.projectOpen = false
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
	d.theme.MorphPopover(ctx, &s.workspacePopover, workspaceAnchor, &s.workspaceOpen, 224, d.tr.ChatChooseWorkspace(), func() {
		var options []u.PopoverListOption
		for _, w := range pending.Workspaces {
			if w.Availability != "available" {
				continue
			}
			icon, badge, status, description := "GitBranchIcon", "", "", ""
			if pending.Project.VCS != "git" {
				icon = "Folder01Icon"
			}
			binding := workspaceBinding(*pending, w)
			if binding != nil && binding.Host.ConnectionProfileID != nil {
				badge = "remote"
				status = d.sshAuth.connections[*binding.Host.ConnectionProfileID].Status
				description = "SSH · " + d.workspaceSSHStatusLabel(status)
			}
			options = append(options, u.PopoverListOption{ID: w.ID, Label: workspaceName(w), Description: description, Icon: func() {
				d.sidebarBadgedIcon(ctx, func() n.Element { return n.Icon(ctx, icons.Get(icon, false)).Size(16, 16) }, badge, status)
			}})
		}
		if id := d.theme.PopoverOptionsList(ctx, d.tr.ChatChooseWorkspace(), workspace.ID, s.workspaceOpen, options); id != "" {
			s.workspaceOpen = false
			s.pendingProject = ""
			workspaceAnchor.Focus()
			onSelect(id)
		}
	})
	if !s.projectOpen && !s.workspaceOpen && s.openFrames == 0 {
		s.pendingProject = ""
	}
}

func (d *desktop) workspaceSSHStatusLabel(status string) string {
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

func workspaceBinding(project c.ProjectWithWorkspaces, w c.Workspace) *c.ProjectHostBinding {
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
