package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/platform"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type desktopApplicationUpdates struct {
	owner                           *app.ApplicationUpdates
	snapshot                        c.AppUpdateSnapshot
	finalizing, finished, requested bool
}

func (d *desktop) mountApplicationUpdates(root string) {
	mode := "disabled"
	if mygo.Updater.Configured() {
		mode = "automatic"
		if runtime.GOOS == "linux" && os.Getenv("APPIMAGE") == "" {
			mode = "manual"
		}
	}
	path := filepath.Join(root, "app-updates.json")
	var saved struct {
		LastCheckedAt *int64 `json:"lastCheckedAt"`
	}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &saved)
	}
	d.updates.owner = app.NewApplicationUpdates(app.ApplicationUpdateOptions{
		CurrentVersion: mygo.App.Version(), Mode: mode, LastCheckedAt: saved.LastCheckedAt,
		CreateClient: func() app.ApplicationUpdateClient { return &platform.ApplicationUpdateClient{} },
		Changed: func(snapshot c.AppUpdateSnapshot) {
			mygo.RunOnMain(func() {
				if snapshot.Sequence <= d.updates.snapshot.Sequence {
					return
				}
				d.updates.snapshot = snapshot
				d.syncApplicationMenu()
				if d.window != nil {
					d.window.Invalidate()
				}
			})
		},
		RequestInstall: func() error {
			mygo.RunOnMain(func() { d.updates.requested = true; mygo.App.Quit() })
			return nil
		},
		OpenRelease: mygo.Shell.OpenExternal,
		PersistLastCheckedAt: func(checked int64) error {
			raw, err := json.Marshal(struct {
				LastCheckedAt int64 `json:"lastCheckedAt"`
			}{checked})
			if err != nil {
				return err
			}
			file, err := os.CreateTemp(root, ".app-updates-*")
			if err != nil {
				return err
			}
			defer func() { _ = os.Remove(file.Name()) }()
			if _, err = file.Write(raw); err != nil {
				_ = file.Close()
				return err
			}
			if err = file.Close(); err != nil {
				return err
			}
			return os.Rename(file.Name(), path)
		},
	})
	d.updates.snapshot = d.updates.owner.Snapshot()
	mygo.Power.OnResume(d.updates.owner.Wake)
	// OnWillQuit follows every window's dirty-draft barrier. Runtime must finish
	// before installing or relaunching; App.Run's deferred cleanup is too late.
	mygo.App.OnWillQuit(func(event *mygo.QuitEvent) {
		if d.updates.finished {
			return
		}
		if event.SessionEnding {
			// The process ends once this returns.
			d.client.Close()
			return
		}
		event.PreventDefault()
		if d.updates.finalizing {
			return
		}
		d.updates.finalizing = true
		d.removeTrayIcon() // The program in the background shows its own.
		d.notifications.stop()
		d.power.stop()
		d.chat.stop()
		d.sshAuth.controller.Unmount()
		d.sshAuth.stop()
		tr := d.tr
		background := d.quitRequest != nil && d.quitRequest.background
		shown := background && !d.client.Independent()
		go func() {
			if background {
				d.client.Detach()
			} else {
				d.client.Close()
			}
			_, err := d.updates.owner.CommitInstall(context.Background())
			d.updates.owner.Close()
			if err != nil {
				log.Printf("Application update installation failed: %v", err)
				// The window is gone by now, so the dialog carries the details.
				message := tr.ExplainError(err, "userErrors.settings")
				if message.Unexplained {
					message.Text = message.Detail
				}
				mygo.Dialog.Error(tr.AppUpdatesErrorsPrepare(), message.Text)
			}
			mygo.RunOnMain(func() {
				d.updates.finished = true
				switch {
				case d.updates.requested || err != nil:
					mygo.App.Relaunch()
				case shown:
					mygo.App.Relaunch(d.launch.arguments(true)...)
				default:
					mygo.App.Quit()
				}
			})
		}()
	})
	d.updates.owner.Start()
}

func (d *desktop) applicationUpdateLabel(snapshot c.AppUpdateSnapshot) string {
	tr := d.tr
	version := ""
	if snapshot.Version != nil {
		version = *snapshot.Version
	}
	if snapshot.Mode == "disabled" {
		return tr.AppUpdatesDisabled()
	}
	switch snapshot.Phase {
	case "checking":
		return tr.AppUpdatesChecking()
	case "up-to-date":
		return tr.AppUpdatesUpToDate()
	case "available":
		if snapshot.Mode == "manual" {
			return tr.AppUpdatesManualDownload(version)
		}
		return tr.AppUpdatesDownload(version)
	case "downloading":
		return tr.AppUpdatesDownloading()
	case "preparing":
		return tr.AppUpdatesPreparing()
	case "ready":
		return tr.AppUpdatesRestart()
	case "installing":
		return tr.AppUpdatesInstalling()
	case "error":
		if snapshot.Error == nil || snapshot.Error.RetryAction == nil {
			return tr.AppUpdatesRestartRequired()
		}
		if *snapshot.Error.RetryAction == "download" {
			return tr.AppUpdatesRetryDownload()
		}
		if *snapshot.Error.RetryAction == "install" {
			return tr.AppUpdatesRetryInstall()
		}
		return tr.AppUpdatesFailed()
	default:
		return tr.AppUpdatesIdle()
	}
}

// applicationUpdateFailure says why an update step failed. The updater reports a
// code, and the log keeps its technical message.
func (d *desktop) applicationUpdateFailure(code string) string {
	switch code {
	case "check":
		return d.tr.AppUpdatesErrorsCheck()
	case "download":
		return d.tr.AppUpdatesErrorsDownload()
	case "restart-required":
		return d.tr.AppUpdatesErrorsRestart()
	default:
		return d.tr.AppUpdatesErrorsPrepare()
	}
}

// applicationUpdateBlocked reports an update step that is running, and whether
// a new one may not start.
func applicationUpdateBlocked(state c.AppUpdateSnapshot) (busy, disabled bool) {
	busy = state.Phase == "checking" || state.Phase == "downloading" || state.Phase == "preparing" || state.Phase == "installing"
	return busy, state.Mode == "disabled" || busy ||
		state.Phase == "error" && (state.Error == nil || state.Error.RetryAction == nil)
}

// runApplicationUpdate takes the next step of an update: download, install, or
// look for one.
func (d *desktop) runApplicationUpdate() {
	switch d.updates.snapshot.Action() {
	case "download":
		go d.updates.owner.Download()
	case "install":
		go d.updates.owner.Install()
	default:
		upToDate := d.tr.AppUpdatesUpToDate()
		go func() {
			if d.updates.owner.Check().Phase == "up-to-date" {
				d.toasts.Show(u.ToastSuccess, upToDate, u.ToastOptions{})
			}
		}()
	}
}

func (d *desktop) applicationUpdateRow() settingRow {
	state, tr, t := d.updates.snapshot, d.tr, d.theme
	action := state.Action()
	label, variant := tr.AppUpdatesCheck(), u.ButtonOutline
	if action != "" {
		variant, label = u.ButtonDefault, d.applicationUpdateLabel(state)
	}
	if state.Phase == "available" {
		label = tr.AppUpdatesDownloadUpdate()
	}
	busy, disabled := applicationUpdateBlocked(state)
	if busy {
		label = d.applicationUpdateLabel(state)
	}
	row := settingRow{
		id: "general-app-updates", section: "general", inlineControl: true,
		label: tr.AppUpdatesTitle(state.CurrentVersion), keywords: []string{"update", "version", "download", "release", tr.AppUpdatesCheck()},
		control: func(ctx *n.Context) {
			if !d.settingButton(ctx, u.ButtonOptions{Label: label, Variant: variant, Disabled: disabled}).Busy(busy).Clicked() {
				return
			}
			d.runApplicationUpdate()
		},
	}
	var availableLabel, announcement string
	if state.Phase == "available" && state.Version != nil {
		availableLabel = tr.AppUpdatesAvailableVersion(*state.Version)
		announcement = availableLabel
	} else if busy || state.Phase == "ready" {
		announcement = label
	} else if state.Phase == "up-to-date" {
		announcement = tr.AppUpdatesUpToDate()
	}
	var releaseURL string
	switch {
	case state.ReleaseURL != nil && *state.ReleaseURL != "":
		releaseURL = *state.ReleaseURL
	case state.Version != nil && *state.Version != "":
		releaseURL = platform.ApplicationReleaseURL(*state.Version)
	case state.CurrentVersion != "":
		releaseURL = platform.ApplicationReleaseURL(state.CurrentVersion)
	}
	row.detail = func(ctx *n.Context) {
		// Keep the live region mounted so MyGo announces changes between phases.
		n.Box(ctx.Key("update-status")).Absolute().Size(0, 0).Role(n.RoleStatus).Label(announcement)
		if availableLabel != "" || releaseURL != "" {
			n.Row(ctx).FillWidth().Wrap().Gap(4).AlignItems(n.Center).Children(func() {
				if availableLabel != "" {
					n.Text(ctx, availableLabel).FontSize(t.CaptionFontSize()).
						FixedLineHeight(20).TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
				}
				if releaseURL != "" {
					notes := tr.AppUpdatesReleaseNotes()
					link := t.ButtonBase(ctx, false).Label(notes).Role(n.RoleLink).FontSize(t.CaptionFontSize()).
						TextColor(t.Tokens.Color("primary-text"))
					link.Children(func() { n.Text(ctx, notes).FixedLineHeight(20).Underline() })
					if link.Clicked() {
						ctx.OpenURLThen(releaseURL, func(err error) {
							if err != nil {
								log.Printf("Could not open release notes: %v", err)
							}
						})
					}
				}
			})
		}
		if p := state.Progress; p != nil && state.Phase == "downloading" {
			t.Progress(ctx, &p.Percent, tr.AppUpdatesDownloading())
			n.Text(ctx, fmt.Sprintf("%.0f%% · %s", p.Percent, formatTransfer(*p))).
				FillWidth().FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
		}
	}
	if state.Mode == "disabled" {
		row.description = tr.AppUpdatesDisabled()
	} else if state.Phase == "error" {
		row.description = d.applicationUpdateLabel(state)
		if state.Error != nil {
			row.error = d.applicationUpdateFailure(state.Error.Code)
		}
	}
	return row
}

// formatTransfer gives a download's received and total size, and its speed.
func formatTransfer(p c.AppUpdateProgress) string {
	return fmt.Sprintf("%s / %s · %s/s", formatTransferBytes(p.Transferred), formatTransferBytes(p.Total), formatTransferBytes(p.BytesPerSecond))
}

func formatTransferBytes(value float64) string {
	if value >= 1024*1024 {
		return fmt.Sprintf("%.1f MB", value/(1024*1024))
	}
	if value >= 1024 {
		return fmt.Sprintf("%.1f KB", value/1024)
	}
	return fmt.Sprintf("%.0f B", value)
}

// applicationUpdateShortLabel is the one word the Sidebar's update button shows
// for the step a click takes.
func (d *desktop) applicationUpdateShortLabel(state c.AppUpdateSnapshot) string {
	switch state.Phase {
	case "error":
		return d.tr.AppUpdatesShortRetry()
	case "ready":
		return d.tr.AppUpdatesShortRestart()
	default:
		return d.tr.AppUpdatesShortUpdate()
	}
}

// applicationUpdateButton draws a pill at the end of the Sidebar's Settings row
// while an update waits or runs. It names the next step, fills up with the
// download, and takes the primary color only once a restart finishes the update.
func (d *desktop) applicationUpdateButton(ctx *n.Context) {
	state, t := d.updates.snapshot, d.theme
	if state.Version == nil || state.Mode == "disabled" || state.Phase == "idle" || state.Phase == "checking" || state.Phase == "up-to-date" {
		return
	}
	action, label := state.Action(), d.applicationUpdateLabel(state)
	busy := state.Phase == "downloading" || state.Phase == "preparing" || state.Phase == "installing"
	// The percentage waits for a known size, so a download never sits at 0%.
	var progress *c.AppUpdateProgress
	if state.Phase == "downloading" && state.Progress != nil && state.Progress.Total > 0 {
		progress = state.Progress
	}
	fontSize := t.UIFontSize - 1.5
	height := max(22, t.UIFontSize*1.5)
	surface, foreground := t.Tokens.Color("update-accent"), t.Tokens.Color("primary-text")
	variant := u.ButtonGhost
	if state.Phase == "ready" {
		variant = u.ButtonDefault
	}
	button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: variant, Size: "xs", Children: func() {
		switch {
		case progress != nil:
			// Absolute elements paint over the ones in flow, so the text above the
			// fill is absolute too.
			fill := n.Box(ctx.Key("fill")).Absolute().Left(0).Top(0).Height(height).
				Background(surface.MixOklab(t.Tokens.Color("primary"), .16))
			percent := float32(progress.Percent)
			if !ctx.Preferences().ReduceMotion {
				percent = fill.AnimateTo("progress", percent, t.Tokens.Animation("motion-emphasis", "easing-standard"))
			}
			fill.WidthPercent(percent)
			n.Box(ctx.Key("percent")).Absolute().Left(0).Top(0).WidthPercent(100).Height(height).Center().Children(func() {
				n.Text(ctx, fmt.Sprintf("%.0f%%", progress.Percent)).FontFeatures("tnum").SingleLine().AccessHidden(true)
			})
		case busy:
			t.Spinner(ctx, label).Size(14, 14).AccessHidden(true)
		case action == "":
			n.Icon(ctx, icons.Get("AlertCircleIcon", false)).Size(14, 14).AccessHidden(true)
		default:
			n.Text(ctx, d.applicationUpdateShortLabel(state)).SingleLine().AccessHidden(true)
		}
	}})
	// The width holds "100%", so the pill keeps its size during a download.
	button.Height(height).MinWidth(fontSize*4).PaddingX(8).Radius(height/2).Border(0, n.Transparent).Clip().FontSize(fontSize).Busy(busy)
	if variant == u.ButtonGhost {
		// The pill shares the tint of the Provider update notice above it.
		if button.Hovered() && action != "" {
			surface = surface.MixOklab(foreground, .1)
		}
		if !ctx.Preferences().ReduceMotion {
			surface = button.AnimateColor("update-hover", surface, t.Tokens.Animation("motion-base", "easing-standard"))
		}
		button.Background(surface).TextColor(foreground)
	}
	if button.Clicked() && action != "" {
		d.runApplicationUpdate()
	}
	tooltip := label
	if state.Phase == "available" {
		tooltip = d.tr.AppUpdatesAvailable()
	}
	if progress != nil {
		tooltip += "\n" + formatTransfer(*progress)
	}
	if state.Phase == "error" {
		tooltip += "\n" + d.tr.AppUpdatesSeeSettings()
	}
	t.Tooltip(ctx, button, tooltip)
}
