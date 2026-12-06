package main

import (
	"slices"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

func appUpdateSettingsFixture(snapshot c.AppUpdateSnapshot) (*desktop, *n.Tester) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	d.updates.snapshot = snapshot
	view := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.settingRow(ctx, d.applicationUpdateRow(), 680)
	}, 680, 300)
	return d, view
}

func TestAppUpdateReleaseNotesFollowSelectedVersion(t *testing.T) {
	d, view := appUpdateSettingsFixture(c.AppUpdateSnapshot{Mode: "automatic", Phase: "up-to-date", CurrentVersion: "1.0.0"})
	clickNotes := func(wantURL string) {
		t.Helper()
		before := len(view.OpenedURLs())
		if err := view.Click(d.tr.AppUpdatesReleaseNotes()); err != nil {
			t.Fatal(err)
		}
		if got := view.OpenedURLs()[before:]; !slices.Equal(got, []string{wantURL}) {
			t.Fatalf("release notes in %s opened %v, want %s", d.updates.snapshot.Phase, got, wantURL)
		}
	}
	const releases = "https://github.com/JonZhang3/hearth/releases/tag/"
	clickNotes(releases + "v1.0.0")

	version, notesURL := "1.1.0", releases+"v1.1.0"
	d.updates.snapshot.Version, d.updates.snapshot.ReleaseURL = &version, &notesURL
	d.updates.snapshot.Progress = &c.AppUpdateProgress{Percent: 50}
	for _, phase := range []string{"available", "downloading", "preparing", "ready", "installing", "error"} {
		d.updates.snapshot.Phase = phase
		view.Frame()
		clickNotes(notesURL)
	}
}

func TestAppUpdateSettingsExplainDisabledChecks(t *testing.T) {
	d, view := appUpdateSettingsFixture(c.AppUpdateSnapshot{Mode: "disabled", Phase: "idle", CurrentVersion: "1.0.0"})
	check, ok := view.AccessByRole(n.RoleButton, d.tr.AppUpdatesCheck())
	if !ok || !check.Disabled || !view.HasText(d.tr.AppUpdatesDisabled()) {
		t.Fatal("users of a build without update support must learn why checking is disabled")
	}
}

func TestAppUpdateSettingsAnnounceProgress(t *testing.T) {
	d, view := appUpdateSettingsFixture(c.AppUpdateSnapshot{Mode: "automatic", Phase: "up-to-date", CurrentVersion: "1.0.0"})
	view.UseScreenReader()
	view.Frame()
	version := "1.1.0"
	for _, state := range []struct {
		phase, announcement string
	}{
		{"checking", d.tr.AppUpdatesChecking()},
		{"up-to-date", d.tr.AppUpdatesUpToDate()},
		{"checking", d.tr.AppUpdatesChecking()},
		{"available", d.tr.AppUpdatesAvailableVersion(version)},
		{"downloading", d.tr.AppUpdatesDownloading()},
		{"preparing", d.tr.AppUpdatesPreparing()},
		{"ready", d.tr.AppUpdatesRestart()},
		{"installing", d.tr.AppUpdatesInstalling()},
	} {
		d.updates.snapshot.Phase = state.phase
		if state.phase == "available" {
			d.updates.snapshot.Version = &version
		}
		view.Frame()
		if got := view.Announcements(); !slices.Equal(got, []string{state.announcement}) {
			t.Fatalf("screen reader announcements in %s = %q, want %q", state.phase, got, state.announcement)
		}
	}
}
