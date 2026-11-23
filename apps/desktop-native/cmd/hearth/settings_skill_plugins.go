package main

import (
	"context"
	"slices"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// The owner destination exposes the bundled plugin that controls its Skills.
type skillPluginSettingsView struct {
	entries []c.PluginSummary
	loading bool
	err     error
}

func (d *desktop) loadSkillPlugins(id string, enabled bool) {
	s := &d.settings.skillPlugins
	if d.client == nil || s.loading {
		return
	}
	s.loading, s.err = true, nil
	method := "plugins.list"
	params := map[string]any{}
	if id != "" {
		method = "plugins.setEnabled"
		params["pluginId"], params["enabled"] = id, enabled
	}
	go func() {
		var entries []c.PluginSummary
		err := d.client.Request(context.Background(), method, params, &entries)
		mygo.RunOnMain(func() {
			s.loading, s.err = false, err
			if err == nil {
				s.entries = entries
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) settingsSkillPluginsPage(ctx *n.Context) {
	s, t, tr := &d.settings.skillPlugins, d.theme, d.tr
	if s.entries == nil && !s.loading && s.err == nil {
		d.loadSkillPlugins("", false)
	}
	n.Column(ctx).FillWidth().Gap(8).Children(func() {
		n.Text(ctx, tr.SettingsSectionsPlugins()).FontSize(t.UIFontSize * 2).FontWeight(600).Role(n.RoleHeading).Level(1)
		n.Text(ctx, tr.SettingsPluginsDescription()).TextColor(t.Tokens.Color("muted-foreground"))
	})
	if s.err != nil {
		t.FieldError(ctx, tr.UserError(s.err, "userErrors.settings"))
		if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsSkillsRefresh()}).Clicked() {
			d.loadSkillPlugins("", false)
		}
	}
	for _, entry := range s.entries {
		name := entry.Name
		if entry.DisplayName != nil {
			name = *entry.DisplayName
		}
		row := n.Row(ctx.Key(entry.ID)).FillWidth().Padding(14, 20).Gap(12).Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("card")).Label(name)
		if d.settings.reveal == "plugin-"+entry.ID {
			row.Focus().ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollCenter})
			d.settings.reveal = ""
		}
		row.Children(func() {
			n.Column(ctx).Grow(1).MinWidth(0).Gap(4).Children(func() {
				n.Text(ctx, name).Role(n.RoleHeading).Level(2)
				n.Text(ctx, entry.Description).TextColor(t.Tokens.Color("muted-foreground"))
			})
			enabled := entry.Enabled
			if t.Switch(ctx, &enabled, u.SwitchOptions{Label: tr.SettingsPluginsEnabled() + " " + name, Disabled: s.loading}).Changed() {
				d.loadSkillPlugins(entry.ID, enabled)
			}
		})
	}
}

func (d *desktop) revealSkillOwner(id string) {
	s := &d.settings.skillPlugins
	if !slices.ContainsFunc(s.entries, func(p c.PluginSummary) bool { return p.ID == id }) {
		s.entries, s.err = nil, nil
	}
	d.selectSettingsSection("plugins", "plugin-"+id)
}
