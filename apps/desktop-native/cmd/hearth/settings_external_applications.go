package main

import (
	"encoding/base64"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/platform"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type externalApplicationState struct {
	initialized, loading, failed bool
	items                        []c.AvailableExternalApplication
	icons                        map[string]*n.Bitmap
}

func (d *desktop) loadExternalApplications() {
	d.external.initialized = true
	if d.external.loading {
		return
	}
	d.external.loading = true
	go func() {
		installed, err := platform.ListExternalApplications()
		items := make([]c.AvailableExternalApplication, 0, len(installed))
		icons := map[string][]byte{}
		if err == nil {
			for _, item := range installed {
				bytes, readErr := mygo.Shell.FileIcon(item.IconPath, 64)
				if readErr == nil && len(bytes) > 0 {
					url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(bytes)
					if len(url) <= 131072 {
						item.IconDataURL = &url
						icons[item.ID] = bytes
					}
				}
				items = append(items, item.AvailableExternalApplication)
			}
		}
		mygo.RunOnMain(func() {
			d.external.loading = false
			d.external.failed = err != nil
			if err == nil {
				d.external.items = items
				d.external.icons = map[string]*n.Bitmap{}
				for id, bytes := range icons {
					if bitmap, err := n.DecodeBitmap(bytes); err == nil {
						d.external.icons[id] = bitmap
					}
				}
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}
func (d *desktop) externalApplicationRow() settingRow {
	tr := d.tr
	row := settingRow{id: "general-default-open-application", section: "general", label: tr.SettingsDefaultOpenApplicationTitle(), description: tr.SettingsDefaultOpenApplicationDescription(), keywords: []string{"external", "application", "default", "open"}}
	if d.external.failed {
		row.description = ""
		row.error = tr.SettingsDefaultOpenApplicationError()
	}
	for _, item := range d.external.items {
		row.keywords = append(row.keywords, item.Label)
	}
	row.control = func(ctx *n.Context) {
		value := app.ResolveDefaultExternalApplication(d.preferences.Current.DefaultExternalApplicationID, d.external.items)
		before := value
		options := make([]u.SelectOption, 0, len(d.external.items))
		render := func(application c.AvailableExternalApplication) {
			if icon := d.external.icons[application.ID]; icon != nil {
				n.Image(ctx, icon).Size(16, 16).Radius(3).Shrink(0)
			} else {
				n.Box(ctx).Size(16, 16).Shrink(0)
			}
			n.Text(ctx, application.Label).Grow(1).MinWidth(0).SingleLine()
		}
		for _, item := range d.external.items {
			options = append(options, u.SelectOption{Value: item.ID, Label: item.Label, Render: func(_ *n.Context, _ n.Element) { render(item) }})
		}
		placeholder := tr.SettingsDefaultOpenApplicationEmpty()
		if d.external.loading {
			placeholder = tr.SettingsDefaultOpenApplicationLoading()
		}
		n.Box(ctx).Width(224).MaxWidthPercent(100).Children(func() {
			d.theme.SelectChoiceWithOptions(ctx, &value, options, u.SelectChoiceOptions{Label: tr.SettingsDefaultOpenApplicationLabel(), Placeholder: placeholder, Disabled: d.external.loading || len(options) == 0, PanelWidth: 224, MatchTriggerWidth: true, RenderValue: func(_ *n.Context, text string) {
				for _, item := range d.external.items {
					if item.ID == value {
						render(item)
						return
					}
				}
				n.Text(ctx, text).MinWidth(0).SingleLine()
			}})
		})
		if value != before {
			selected := value
			d.preferences.Update(func(p *app.Preferences) { p.DefaultExternalApplicationID = &selected })
		}
	}
	return row
}
