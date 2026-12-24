package main

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type projectAddSSH struct {
	browsing, reading bool
	browsePath        string
	browseVersion     int
	listing           *c.ProjectDirectoryListing
	browseList        n.ListState

	host, path, url, name, parent, confirmation string
	receipt, signature                          string
	added                                       *c.ProjectAddResult
	targets                                     []c.SSHTarget
	profile                                     sshProfileForm
}

func (d *desktop) loadProjectAddHosts(s *projectAddState) {
	go func() {
		targets, err := d.client.ListSSHTargets(context.Background())
		mygo.RunOnMain(func() {
			if d.projectAdd != s || !d.palette {
				return
			}
			if err != nil {
				d.failure = d.tr.UserError(err, "userErrors.ssh")
			} else {
				s.remote.targets = targets
				d.setSSHTargets(targets)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) projectAddHost(ctx *n.Context, s *projectAddState) {
	t, tr := d.theme, d.tr
	n.Row(ctx).FillWidth().Padding(12, 16).Gap(8).AlignItems(n.Center).BorderWidth(0, 0, 1, 0).BorderColor(t.Tokens.Color("border")).Children(func() {
		label := t.FieldLabel(ctx, tr.ProjectAddHost(), u.LabelOptions{}).NaturalWidth().Shrink(0).SingleLine()
		options := []u.SelectOption{
			{Value: "add-host", Label: tr.SshAdd(), Icon: "Add01Icon"},
			{Value: "local", Label: tr.ProjectAddLocalHost(), Icon: "ComputerIcon"},
		}
		for _, host := range s.remote.targets {
			options = append(options, u.SelectOption{Value: host.ID, Label: host.Label, Description: d.sshStatusLabel(d.sshAuth.connections[host.ID].Status), Icon: "ServerStack01Icon"})
		}
		before := s.remote.host
		t.SelectChoiceWithOptions(ctx, &s.remote.host, options, u.SelectChoiceOptions{
			Label:    tr.ProjectAddHost(),
			Disabled: d.projectAdding || s.picking || d.confirmation,
			Inline:   true,
		}).LabelledBy(label)
		if before != s.remote.host {
			r := &s.remote
			if r.host == "add-host" {
				r.host = before
				r.profile.edit(c.SSHTarget{SSHTargetFields: c.SSHTargetFields{Port: 22}})
				d.window.Invalidate()
				return
			}
			d.selectProjectAddHost(s, r.host)
			d.window.Invalidate()
		}
	})
}

func (d *desktop) selectProjectAddHost(s *projectAddState, id string) {
	r := &s.remote
	r.host = id
	r.stopBrowsing()
	r.path, r.url, r.name, r.parent, r.confirmation = "", "", "", "~", ""
	r.signature, r.added = "", nil
	s.step = "source"
	d.failure = ""
	d.query = ""
}

func (d *desktop) submitSSHProject(s *projectAddState, mode string) {
	if d.projectAddBlocked() || d.projectAdd != s || !d.palette {
		return
	}
	r := &s.remote
	host := r.host
	signature := host + "\x00" + s.step + "\x00" + r.path + "\x00" + r.url + "\x00" + r.name + "\x00" + r.parent + "\x00" + mode
	if r.signature != signature {
		r.signature, r.receipt = signature, uuid.NewString()
		r.added = nil
	}
	added := r.added
	kind := "existing"
	var details any = c.ProjectAddInput{Path: trimSSHForm(r.path), Mode: mode}
	switch s.step {
	case "clone":
		kind, details = "clone", c.ProjectCloneInput{OperationID: r.receipt, RemoteURL: trimSSHForm(r.url), ParentPath: trimSSHForm(r.parent)}
	case "create":
		kind, details = "create", c.ProjectCreateInput{Name: trimSSHForm(r.name), ParentPath: trimSSHForm(r.parent)}
	}
	params, _ := json.Marshal(details)
	input := c.RemoteProjectAddInput{ConnectionProfileID: host, OperationID: r.receipt, Source: c.RemoteProjectAddSource{Kind: kind, Input: params}}
	raw, _ := json.Marshal(input)
	if _, err := c.ParseRemoteProjectAddInput(raw); err != nil {
		d.failure = d.tr.ProjectAddRemoteInvalid()
		return
	}
	d.projectAdding, d.failure = true, ""
	current := d.beginProjectNavigation()
	s.operationID, s.phase, s.percent = input.OperationID, "preparing", 0
	release := d.authorizeSSH([]string{host})
	stop := func() {}
	if kind == "clone" && added == nil {
		stop = d.client.Subscribe(func(e c.RuntimeEventEnvelope) {
			progress := e.Event.CloneProgress
			if progress == nil || progress.OperationID != input.OperationID || progress.Host == nil ||
				progress.Host.ConnectionProfileID == nil || *progress.Host.ConnectionProfileID != host {
				return
			}
			mygo.RunOnMain(func() {
				if d.projectAdd == s && d.palette && s.operationID == input.OperationID {
					s.phase, s.percent = progress.Phase, progress.Percent
					d.window.Invalidate()
				}
			})
		})
	}
	d.runCloseWork(func() {
		defer stop()
		ctx := context.Background()
		result := added
		var err error
		if result == nil {
			result, err = d.client.AddRemoteProject(ctx, input)
		}
		var activated *app.ActivatedProjects
		if err == nil && result.Status == "added" {
			added = result
			if result.WorktreeID != nil {
				activated, err = d.owner.SelectWhileCurrent(ctx, *result.WorktreeID, current)
			} else {
				activated, err = d.owner.ActivateProjectWhileCurrent(ctx, result.Project.Project.ID, current)
			}
		}
		activated = d.projectNavigationResult(ctx, current, activated)
		mygo.RunOnMain(func() {
			release()
			var project *c.ProjectWithWorktrees
			if added != nil {
				project = added.Project
			}
			d.finishProjectNavigation(current, activated, project)
			s.operationID = ""
			d.projectAdding = false
			r.added = added
			if err != nil {
				d.failure = d.tr.UserError(err, "userErrors.ssh")
				if added == nil && !app.IsRemoteOperationOutcomeUnknown(err) {
					r.signature = ""
				}
			} else if result.Status != "added" {
				r.confirmation = result.Path
			} else {
				d.palette = false
			}
			d.window.Invalidate()
		})
	})
}

func (r *projectAddSSH) stopBrowsing() {
	r.browseVersion++
	r.browsing, r.reading = false, false
}

func (d *desktop) browseSSHDirectory(s *projectAddState, path string) {
	path = trimSSHForm(path)
	if path == "" {
		path = "~"
	}
	s.remote.browsing, s.remote.listing = true, nil
	d.readSSHDirectory(s, path)
}

func (d *desktop) readSSHDirectory(s *projectAddState, path string) {
	r := &s.remote
	r.browseVersion++
	version, host := r.browseVersion, r.host
	r.reading, r.browsePath = true, path
	d.failure = ""
	release := d.authorizeSSH([]string{host})
	go func() {
		var result c.ProjectDirectoryListing
		err := d.client.Request(context.Background(), "project.host.browse", map[string]string{"connectionProfileId": host, "path": path}, &result)
		mygo.RunOnMain(func() {
			release()
			if d.projectAdd != s || !d.palette || !r.browsing || r.host != host || version != r.browseVersion {
				return
			}
			r.reading = false
			if err != nil {
				r.listing = nil
				d.failure = d.tr.UserError(err, "userErrors.project")
			} else {
				// Hidden folders rarely hold projects, so they follow the others.
				slices.SortStableFunc(result.Entries, func(a, b c.ProjectDirectoryEntry) int {
					return cmp.Compare(hiddenDirectory(a.Name), hiddenDirectory(b.Name))
				})
				r.listing = &result
				r.browsePath = result.Path
				r.browseList.ScrollTo(0, n.Start)
			}
			d.window.Invalidate()
		})
	}()
}

// sshDirectoryPicker browses the directories of the host. It reports whether its
// path field has focus.
func (d *desktop) sshDirectoryPicker(ctx *n.Context, s *projectAddState) (editing bool) {
	r, t, tr := &s.remote, d.theme, d.tr
	var field n.Element
	n.Row(ctx).FillWidth().Gap(8).Children(func() {
		field = t.Input(ctx, &r.browsePath, u.FieldOptions{Label: tr.ProjectAddRemotePath()}).AutoFocus().Grow(1).MinWidth(0)
		editing = field.Focused()
		if (t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddOpenDirectory(), Variant: u.ButtonOutline, Disabled: r.reading}).Clicked() || field.Submitted()) && !r.reading {
			d.readSSHDirectory(s, r.browsePath)
		}
	})
	muted := t.Tokens.Color("muted-foreground")
	// One height for every folder keeps the rows and the buttons in place.
	frame := n.Column(ctx.Key("folders")).FillWidth().Height(248).Radius(u.RadiusLG).Border(1, t.Tokens.Color("border")).Clip()
	message := func(content func()) {
		n.Row(ctx).FillWidth().Grow(1).Padding(16).Gap(8).Justify(n.Center).AlignItems(n.Center).TextColor(muted).Children(content)
	}
	frame.Children(func() {
		listing := r.listing
		if listing == nil {
			message(func() {
				if r.reading {
					t.Spinner(ctx, "").Size(16, 16).AccessHidden(true)
					n.Text(ctx, tr.ProjectAddLoadingDirectories()).Role(n.RoleStatus)
				} else if d.failure != "" {
					t.FieldError(ctx, d.failure).TextAlign(n.Center)
				}
			})
			return
		}
		folder := func(ctx *n.Context, name, path, icon string, color n.Color) {
			if t.Button(ctx.Key(path), u.ButtonOptions{Label: name, Variant: u.ButtonGhost, Disabled: r.reading, Children: func() {
				n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon")).AccessHidden(true)
				n.Text(ctx, name).Grow(1).MinWidth(0).SingleLine().FontWeight(400).TextColor(color)
			}}).FillWidth().PaddingX(8).Justify(n.Start).Clicked() {
				field.Focus() // The row leaves with its folder.
				d.readSSHDirectory(s, path)
			}
		}
		if listing.ParentPath != nil {
			n.Column(ctx).FillWidth().Padding(4, 4, 0, 4).Children(func() {
				folder(ctx, tr.ProjectAddParentDirectory(), *listing.ParentPath, "ArrowUp02Icon", muted)
			})
		}
		if len(listing.Entries) == 0 {
			message(func() { n.Text(ctx, tr.ProjectAddNoSubdirectories()) })
			return
		}
		list := n.List(ctx, &r.browseList, len(listing.Entries)).FillWidth().Grow(1).MinHeight(0).Padding(0, 4, 4, 4).Label(tr.ProjectAddRemotePath())
		u.DialogScrollEdges(list, t.Tokens.Color("popover"))
		list.Rows(func(row n.ListRow) {
			entry := listing.Entries[row.Index]
			color := t.Tokens.Color("foreground")
			if hiddenDirectory(entry.Name) == 1 {
				color = muted
			}
			folder(row.Context, entry.Name, entry.Path, "Folder01Icon", color)
		})
	})
	return editing
}

// hiddenDirectory is 1 for the name of a hidden folder and 0 for any other.
func hiddenDirectory(name string) int {
	if strings.HasPrefix(name, ".") {
		return 1
	}
	return 0
}
