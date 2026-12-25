package main

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type sidebarProviderUpdatesState struct {
	entries        []c.ProviderSettingsEntry
	loading, dirty bool
	err            error
	expanded       bool
	busy           map[string]bool
	updating       bool
}

func (d *desktop) mountSidebarProviderUpdates() func() {
	ctx, cancel := context.WithCancel(context.Background())
	off := d.client.Subscribe(func(envelope c.RuntimeEventEnvelope) {
		event := envelope.Event.ProviderChanged
		if event == nil || event.Host != nil && event.Host.Kind != "local" {
			return
		}
		mygo.RunOnMain(func() {
			if ctx.Err() != nil {
				return
			}
			d.loadSidebarProviderUpdates(ctx)
		})
	})
	d.loadSidebarProviderUpdates(ctx)
	return func() { cancel(); off() }
}

func (d *desktop) loadSidebarProviderUpdates(ctx context.Context) {
	s := &d.sidebarProviders
	if s.loading {
		s.dirty = true
		return
	}
	s.loading, s.dirty = true, false
	go func() {
		entries, err := d.client.ListProviders(ctx)
		mygo.RunOnMain(func() {
			if ctx.Err() != nil {
				return
			}
			s.loading, s.err = false, err
			if err == nil {
				s.entries = entries
			}
			if s.dirty {
				d.loadSidebarProviderUpdates(ctx)
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

func providerUpdateMethod(entry c.ProviderSettingsEntry) *c.ProviderMaintenanceMethod {
	return preferredProviderMaintenanceMethod(entry, "update")
}

func preferredProviderMaintenanceMethod(entry c.ProviderSettingsEntry, action string) *c.ProviderMaintenanceMethod {
	var manual *c.ProviderMaintenanceMethod
	for _, method := range entry.Maintenance.Methods {
		if !slices.Contains(method.Actions, action) {
			continue
		}
		if method.Direct {
			return &method
		}
		if manual == nil {
			manual = &method
		}
	}
	return manual
}

func (d *desktop) providerUpdatesNotice(ctx *n.Context) {
	s, t, tr := &d.sidebarProviders, d.theme, d.tr
	var available []c.ProviderSettingsEntry
	var direct []c.ProviderSettingsEntry
	for _, entry := range s.entries {
		if entry.Config.Enabled && entry.Snapshot != nil && entry.Snapshot.Installed &&
			(entry.Maintenance.UpdateAvailable || s.busy[entry.Config.InstanceID]) {
			available = append(available, entry)
			if method := providerUpdateMethod(entry); method != nil && method.Direct {
				direct = append(direct, entry)
			}
		}
	}
	if len(available) == 0 {
		return
	}
	surface := t.Tokens.Color("update-accent")
	n.Column(ctx.Key("provider-updates")).FillWidth().Radius(u.RadiusXL).Background(surface).TextColor(t.Tokens.Color("update-accent-foreground")).Children(func() {
		header := d.providerUpdateButton(ctx.Key("disclosure"), u.ButtonOptions{Label: tr.ProviderUpdatesTitle(), Children: func() {
			n.Icon(ctx, icons.Get("UploadCircle01Icon", false)).Size(16, 16).AccessHidden(true)
			n.Text(ctx, tr.ProviderUpdatesTitle()).Grow(1).MinWidth(0).SingleLine()
			n.Row(ctx).Gap(-4).AlignItems(n.Center).Shrink(0).AccessHidden(true).Children(func() {
				shown := map[string]bool{}
				for _, entry := range available {
					if !shown[entry.Config.Kind] {
						shown[entry.Config.Kind] = true
						mark := ctx.Key(entry.Config.Kind)
						n.Box(mark).Size(16, 16).Shrink(0).Draw(func(p *n.Painter, bounds n.Rect) {
							p.FillPath(new(n.Path).Circle(bounds.X+bounds.W/2, bounds.Y+bounds.H/2, 10), surface)
						}).Children(func() {
							assets.ProviderLogo(mark, entry.Config.Kind, t.Tokens.Dark).Size(16, 16)
						})
					}
				}
			})
			chevron := n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(16, 16).AccessHidden(true)
			angle := float32(0)
			if s.expanded {
				angle = 180
			}
			if !ctx.Preferences().ReduceMotion {
				angle = chevron.AnimateTo("provider-disclosure", angle, t.Tokens.Animation("motion-slow", "easing-standard"))
			}
			chevron.Rotate(angle)
		}}).Expanded(s.expanded).FillWidth().Height(40).Radius(u.RadiusXL).FontWeight(400).Padding(8, 10).Gap(8).Justify(n.Start)
		if header.Clicked() {
			s.expanded = !s.expanded
		}
		if s.expanded {
			n.Row(ctx).FillWidth().Padding(0, 10, 4, 10).Gap(8).AlignItems(n.Center).Children(func() {
				n.Text(ctx, tr.ProviderUpdatesAvailable(len(available))).Grow(1).MinWidth(0).Wrap().FixedLineHeight(t.UIFontSize * 1.5).TextColor(t.Tokens.Color("update-accent-muted"))
				if d.providerUpdateButton(ctx.Key("update-all"), u.ButtonOptions{Label: tr.ProviderUpdatesUpdateAll(), Size: "sm", Disabled: len(direct) == 0 || s.updating, InlineStart: s.updating, Children: func() {
					if s.updating {
						t.Spinner(ctx, tr.ProviderUpdatesUpdateAll()).Size(14, 14).AccessHidden(true)
					}
					n.Text(ctx, tr.ProviderUpdatesUpdateAll())
				}}).Shrink(0).Clicked() {
					d.runProviderMaintenance(direct, "update", "", true)
				}
			})
			_, height := ctx.Size()
			n.Scroll(ctx).FillWidth().MaxHeight(min(height*.4, 240)).Children(func() {
				n.Column(ctx).FillWidth().Gap(2).Padding(0, 6, 6, 6).Children(func() {
					for _, entry := range available {
						d.providerUpdateRow(ctx.Key(entry.Config.InstanceID), entry)
					}
				})
			})
		}
	})
}

// The notice supplies its own ghost colors so disclosure state does not paint
// a separate selected surface over the notice.
func (d *desktop) providerUpdateButton(ctx *n.Context, options u.ButtonOptions) n.Element {
	t := d.theme
	options.Variant = u.ButtonGhost
	button := t.Button(ctx, options)
	foreground := t.Tokens.Color("update-accent-foreground")
	fill := n.Transparent
	if button.Hovered() && !options.Disabled {
		fill = t.Tokens.Color("update-accent").MixOklab(foreground, .08)
	}
	if !ctx.Preferences().ReduceMotion {
		fill = button.AnimateColor("notice-hover", fill, t.Tokens.Animation("motion-base", "easing-standard"))
	}
	return button.Background(fill).TextColor(foreground)
}

func (d *desktop) providerUpdateRow(ctx *n.Context, entry c.ProviderSettingsEntry) {
	s, t, tr := &d.sidebarProviders, d.theme, d.tr
	method := providerUpdateMethod(entry)
	direct := method != nil && method.Direct
	loading := s.busy[entry.Config.InstanceID]
	label := tr.ProviderUpdatesManual(entry.Config.DisplayName)
	switch {
	case loading:
		label = tr.ProviderUpdatesUpdating(entry.Config.DisplayName)
	case direct:
		label = tr.ProviderUpdatesUpdate(entry.Config.DisplayName)
	}
	current, latest := "", ""
	if entry.Snapshot != nil && entry.Snapshot.Version != nil {
		current = providerVersionLabel(*entry.Snapshot.Version)
	}
	if entry.Maintenance.LatestVersion != nil {
		latest = providerVersionLabel(*entry.Maintenance.LatestVersion)
	}
	n.Row(ctx).Gap(8).FillWidth().MinWidth(0).Padding(4).AlignItems(n.Center).Children(func() {
		assets.ProviderLogo(ctx, entry.Config.Kind, t.Tokens.Dark).Size(16, 16).Shrink(0)
		n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
			lineHeight := t.UIFontSize * 1.5
			n.Text(ctx, entry.Config.DisplayName).SingleLine().FixedLineHeight(lineHeight)
			if current != "" || latest != "" {
				n.Row(ctx).MinWidth(0).Gap(4).AlignItems(n.Center).TextColor(t.Tokens.Color("update-accent-muted")).Children(func() {
					if current != "" {
						n.Text(ctx, current).MinWidth(0).SingleLine().FixedLineHeight(lineHeight).FontFeatures("tnum")
					}
					if current != "" && latest != "" && current != latest {
						n.Icon(ctx, icons.Get("ArrowRight02Icon", true)).Size(12, 12).Shrink(0).AccessHidden(true)
					}
					if latest != "" && current != latest {
						n.Text(ctx, latest).MinWidth(0).SingleLine().FixedLineHeight(lineHeight).FontFeatures("tnum")
					}
				})
			}
		})

		button := d.providerUpdateButton(ctx.Key("update"), u.ButtonOptions{Label: label, Size: "icon-sm", Disabled: s.updating, Children: func() {
			if loading {
				t.Spinner(ctx, label).Size(16, 16).AccessHidden(true)
			} else {
				n.Icon(ctx, icons.Get("UploadCircle01Icon", false)).Size(16, 16).AccessHidden(true)
			}
		}}).Shrink(0)
		if t.Tooltip(ctx, button, label).Clicked() {
			if direct {
				d.maintainProvider(entry, "update", "")
			} else {
				d.showSettings(ctx)
				d.settings.section = "providers"
				d.settings.query, d.settings.reveal = "", ""
				d.openProviderDetail(entry.Config.InstanceID)
				// The manual update command is on the Overview tab.
				d.settings.providers.tab = providerTabOverview
			}
		}
	})
}

func (d *desktop) maintainProvider(entry c.ProviderSettingsEntry, action, methodID string) {
	d.runProviderMaintenance([]c.ProviderSettingsEntry{entry}, action, methodID, false)
}

func (d *desktop) runProviderMaintenance(entries []c.ProviderSettingsEntry, action, methodID string, batch bool) {
	s, tr := &d.sidebarProviders, d.tr
	if len(entries) == 0 || s.updating || d.resourceRestartActive() {
		return
	}
	s.updating = true
	d.runCloseWork(func() {
		defer mygo.RunOnMain(func() {
			s.updating, s.busy = false, nil
			d.loadSidebarProviderUpdates(context.Background())
			d.window.Invalidate()
		})

		ctx := context.Background()
		var selected []c.ProviderSettingsEntry
		var ids, commands []string
		for _, entry := range entries {
			method := preferredProviderMaintenanceMethod(entry, action)
			if methodID != "" {
				index := slices.IndexFunc(entry.Maintenance.Methods, func(method c.ProviderMaintenanceMethod) bool {
					return method.ID == methodID && slices.Contains(method.Actions, action)
				})
				if index < 0 {
					continue
				}
				method = &entry.Maintenance.Methods[index]
			}
			if method == nil || !method.Direct {
				continue
			}
			preview, err := d.client.PrepareProviderMaintenance(ctx, c.ProviderMaintenancePrepareInput{
				InstanceID: entry.Config.InstanceID, Action: action, MethodID: method.ID,
			})
			if err != nil {
				mygo.RunOnMain(func() { d.reportProviderMaintenance(entry, action, err) })
				if !batch {
					return
				}
				continue
			}
			selected = append(selected, entry)
			ids = append(ids, preview.ResolutionID)
			command := preview.CommandPreview
			if batch {
				command = entry.Config.DisplayName + "\n" + command
			}
			commands = append(commands, command)
		}
		if len(ids) == 0 {
			return
		}

		title, message, confirm := tr.NativeDialogsProviderMaintenanceUpdateTitle(), tr.NativeDialogsProviderMaintenanceUpdateMessage(), tr.NativeDialogsProviderMaintenanceUpdateConfirm()
		detail := tr.NativeDialogsProviderMaintenanceCommandIntroduction() + "\n\n" + commands[0]
		switch {
		case batch:
			title, message, confirm = tr.ProviderUpdatesUpdateAll(), tr.NativeDialogsProviderMaintenanceBatchMessage(), tr.ProviderUpdatesUpdateAll()
			detail = strings.Join(commands, "\n\n")
		case action == "install":
			title, message, confirm = tr.NativeDialogsProviderMaintenanceInstallTitle(), tr.NativeDialogsProviderMaintenanceInstallMessage(), tr.NativeDialogsProviderMaintenanceInstallConfirm()
		}
		decision, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent: d.window, Type: mygo.MessageWarning, Title: title, Message: message, Detail: detail,
			Buttons: []string{confirm, tr.NativeDialogsProviderMaintenanceCancel()}, CancelButton: 1,
		})
		if err != nil {
			mygo.RunOnMain(func() { d.toastError(d.tr.ErrorTitlesUpdateAgents(), err, "userErrors.settings") })
			return
		}
		if decision.Button != 0 {
			return
		}

		busy := make(map[string]bool, len(selected))
		for _, entry := range selected {
			busy[entry.Config.InstanceID] = true
		}
		mygo.RunOnMain(func() {
			s.busy = busy
			d.window.Invalidate()
		})
		if !batch {
			_, err := d.client.ExecuteProviderMaintenance(ctx, ids[0])
			mygo.RunOnMain(func() { d.reportProviderMaintenance(selected[0], action, err) })
			return
		}
		outcomes, err := d.client.ExecuteProviderMaintenanceBatch(ctx, ids)
		mygo.RunOnMain(func() {
			if err != nil {
				d.toastError(d.tr.ErrorTitlesUpdateAgents(), err, "userErrors.settings")
				return
			}
			for i, outcome := range outcomes {
				var failure error
				if outcome.Error != nil {
					failure = outcome.Error
				}
				d.reportProviderMaintenance(selected[i], action, failure)
			}
		})
	})
}

// providerMaintenanceFailure names what the user has to put right.
func (d *desktop) providerMaintenanceFailure(err error) i18n.UserMessage {
	var failure *c.RuntimeError
	if errors.As(err, &failure) {
		switch failure.Code {
		case c.ProviderMaintenanceCommandMissing:
			command, _ := failure.Details["command"].(string)
			if command == "npm" {
				return i18n.UserMessage{Text: d.tr.UserErrorsNodeMissing()}
			}
			if command != "" {
				return i18n.UserMessage{Text: d.tr.UserErrorsCommandMissing(command)}
			}
		case c.ProviderMaintenanceAgentMissing:
			return i18n.UserMessage{Text: d.tr.UserErrorsInstalledAgentMissing()}
		}
	}
	return d.tr.ExplainError(err, "userErrors.settings")
}

func (d *desktop) reportProviderMaintenance(entry c.ProviderSettingsEntry, action string, err error) {
	tr, name := d.tr, entry.Config.DisplayName
	if err != nil {
		title := tr.ErrorTitlesUpdateAgent(name)
		if action == "install" {
			title = tr.ErrorTitlesInstallAgent(name)
		}
		d.toastFailure("", title, d.providerMaintenanceFailure(err))
		return
	}
	version := ""
	if entry.Maintenance.LatestVersion != nil {
		version = *entry.Maintenance.LatestVersion
	}
	label := tr.SettingsProvidersUpdateSucceeded(name, version)
	if action == "install" {
		label = tr.SettingsProvidersInstallSucceeded(name)
	}
	d.toasts.Show(u.ToastSuccess, label, u.ToastOptions{})
}
