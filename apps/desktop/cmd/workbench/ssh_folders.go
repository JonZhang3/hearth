package main

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// sshFolderBrowser is one form's look through the folders of an SSH host.
type sshFolderBrowser struct {
	open, reading bool
	host, path    string
	failure       i18n.UserMessage
	version       int
	listing       *c.ProjectDirectoryListing
	list          n.ListState
	// projects are those that a paired computer has itself. They are shown until
	// another folder is opened.
	projects []c.HostProject
}

func (b *sshFolderBrowser) stop() {
	b.version++
	b.open, b.reading, b.failure = false, false, i18n.UserMessage{}
}

// selected reports whether the folder in the path field is the one listed.
func (b *sshFolderBrowser) selected() bool {
	return !b.reading && b.listing != nil && b.path == b.listing.Path
}

func (d *desktop) browseSSHDirectory(b *sshFolderBrowser, host, path string) {
	path = trimSSHForm(path)
	if path == "" {
		path = "~"
	}
	b.open, b.host, b.listing, b.projects = true, host, nil, nil
	d.readSSHDirectory(b, path)
	if d.sshAuth.targets[host].Computer == nil {
		return
	}
	version := b.version
	go func() {
		projects, err := d.client.HostProjects(context.Background(), host)
		mygo.RunOnMain(func() {
			// Its folders tell if it cannot be reached.
			if err == nil && b.open && version == b.version {
				b.projects = projects
				d.window.Invalidate()
			}
		})
	}()
}

func (d *desktop) readSSHDirectory(b *sshFolderBrowser, path string) {
	b.version++
	version, host := b.version, b.host
	b.reading, b.path, b.failure = true, path, i18n.UserMessage{}
	release := d.authorizeSSH([]string{host})
	go func() {
		var result c.ProjectDirectoryListing
		err := d.client.Request(context.Background(), "project.host.browse", map[string]string{"connectionProfileId": host, "path": path}, &result)
		mygo.RunOnMain(func() {
			release()
			if !b.open || version != b.version {
				return
			}
			b.reading = false
			if err != nil {
				b.listing = nil
				b.failure = d.tr.ExplainError(err, "userErrors.project")
			} else {
				// Hidden folders rarely hold projects, so they follow the others.
				slices.SortStableFunc(result.Entries, func(a, b c.ProjectDirectoryEntry) int {
					return cmp.Compare(hiddenDirectory(a.Name), hiddenDirectory(b.Name))
				})
				b.listing = &result
				b.path = result.Path
				b.list.ScrollTo(0, n.Start)
			}
			d.window.Invalidate()
		})
	}()
}

// openSSHDirectory lists another folder than the first one.
func (d *desktop) openSSHDirectory(b *sshFolderBrowser, path string) {
	b.projects = nil
	d.readSSHDirectory(b, path)
}

// sshDirectoryPicker browses the directories of the host. It returns the folder
// of a Project that was clicked.
func (d *desktop) sshDirectoryPicker(ctx *n.Context, b *sshFolderBrowser) (chosen string) {
	t, tr := d.theme, d.tr
	var field n.Element
	n.Row(ctx).FillWidth().Gap(8).Children(func() {
		field = t.Input(ctx, &b.path, u.FieldOptions{Label: tr.ProjectAddRemotePath()}).AutoFocus().Grow(1).MinWidth(0)
		if (t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddOpenDirectory(), Variant: u.ButtonOutline, Disabled: b.reading}).Clicked() || field.Submitted()) && !b.reading {
			d.openSSHDirectory(b, b.path)
		}
	})
	muted := t.Tokens.Color("muted-foreground")
	// One height for every folder keeps the rows and the buttons in place.
	frame := n.Column(ctx.Key("folders")).FillWidth().Height(248).Radius(u.RadiusLG).Border(1, t.Tokens.Color("border")).Clip()
	message := func(content func()) {
		n.Row(ctx).FillWidth().Grow(1).Padding(16).Gap(8).Justify(n.Center).AlignItems(n.Center).TextColor(muted).Children(content)
	}
	frame.Children(func() {
		listing := b.listing
		if listing == nil {
			message(func() {
				if b.reading {
					t.Spinner(ctx, "").Size(16, 16).AccessHidden(true)
					n.Text(ctx, tr.ProjectAddLoadingDirectories()).Role(n.RoleStatus)
				} else if b.failure.Text != "" {
					d.failureNotice(ctx, "", b.failure)
				}
			})
			return
		}
		folder := func(ctx *n.Context, name, path, icon string, color n.Color) {
			if t.Button(ctx.Key(path), u.ButtonOptions{Label: name, Variant: u.ButtonGhost, Disabled: b.reading, Children: func() {
				n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon")).AccessHidden(true)
				n.Text(ctx, name).Grow(1).MinWidth(0).SingleLine().FontWeight(400).TextColor(color)
			}}).FillWidth().PaddingX(8).Justify(n.Start).Clicked() {
				field.Focus() // The row leaves with its folder.
				d.openSSHDirectory(b, path)
			}
		}
		if len(b.projects) > 0 {
			chosen = d.hostProjectList(ctx, b, folder)
			return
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
		list := n.List(ctx, &b.list, len(listing.Entries)).FillWidth().Grow(1).MinHeight(0).Padding(0, 4, 4, 4).Label(tr.ProjectAddRemotePath())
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
	return chosen
}

// hostProjectList shows the Projects of a computer above its folders, which
// folder draws. It returns the folder of the Project that was clicked.
func (d *desktop) hostProjectList(ctx *n.Context, b *sshFolderBrowser, folder func(ctx *n.Context, name, path, icon string, color n.Color)) (chosen string) {
	t, tr := d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	heading := func(ctx *n.Context, text string) {
		n.Text(ctx, text).FillWidth().SingleLine().Padding(6, 8, 2, 8).FontSize(t.CaptionFontSize()).TextColor(muted)
	}
	// The rows are the Projects and the folders, each below its heading, and the
	// way up before the folders.
	projects, entries := len(b.projects), b.listing.Entries
	folders := projects + 1
	up := 0
	if b.listing.ParentPath != nil {
		up = 1
	}
	list := n.List(ctx, &b.list, folders+1+up+len(entries)).FillWidth().Grow(1).MinHeight(0).Padding(0, 4, 4, 4).Label(tr.ProjectAddRemotePath())
	u.DialogScrollEdges(list, t.Tokens.Color("popover"))
	list.Rows(func(row n.ListRow) {
		switch at := row.Index; {
		case at == 0:
			heading(row.Context, tr.RemoteControlProjectsOn(d.sshAuth.targets[b.host].Label))
		case at <= projects:
			project := b.projects[at-1]
			if t.Button(row.Context.Key("project:"+project.Path), u.ButtonOptions{Label: project.Name, Variant: u.ButtonGhost, Children: func() {
				n.Icon(row.Context, icons.Get("FolderGitTwoIcon", false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon")).AccessHidden(true)
				n.Text(row.Context, project.Name).Grow(1).MinWidth(0).SingleLine().FontWeight(400)
				n.Text(row.Context, project.Path).MaxWidthPercent(60).SingleLine().FontWeight(400).FontSize(t.CaptionFontSize()).TextColor(muted)
			}}).FillWidth().PaddingX(8).Justify(n.Start).Clicked() {
				chosen = project.Path
			}
		case at == folders:
			heading(row.Context, tr.RemoteControlFolders())
		case at == folders+up:
			folder(row.Context, tr.ProjectAddParentDirectory(), *b.listing.ParentPath, "ArrowUp02Icon", muted)
		default:
			entry := entries[at-folders-1-up]
			color := t.Tokens.Color("foreground")
			if hiddenDirectory(entry.Name) == 1 {
				color = muted
			}
			folder(row.Context, entry.Name, entry.Path, "Folder01Icon", color)
		}
	})
	return chosen
}

// hiddenDirectory is 1 for the name of a hidden folder and 0 for any other.
func hiddenDirectory(name string) int {
	if strings.HasPrefix(name, ".") {
		return 1
	}
	return 0
}
