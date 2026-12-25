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
	b.open, b.host, b.listing = true, host, nil
	d.readSSHDirectory(b, path)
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

// sshDirectoryPicker browses the directories of the host. It reports whether its
// path field has focus.
func (d *desktop) sshDirectoryPicker(ctx *n.Context, b *sshFolderBrowser) (editing bool) {
	t, tr := d.theme, d.tr
	var field n.Element
	n.Row(ctx).FillWidth().Gap(8).Children(func() {
		field = t.Input(ctx, &b.path, u.FieldOptions{Label: tr.ProjectAddRemotePath()}).AutoFocus().Grow(1).MinWidth(0)
		editing = field.Focused()
		if (t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddOpenDirectory(), Variant: u.ButtonOutline, Disabled: b.reading}).Clicked() || field.Submitted()) && !b.reading {
			d.readSSHDirectory(b, b.path)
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
				d.readSSHDirectory(b, path)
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
	return editing
}

// hiddenDirectory is 1 for the name of a hidden folder and 0 for any other.
func hiddenDirectory(name string) int {
	if strings.HasPrefix(name, ".") {
		return 1
	}
	return 0
}
