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
const pluginResourcesSearch, pluginResourcesHeight = 10, 308

// The rows of the list. All but the first owner keep a distance to the
// repositories above.
const pluginResourceRowHeight, pluginResourceOwnerGap = 28, 8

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
		d.pluginLabelRow(ctx, title, func() {
			switch {
			case resources == nil:
				t.Spinner(ctx, tr.SettingsPluginsRepositoriesLoading()).Size(14, 14).AccessHidden(true)
				n.Text(ctx, tr.SettingsPluginsRepositoriesLoading()).Role(n.RoleStatus).Grow(1).SingleLine().TextColor(muted)
			case resources.Failed:
				n.Text(ctx, tr.SettingsPluginsRepositoriesFailed()).Grow(1).SingleLine().TextColor(muted)
				if d.pluginAccountButton(ctx, tr.SettingsPluginsRetry(), "RefreshIcon", false) {
					d.checkPluginResources()
				}
				return
			default:
				total, all := 0, true
				for _, group := range resources.Groups {
					total += group.Total
					all = all && group.All
				}
				label := d.pluginResourceCount(total, all)
				n.Row(ctx).Grow(1).Basis(0).MinWidth(0).Children(func() {
					header := t.ButtonBase(ctx.Key("header"), false).Row().Gap(6).AlignItems(n.Center).Label(title + ", " + label).Expanded(list.open)
					header.Children(func() {
						n.Text(ctx, label).SingleLine().FontFeatures("tnum")
						icon := "ArrowRight01Icon"
						if list.open {
							icon = "ArrowDown01Icon"
						}
						n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).TextColor(muted).AccessHidden(true)
					})
					if header.Clicked() {
						list.open = !list.open
					}
				})
			}
			if signedIn && d.pluginAccountButton(ctx, tr.SettingsPluginsRepositoriesChoose(), "ArrowUpRight01Icon", false) {
				_ = mygo.Shell.OpenExternal(plugin.ResourcesURL)
			}
		})
		if resources == nil {
			return
		}
		// What unfolds is cut off at its edges, so it leaves room for focus rings.
		n.Column(ctx).Margin(0, -4, 0, -4).Children(func() {
			t.Disclosure(ctx, &list.disclosure, list.open, func() {
				// The list stands below the count.
				n.Column(ctx).FillWidth().Gap(12).Padding(pluginRowGap, 4, 4, pluginLabelWidth+16+4).Children(func() {
					d.pluginResourceGroups(ctx, list, resources.Groups)
				})
			})
		})
	})
}

// pluginResourceCount tells how many repositories there are, and whether new
// ones are included as well.
func (d *desktop) pluginResourceCount(count int, all bool) string {
	if all {
		return d.tr.SettingsPluginsRepositoriesAll(count)
	}
	return d.tr.SettingsPluginsRepositoriesCount(count)
}

// pluginResourceGroups lists the repositories by owner.
func (d *desktop) pluginResourceGroups(ctx *n.Context, list *pluginResourceList, groups []c.ServiceResourceGroup) {
	t, tr := d.theme, d.tr
	items := 0
	for _, group := range groups {
		items += len(group.Items)
	}
	query := ""
	if items > pluginResourcesSearch {
		label := tr.SettingsPluginsRepositoriesSearch()
		t.InputGroup(ctx.Key("search"), u.InputGroupOptions{Label: label}, func(g *u.InputGroupContent) {
			g.Addon(u.InlineStart, func() { n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16).AccessHidden(true) }).PaddingStart(12)
			if g.Input(&list.query, u.FieldOptions{Label: label, Placeholder: label}).Changed() {
				list.scroll.ScrollTo(0, n.Start)
			}
		})
		query = normalizeSearch(list.query)
	}
	// A row is an owner, one of their repositories, or how many were not read.
	type row struct {
		key     string
		height  float32
		content func(ctx *n.Context)
	}
	var rows []row
	height := float32(0)
	add := func(key string, rowHeight float32, content func(ctx *n.Context)) {
		rows = append(rows, row{key, rowHeight, content})
		height += rowHeight
	}
	for _, group := range groups {
		found := group.Items
		if query != "" {
			found = slices.DeleteFunc(slices.Clone(found), func(item c.ServiceResource) bool {
				return !strings.Contains(normalizeSearch(group.Owner+"/"+item.Name), query)
			})
			if len(found) == 0 {
				continue
			}
		}
		ownerHeight := float32(pluginResourceRowHeight)
		if len(rows) > 0 {
			ownerHeight += pluginResourceOwnerGap
		}
		add(group.Owner, ownerHeight, func(ctx *n.Context) { d.pluginResourceOwner(ctx, group) })
		for _, item := range found {
			add(group.Owner+"/"+item.Name, pluginResourceRowHeight, func(ctx *n.Context) { d.pluginResource(ctx, item) })
		}
		if left := group.Total - len(group.Items); left > 0 && query == "" {
			add(group.Owner+"/", pluginResourceRowHeight, func(ctx *n.Context) {
				n.Text(ctx, tr.SettingsPluginsRepositoriesUnlisted(left)).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
			})
		}
	}
	if len(rows) == 0 {
		n.Text(ctx, tr.SettingsPluginsRepositoriesNoResults()).TextColor(t.Tokens.Color("muted-foreground"))
		return
	}
	view := n.List(ctx.Key("list"), &list.scroll, len(rows)).FillWidth().Height(min(height, pluginResourcesHeight)).Role(n.RoleList).Label(tr.SettingsPluginsRepositoriesTitle()).
		ItemKey(func(i int) any { return rows[i].key }).
		Rows(func(r n.ListRow) {
			n.Row(ctx).FillWidth().MinWidth(0).Height(rows[r.Index].height).Gap(6).AlignItems(n.End).Children(func() { rows[r.Index].content(ctx) })
		})
	u.DialogScrollEdges(view, t.Tokens.Color("sunken"))
}

// pluginResourceOwner is the line above the repositories of a user or an
// organization.
func (d *desktop) pluginResourceOwner(ctx *n.Context, group c.ServiceResourceGroup) {
	n.Row(ctx).FillWidth().MinWidth(0).Height(pluginResourceRowHeight).Gap(8).AlignItems(n.Center).TextColor(d.theme.Tokens.Color("muted-foreground")).Children(func() {
		n.Text(ctx, group.Owner).MinWidth(0).SingleLine().Role(n.RoleHeading).Level(3)
		status := d.pluginResourceCount(group.Total, group.All)
		if group.Suspended {
			status = d.tr.SettingsPluginsRepositoriesSuspended()
		}
		n.Text(ctx, "·").AccessHidden(true)
		n.Text(ctx, status).Shrink(0).SingleLine().FontFeatures("tnum")
	})
}

// pluginResource is one repository. It opens its page.
func (d *desktop) pluginResource(ctx *n.Context, item c.ServiceResource) {
	t := d.theme
	n.Row(ctx).FillWidth().MinWidth(0).Height(pluginResourceRowHeight).Gap(6).AlignItems(n.Center).Children(func() {
		if item.URL == "" {
			n.Text(ctx, item.Name).MinWidth(0).SingleLine()
		} else {
			link := t.ButtonBase(ctx.Key("open"), false).MinWidth(0).Label(item.Name).Role(n.RoleLink)
			hovered := link.Hovered()
			link.Children(func() {
				text := n.Text(ctx, item.Name).MinWidth(0).SingleLine()
				if hovered {
					text.Underline().UnderlineOffset(4)
				}
			})
			if link.Clicked() {
				_ = mygo.Shell.OpenExternal(item.URL)
			}
		}
		if item.Private {
			label := d.tr.SettingsPluginsRepositoriesPrivate()
			lock := n.Icon(ctx, icons.Get("SquareLock01Icon", false)).Size(14, 14).Shrink(0).TextColor(t.Tokens.Color("muted-foreground")).Label(label)
			t.Tooltip(ctx, lock, label)
		}
	})
}
