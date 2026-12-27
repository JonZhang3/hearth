package main

import (
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// With more repositories than pluginResourcesSearch the user can search them.
// Their list scrolls once it is higher than pluginResourcesHeight, so that the
// rest of the page stays close.
const pluginResourcesSearch, pluginResourcesHeight = 10, 340

// pluginResourceRowHeight is the height of every row, with the line above it.
// The rows keep pluginResourceGutter free on both sides, for the background of
// the one below the pointer and for the scrollbar.
const pluginResourceRowHeight, pluginResourceGutter = 38, 14

// pluginResourceList is the folded or open list of one account.
type pluginResourceList struct {
	open       bool
	query      string
	disclosure u.DisclosureState
	scroll     n.ListState
}

// pluginResources shows which repositories an account can reach. The user
// changes that on the service's page.
func (d *desktop) pluginResources(ctx *n.Context, plugin c.ServicePlugin, account c.ServicePluginAccount) {
	s, t, tr := &d.settings.plugins, d.theme, d.tr
	resources := account.Resources
	signedIn := account.State == c.ServicePluginConnected || account.State == c.ServicePluginLimited
	// Without a choice the account itself shows what to do.
	if plugin.ResourcesURL == "" || !signedIn && (resources == nil || len(resources.Groups) == 0) {
		return
	}
	list := s.resources[account.ID]
	if list == nil {
		list = &pluginResourceList{}
		if s.resources == nil {
			s.resources = map[string]*pluginResourceList{}
		}
		s.resources[account.ID] = list
	}
	muted := t.Tokens.Color("muted-foreground")
	n.Column(ctx.Key("resources")).FillWidth().Children(func() {
		title := tr.SettingsPluginsRepositoriesTitle()
		choose := func() {
			if signedIn && d.pluginAccountButton(ctx, tr.SettingsPluginsRepositoriesChoose(), "ArrowUpRight01Icon", false) {
				_ = mygo.Shell.OpenExternal(plugin.ResourcesURL)
			}
		}
		if resources == nil {
			d.pluginAccountRow(ctx, title, func() {
				t.Spinner(ctx, tr.SettingsPluginsRepositoriesLoading()).Size(14, 14).AccessHidden(true)
				n.Text(ctx, tr.SettingsPluginsRepositoriesLoading()).Role(n.RoleStatus).Grow(1).SingleLine().TextColor(muted)
				choose()
			})
			return
		}
		if resources.Failed {
			d.pluginAccountRow(ctx, title, func() {
				n.Text(ctx, tr.SettingsPluginsRepositoriesFailed()).Grow(1).SingleLine().TextColor(muted)
				if d.pluginAccountButton(ctx, tr.SettingsPluginsRetry(), "RefreshIcon", false) {
					d.checkPluginResources()
				}
			})
			return
		}
		n.Row(ctx.Key(title)).FillWidth().MinWidth(0).Gap(16).AlignItems(n.Center).Children(func() {
			total, all := 0, true
			for _, group := range resources.Groups {
				total += group.Total
				all = all && group.All
			}
			label := d.pluginResourceCount(total, all)
			header := t.ButtonBase(ctx.Key("header"), false).Row().Grow(1).Basis(0).MinWidth(0).AlignItems(n.Center).Justify(n.Start).Label(title + ", " + label).Expanded(list.open)
			header.Children(func() {
				icon := "ArrowRight01Icon"
				if list.open {
					icon = "ArrowDown01Icon"
				}
				n.Row(ctx).Width(pluginIndent).Shrink(0).Children(func() {
					n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).TextColor(muted).AccessHidden(true)
				})
				n.Text(ctx, title).Width(pluginLabelWidth - pluginIndent + 16).Shrink(0).SingleLine().TextColor(muted)
				n.Text(ctx, label).MinWidth(0).SingleLine().FontFeatures("tnum")
			})
			if header.Clicked() {
				list.open = !list.open
			}
			if list.open && resourceItems(resources.Groups) > pluginResourcesSearch {
				d.pluginResourceSearch(ctx, list)
			}
			choose()
		})
		// What unfolds is cut off at its edges, so it leaves room for focus rings
		// and the scrollbar.
		n.Column(ctx).Margin(0, -pluginResourceGutter, 0, -pluginResourceGutter).Children(func() {
			t.Disclosure(ctx, &list.disclosure, list.open, func() {
				n.Column(ctx).FillWidth().Padding(pluginRowGap, 0, 0, 0).Children(func() {
					d.pluginResourceGroups(ctx, list, account.Name, resources.Groups)
				})
			})
		})
	})
}

// resourceItems counts the repositories that have a name to show.
func resourceItems(groups []c.ServiceResourceGroup) int {
	count := 0
	for _, group := range groups {
		count += len(group.Items)
	}
	return count
}

// pluginResourceSearch is the field that narrows the list down.
func (d *desktop) pluginResourceSearch(ctx *n.Context, list *pluginResourceList) {
	label := d.tr.SettingsPluginsRepositoriesSearch()
	d.theme.InputGroup(ctx.Key("search"), u.InputGroupOptions{Label: label}, func(g *u.InputGroupContent) {
		g.Addon(u.InlineStart, func() { n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16).AccessHidden(true) }).PaddingStart(10)
		if g.Input(&list.query, u.FieldOptions{Label: label, Placeholder: label}).Changed() {
			list.scroll.ScrollTo(0, n.Start)
		}
	}).Width(200).Shrink(1).MarginY(-2) // The row keeps the height of its button.
}

// pluginResourceCount tells how many repositories there are, and whether new
// ones are included as well.
func (d *desktop) pluginResourceCount(count int, all bool) string {
	if all {
		return d.tr.SettingsPluginsRepositoriesAll(count)
	}
	return d.tr.SettingsPluginsRepositoriesCount(count)
}

// pluginResourceGroups lists the repositories that the account with that name can
// reach, by owner.
func (d *desktop) pluginResourceGroups(ctx *n.Context, list *pluginResourceList, account string, groups []c.ServiceResourceGroup) {
	t, tr := d.theme, d.tr
	query := ""
	if resourceItems(groups) > pluginResourcesSearch {
		query = normalizeSearch(list.query)
	}
	// A row is an owner, one of their repositories, or how many were not read.
	type row struct {
		key     string
		level   int  // How many times it is indented.
		owner   bool // Stays at the top while its repositories scroll.
		content func(ctx *n.Context)
	}
	var rows []row
	for _, group := range groups {
		level := 1 // The first one stands below the title of the list.
		found := group.Items
		if query != "" {
			found = slices.DeleteFunc(slices.Clone(found), func(item c.ServiceResource) bool {
				return !strings.Contains(normalizeSearch(group.Owner+"/"+item.Name+" "+item.Description), query)
			})
			if len(found) == 0 {
				continue
			}
		}
		// A single owner has nothing to add to the line above the list, unless it is
		// another one than the account.
		if len(groups) > 1 || group.Owner != account || group.Suspended {
			rows = append(rows, row{group.Owner, level, true, func(ctx *n.Context) { d.pluginResourceOwner(ctx, group) }})
			level++
		}
		for _, item := range found {
			rows = append(rows, row{group.Owner + "/" + item.Name, level, false, func(ctx *n.Context) { d.pluginResource(ctx, item) }})
		}
		if left := group.Total - len(group.Items); left > 0 && query == "" {
			rows = append(rows, row{group.Owner + "/", level, false, func(ctx *n.Context) {
				n.Text(ctx, tr.SettingsPluginsRepositoriesUnlisted(left)).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
			}})
		}
	}
	if len(rows) == 0 {
		n.Column(ctx).Padding(0, pluginResourceGutter, 0, pluginResourceGutter+pluginIndent).Gap(pluginRowGap).Children(func() {
			t.Separator(ctx, false, true)
			n.Text(ctx, tr.SettingsPluginsRepositoriesNoResults()).TextColor(t.Tokens.Color("muted-foreground"))
		})
		return
	}
	background := t.Tokens.Color("sunken")
	list.scroll.Header = func(i int) bool { return rows[i].owner }
	view := n.List(ctx.Key("list"), &list.scroll, len(rows)).FillWidth().Height(min(float32(len(rows)*pluginResourceRowHeight), pluginResourcesHeight)).Role(n.RoleList).Label(tr.SettingsPluginsRepositoriesTitle()).
		ItemKey(func(i int) any { return rows[i].key }).
		Rows(func(r n.ListRow) {
			row := rows[r.Index]
			line := n.Column(ctx).FillWidth().Height(pluginResourceRowHeight).Padding(0, pluginResourceGutter, 0, pluginResourceGutter+float32(row.level)*pluginIndent)
			if row.owner {
				line.Background(background)
			}
			line.Children(func() {
				// An owner brings the line below it along.
				if r.Index == 0 || !rows[r.Index-1].owner {
					t.Separator(ctx.Key("above"), false, true)
				}
				n.Row(ctx).FillWidth().MinWidth(0).Grow(1).AlignItems(n.Center).Children(func() { row.content(ctx) })
				if row.owner && r.Index < len(rows)-1 {
					t.Separator(ctx.Key("below"), false, true)
				}
			})
		})
	if rows[0].owner {
		u.ScrollEndEdge(view, background)
	} else {
		u.DialogScrollEdges(view, background)
	}
}

// pluginResourceOwner is the line above the repositories of a user or an
// organization.
func (d *desktop) pluginResourceOwner(ctx *n.Context, group c.ServiceResourceGroup) {
	muted := d.theme.Tokens.Color("muted-foreground")
	n.Text(ctx, group.Owner).MinWidth(0).SingleLine().FontWeight(500).Role(n.RoleHeading).Level(3)
	status := d.pluginResourceCount(group.Total, group.All)
	if group.Suspended {
		status = d.tr.SettingsPluginsRepositoriesSuspended()
	}
	n.Row(ctx).Grow(1)
	n.Text(ctx, status).Shrink(0).SingleLine().FontFeatures("tnum").TextColor(muted)
}

// pluginResource is one repository. It opens its page.
func (d *desktop) pluginResource(ctx *n.Context, item c.ServiceResource) {
	t, tr := d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	label := item.Name
	if item.Private {
		label += ", " + tr.SettingsPluginsRepositoriesPrivate()
	}
	row := t.ButtonBase(ctx.Key("open"), item.URL == "").DimDisabled(false).Row().Justify(n.Start).Label(label).Role(n.RoleLink)
	row.Grow(1).Basis(0).MinWidth(0).Margin(3, -8).Padding(4, 8).Radius(u.RadiusLG).Gap(12).AlignItems(n.Center)
	hovered := row.Hovered() && item.URL != ""
	if hovered {
		row.Background(t.Tokens.Color("state-hover"))
	}
	row.Children(func() {
		n.Icon(ctx, icons.Get("Book02Icon", false)).Size(16, 16).Shrink(0).TextColor(muted).AccessHidden(true)
		n.Row(ctx).Width(pluginSkillNameWidth).Shrink(0).Gap(4).AlignItems(n.Center).Children(func() {
			name := n.Text(ctx, item.Name).MinWidth(0).SingleLine()
			t.TooltipIfTruncated(ctx, name, name, item.Name)
			if hovered {
				n.Icon(ctx, icons.Get("ArrowUpRight01Icon", false)).Size(16, 16).Shrink(0).TextColor(muted).AccessHidden(true)
			}
		})
		about := n.Text(ctx, item.Description).Grow(1).Basis(0).MinWidth(0).SingleLine().TextColor(muted)
		t.TooltipIfTruncated(ctx, about, about, item.Description)
		if item.Private {
			n.Text(ctx, tr.SettingsPluginsRepositoriesPrivate()).Shrink(0).SingleLine().TextColor(muted)
		}
	})
	if row.Clicked() {
		_ = mygo.Shell.OpenExternal(item.URL)
	}
}
