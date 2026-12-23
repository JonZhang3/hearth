package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type projectAddSSH struct {
	choosingMode, browsing, reading bool
	browsePath                      string
	browseVersion                   int
	listing                         *c.ProjectDirectoryListing
	browseList                      n.ListState

	host, path, url, name, parent, confirmation string
	receipt, signature                          string
	added                                       *c.ProjectAddResult
	targets                                     []c.SSHTarget
	mode                                        int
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
	n.Row(ctx).FillWidth().Padding(12).Gap(8).AlignItems(n.Center).BorderWidth(0, 0, 1, 0).BorderColor(t.Tokens.Color("border")).Children(func() {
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
	r.browsing, r.reading = false, false
	r.browseVersion++
	r.path, r.url, r.name, r.parent, r.confirmation = "", "", "", "~/hearth", ""
	r.signature, r.added = "", nil
	r.mode, r.choosingMode = 0, true
	s.step = "source"
	d.failure = ""
	d.query = ""
}

func (d *desktop) projectAddSSHForm(ctx *n.Context, s *projectAddState) {
	r := &s.remote
	t, tr := d.theme, d.tr
	if r.choosingMode {
		t.CommandList(ctx, tr.ProjectAddSources(), 208, 288).Children(func() {
			t.CommandGroup(ctx, tr.ProjectAddSources()).Children(func() {
				for i, option := range []struct{ label, description, icon string }{
					{tr.ProjectAddRemoteOpen(), tr.ProjectAddRemoteOpenDescription(), "FolderOpenIcon"},
					{tr.ProjectAddCloneFromUrl(), tr.ProjectAddRemoteCloneDescription(), "FolderGitTwoIcon"},
					{tr.ProjectAddSourceCreateTitle(), tr.ProjectAddRemoteCreateDescription(), "Add01Icon"},
				} {
					row := t.CommandOption(ctx.Key(option.icon), u.CommandItem{Label: option.label, Content: func() {
						n.Icon(ctx, icons.Get(option.icon, false)).Size(20, 20).AccessHidden(true)
						n.Column(ctx).MinWidth(0).Children(func() {
							n.Text(ctx, option.label)
							n.Text(ctx, option.description).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
						})
					}}, d.projectAdding).Focusable()
					if row.Clicked() || row.Focused() && row.Shortcut(0, n.KeyEnter) {
						r.mode, r.choosingMode = i, false
						d.failure = ""
						d.window.Invalidate()
					}
				}
			})
		})
		return
	}
	n.Column(ctx).FillWidth().Padding(16).Gap(12).Children(func() {
		failure := func() {
			if d.failure != "" {
				t.FieldError(ctx, d.failure)
			}
		}
		field := func(label string, value *string) {
			t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
				title := t.FieldLabel(ctx, label, u.LabelOptions{})
				t.Input(ctx, value, u.FieldOptions{Label: label, Disabled: d.projectAdding}).LabelledBy(title)
			})
		}
		pathField := func(label string, value *string) {
			t.Field(ctx, u.FieldLayoutOptions{}).Children(func() {
				title := t.FieldLabel(ctx, label, u.LabelOptions{})
				n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
					t.Input(ctx, value, u.FieldOptions{Label: label, Disabled: d.projectAdding || r.confirmation != ""}).MaxLength(4096).LabelledBy(title).Grow(1).MinWidth(0)
					if t.Button(ctx, u.ButtonOptions{Label: tr.CommonBrowse(), Variant: u.ButtonOutline, Disabled: d.projectAdding || r.confirmation != ""}).Clicked() {
						path := trimSSHForm(*value)
						if path == "" {
							path = "~"
						}
						r.browsing = true
						d.readSSHDirectory(s, path)
					}
				})
			})
		}
		if r.browsing {
			d.sshDirectoryPicker(ctx, s)
			return
		}
		if t.Button(ctx, u.ButtonOptions{Label: tr.CommonBack(), Variant: u.ButtonGhost, Disabled: d.projectAdding, Children: func() { n.Icon(ctx, icons.Get("ArrowLeft01Icon", false)).Size(16, 16); n.Text(ctx, tr.CommonBack()) }}).AlignSelf(n.Start).Clicked() {
			r.choosingMode = true
			r.confirmation = ""
			d.failure = ""
		}
		action := tr.ProjectAddRemoteOpen()
		switch r.mode {
		case 1:
			action = tr.ProjectAddClone()
			field(tr.ProjectAddGitTitle(), &r.url)
			pathField(tr.ProjectAddRemoteParent(), &r.parent)
		case 2:
			action = tr.ProjectAddCreateProject()
			field(tr.ProjectAddName(), &r.name)
			pathField(tr.ProjectAddRemoteParent(), &r.parent)
		default:
			pathField(tr.ProjectAddRemotePath(), &r.path)
		}
		if d.projectAdding && r.mode == 1 && r.added == nil {
			value := float64(s.percent)
			progress := fmt.Sprintf("%s %d%%", tr.ClonePhaseLabel(s.phase), s.percent)
			n.Text(ctx, progress)
			t.Progress(ctx, &value, progress)
		}
		failure()
		if r.confirmation != "" {
			n.Text(ctx, tr.ProjectAddRemoteFolderConfirmation()).Wrap()
			n.Row(ctx).FillWidth().Justify(n.End).Gap(8).Children(func() {
				if t.Button(ctx, u.ButtonOptions{Label: tr.SshCancel(), Variant: u.ButtonOutline, Disabled: d.projectAdding}).Clicked() {
					r.confirmation, d.failure = "", ""
				}
				if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddOpenAsFolder(), Disabled: d.projectAdding}).Clicked() {
					d.submitSSHProject(s, "folder")
				}
			})
		} else {
			if d.projectAdding {
				action = tr.SshSettingUp()
			}
			invalid := r.mode == 0 && trimSSHForm(r.path) == "" || r.mode != 0 && (trimSSHForm(r.parent) == "" || r.mode == 1 && trimSSHForm(r.url) == "" || r.mode == 2 && trimSSHForm(r.name) == "")
			if t.Button(ctx, u.ButtonOptions{Label: action, Disabled: d.projectAdding || invalid}).FillWidth().Clicked() {
				d.submitSSHProject(s, "detect")
			}
		}
	})
}

func (d *desktop) submitSSHProject(s *projectAddState, mode string) {
	if d.projectAddBlocked() || d.projectAdd != s || !d.palette {
		return
	}
	r := &s.remote
	host := r.host
	signature := host + "\x00" + strconv.Itoa(r.mode) + "\x00" + r.path + "\x00" + r.url + "\x00" + r.name + "\x00" + r.parent + "\x00" + mode
	if r.signature != signature {
		r.signature, r.receipt = signature, uuid.NewString()
		r.added = nil
	}
	added := r.added
	kind := "existing"
	var details any = c.ProjectAddInput{Path: trimSSHForm(r.path), Mode: mode}
	switch r.mode {
	case 1:
		kind, details = "clone", c.ProjectCloneInput{OperationID: r.receipt, RemoteURL: trimSSHForm(r.url), ParentPath: trimSSHForm(r.parent)}
	case 2:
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

func (d *desktop) readSSHDirectory(s *projectAddState, path string) {
	r := &s.remote
	r.browseVersion++
	version, host := r.browseVersion, r.host
	r.reading, r.browsePath, r.listing = true, path, nil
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
				d.failure = d.tr.UserError(err, "userErrors.project")
			} else {
				r.listing = &result
				r.browsePath = result.Path
				r.browseList.ScrollTo(0, n.Start)
			}
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) sshDirectoryPicker(ctx *n.Context, s *projectAddState) {
	r, t, tr := &s.remote, d.theme, d.tr
	n.Row(ctx).FillWidth().Gap(8).Children(func() {
		field := t.Input(ctx, &r.browsePath, u.FieldOptions{Label: tr.ProjectAddRemotePath()}).Grow(1).MinWidth(0)
		if (t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddOpenDirectory(), Disabled: r.reading}).Clicked() || field.Submitted()) && !r.reading {
			d.readSSHDirectory(s, r.browsePath)
		}
	})
	if r.reading {
		n.Text(ctx, tr.ProjectAddLoadingDirectories())
	} else if listing := r.listing; listing != nil {
		parent := 0
		if listing.ParentPath != nil {
			parent = 1
		}
		count := len(listing.Entries) + parent
		n.List(ctx.Key("folders"), &r.browseList, count).FillWidth().Height(min(256, max(128, float32(count)*32))).Rows(func(row n.ListRow) {
			var name, path string
			if parent == 1 && row.Index == 0 {
				name, path = "..", *listing.ParentPath
			} else {
				entry := listing.Entries[row.Index-parent]
				name, path = entry.Name, entry.Path
			}
			if t.Button(row.Context.Key(path), u.ButtonOptions{Label: name, Variant: u.ButtonGhost, Children: func() {
				if name != ".." {
					n.Icon(row.Context, icons.Get("FolderOpenIcon", false)).Size(16, 16)
				}
				n.Text(row.Context, name)
			}}).FillWidth().Justify(n.Start).Clicked() {
				d.readSSHDirectory(s, path)
			}
		})
	}
	if d.failure != "" {
		t.FieldError(ctx, d.failure)
	}
	t.DialogFooter(ctx).Children(func() {
		if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline}).Clicked() {
			r.browseVersion++
			r.browsing, r.reading = false, false
			d.failure = ""
		}
		if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddSelectDirectory(), Disabled: r.reading || r.listing == nil}).Clicked() {
			path := r.listing.Path
			r.browsing = false
			if r.mode == 0 {
				r.path = path
				d.submitSSHProject(s, "detect")
			} else {
				r.parent = path
			}
		}
	})
}
