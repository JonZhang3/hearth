package main

import (
	"context"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type sidebarProviderUpdatesState struct {
	entries        []c.ProviderSettingsEntry
	loading, dirty bool
	err            error
	expanded       bool
	disclosure     u.DisclosureState
	busy           string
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
			providers := &d.settings.providers
			if providers.settings != nil && !providers.saving && providers.settings.DefaultChatModel == nil && event.Payload.ApplicationSettings.DefaultChatModel != nil {
				// Registry may discover the initial default after Settings opened.
				providers.settings.DefaultChatModel = event.Payload.ApplicationSettings.DefaultChatModel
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
			(entry.Maintenance.UpdateAvailable || s.busy == entry.Config.InstanceID) {
			available = append(available, entry)
			if method := providerUpdateMethod(entry); method != nil && method.Direct {
				direct = append(direct, entry)
			}
		}
	}
	if len(available) == 0 {
		return
	}
	n.Column(ctx.Key("provider-updates")).FillWidth().Radius(12).Background(t.Tokens.Color("update-accent")).TextColor(t.Tokens.Color("update-accent-foreground")).Children(func() {
		header := t.Button(ctx, u.ButtonOptions{Label: tr.ProviderUpdatesTitle(), Variant: u.ButtonGhost, Expanded: s.expanded, Children: func() {
			n.Icon(ctx, icons.Get("UploadCircle01Icon", false)).Size(16, 16)
			n.Text(ctx, tr.ProviderUpdatesTitle()).Grow(1).MinWidth(0).SingleLine()
			n.Row(ctx).Gap(-4).Shrink(0).Children(func() {
				shown := map[string]bool{}
				for _, entry := range available {
					if !shown[entry.Config.Kind] {
						shown[entry.Config.Kind] = true
						assets.ProviderLogo(ctx.Key(entry.Config.Kind), entry.Config.Kind, t.Tokens.Dark).Size(16, 16)
					}
				}
			})
			chevron := n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(16, 16)
			angle := float32(0)
			if s.expanded {
				angle = 180
			}
			chevron.Rotate(chevron.AnimateTo("provider-disclosure", angle, t.Tokens.Animation("motion-base", "easing-standard")))
		}}).FillWidth().MinHeight(40).Radius(12).FontWeight(400).Padding(8, 10).Justify(n.Start).TextColor(t.Tokens.Color("update-accent-foreground"))
		if header.Clicked() {
			s.expanded = !s.expanded
		}
		t.SidebarDisclosure(ctx, &s.disclosure, s.expanded, func() {
			n.Row(ctx).FillWidth().Padding(0, 10, 4, 10).Gap(8).AlignItems(n.Center).Children(func() {
				n.Text(ctx, tr.ProviderUpdatesAvailable(len(available))).Grow(1).MinWidth(0).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
				if t.Button(ctx, u.ButtonOptions{Label: tr.ProviderUpdatesUpdateAll(), Variant: u.ButtonGhost, Size: "sm", Disabled: len(direct) == 0 || s.updating, Children: func() {
					if s.updating {
						t.Spinner(ctx, tr.ProviderUpdatesUpdateAll()).Size(14, 14).AccessHidden(true)
					}
					n.Text(ctx, tr.ProviderUpdatesUpdateAll())
				}}).Clicked() {
					d.updateSidebarProviders(direct)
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
		})
	})
}

func (d *desktop) providerUpdateRow(ctx *n.Context, entry c.ProviderSettingsEntry) {
	s, t, tr := &d.sidebarProviders, d.theme, d.tr
	method := providerUpdateMethod(entry)
	direct := method != nil && method.Direct
	loading := s.busy == entry.Config.InstanceID
	label := tr.ProviderUpdatesManual(entry.Config.DisplayName)
	switch {
	case loading:
		label = tr.ProviderUpdatesUpdating(entry.Config.DisplayName)
	case direct:
		label = tr.ProviderUpdatesUpdate(entry.Config.DisplayName)
	}
	n.Row(ctx).Gap(8).FillWidth().Padding(4).AlignItems(n.Center).Children(func() {
		assets.ProviderLogo(ctx, entry.Config.Kind, t.Tokens.Dark).Size(16, 16).Shrink(0)
		n.Column(ctx).Grow(1).MinWidth(0).TextColor(t.Tokens.Color("foreground")).Children(func() {
			n.Text(ctx, entry.Config.DisplayName).SingleLine()
			if entry.Snapshot == nil {
				n.Text(ctx, tr.SettingsProviderStatusUnavailable()).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
			}
			if entry.Snapshot != nil && entry.Snapshot.Version != nil {
				n.Row(ctx).Gap(4).AlignItems(n.Center).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
					n.Text(ctx, *entry.Snapshot.Version).SingleLine()
					if entry.Maintenance.LatestVersion != nil && *entry.Maintenance.LatestVersion != *entry.Snapshot.Version {
						n.Icon(ctx, icons.Get("ArrowRight02Icon", true)).Size(12, 12)
						n.Text(ctx, *entry.Maintenance.LatestVersion).SingleLine()
					}
				})
			}
		})

		button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Disabled: s.updating, Children: func() {
			if loading {
				t.Spinner(ctx, label).Size(14, 14).AccessHidden(true)
			} else {
				n.Icon(ctx, icons.Get("UploadCircle01Icon", false)).Size(16, 16)
			}
		}})
		if t.Tooltip(ctx, button, label).Clicked() {
			if direct {
				d.updateSidebarProviders([]c.ProviderSettingsEntry{entry})
			} else {
				d.showSettings(ctx)
				d.settings.section = "providers"
				d.settings.query, d.settings.reveal = "", ""
			}
		}
	})
}

func (d *desktop) updateSidebarProviders(entries []c.ProviderSettingsEntry) {
	d.maintainProviders(entries, "update", "")
}

func (d *desktop) maintainProviders(entries []c.ProviderSettingsEntry, action, methodID string) {
	s, tr := &d.sidebarProviders, d.tr
	if s.updating {
		return
	}
	s.updating = true
	go func() {
		ctx := context.Background()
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
			id, name := entry.Config.InstanceID, entry.Config.DisplayName
			mygo.RunOnMain(func() { s.busy = id; d.window.Invalidate() })
			preview, err := d.client.PrepareProviderMaintenance(ctx, c.ProviderMaintenancePrepareInput{InstanceID: id, Action: action, MethodID: method.ID})
			executed := false
			if err == nil {
				title, message, confirm := tr.NativeDialogsProviderMaintenanceUpdateTitle(), tr.NativeDialogsProviderMaintenanceUpdateMessage(), tr.NativeDialogsProviderMaintenanceUpdateConfirm()
				if action == "install" {
					title, message, confirm = tr.NativeDialogsProviderMaintenanceInstallTitle(), tr.NativeDialogsProviderMaintenanceInstallMessage(), tr.NativeDialogsProviderMaintenanceInstallConfirm()
				}
				var decision mygo.MessageResult
				decision, err = mygo.Dialog.Message(mygo.MessageOptions{
					Parent: d.window, Type: mygo.MessageWarning, Title: title,
					Message: message, Detail: tr.NativeDialogsProviderMaintenanceCommandIntroduction() + "\n\n" + preview.CommandPreview,
					Buttons: []string{confirm, tr.NativeDialogsProviderMaintenanceCancel()}, CancelButton: 1,
				})
				if err == nil && decision.Button == 0 {
					_, err = d.client.ExecuteProviderMaintenance(ctx, preview.ResolutionID)
					executed = err == nil
				}
			}
			mygo.RunOnMain(func() {
				s.busy = ""
				if err != nil {
					detail := tr.UserError(err, "userErrors.settings")
					label := tr.SettingsProvidersUpdateFailed(name, detail)
					if action == "install" {
						label = tr.SettingsProvidersInstallFailed(name, detail)
					}
					d.toasts.Show(u.ToastError, label, u.ToastOptions{})
				} else if executed {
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
				d.window.Invalidate()
			})
		}
		mygo.RunOnMain(func() {
			s.updating = false
			d.loadSidebarProviderUpdates(context.Background())
			d.window.Invalidate()
		})
	}()
}
