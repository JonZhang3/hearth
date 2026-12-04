package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type testBrowserEngine struct {
	b.Engine
	privateStorage map[string]string
	openedProfile  string
	openedURL      string
}

func (e *testBrowserEngine) ReleasePrivateProfile(profile string) {
	delete(e.privateStorage, profile)
}

func (e *testBrowserEngine) Open(_ *mygo.Window, profile, address string, _ func(b.Event)) (*b.Page, error) {
	e.openedProfile, e.openedURL = profile, address
	return nil, b.ErrUnavailable
}

func browserStartupFixture(t *testing.T) (*desktop, *browserPage, browserKey) {
	t.Helper()
	key := browserKey{worktree: "worktree", tab: "browser"}
	tab := &c.BrowserTab{
		WorktreeTabBase: c.WorktreeTabBase{
			ID: key.tab, Kind: "browser", Title: "Saved webpage", Status: "ready", CreatedAt: "2026-11-19T00:00:00Z",
		},
		WorktreeID: key.worktree, ProfileID: "default", URL: "https://old.example",
		Viewport: c.BrowserViewport{Mode: "fill"}, Zoom: 1, ColorScheme: "system",
	}
	session, err := core.CreateWorktreeSession(key.worktree)
	if err != nil {
		t.Fatal(err)
	}
	session, err = core.InsertWorktreeSidebarTab(session, tab)
	if err != nil {
		t.Fatal(err)
	}
	d := &desktop{
		data:    &app.ActivatedProjects{Session: session},
		browser: browserWorktree{pages: make(map[browserKey]*browserPage), preparing: true},
		// Observe the normal persistence transform without starting a Runtime.
		worktreeInFlight: map[string]bool{key.worktree: true},
	}
	page := d.browserView(tab)
	t.Cleanup(func() {
		if page.timer != nil {
			page.timer.Stop()
		}
	})
	return d, page, key
}

func TestBrowserCloseReleasesOnlyItsPrivateStorage(t *testing.T) {
	for _, profile := range []string{"default", "private"} {
		t.Run(profile, func(t *testing.T) {
			d, page, key := browserStartupFixture(t)
			page.tab.ProfileID = profile
			closed := privateBrowserProfile(key)
			other := privateBrowserProfile(browserKey{worktree: key.worktree, tab: "other"})
			engine := &testBrowserEngine{privateStorage: map[string]string{closed: "private site data", other: "keep"}}
			d.browser.engine = engine
			before := d.data.Session
			after := *before
			after.Tabs = nil
			d.releaseClosedBrowsers(before, &after)
			if _, exists := engine.privateStorage[closed]; exists {
				t.Fatal("closing the tab left its private site data accessible")
			}
			if engine.privateStorage[other] != "keep" || d.browser.pages[key] != nil {
				t.Fatal("closing a Browser tab did not isolate private storage cleanup")
			}
		})
	}
}

func TestBrowserClearingAddressWithoutGuestPersistsBlankAndCancelsStartup(t *testing.T) {
	d, page, _ := browserStartupFixture(t)
	page.failed = true
	page.pendingAddress = page.tab.URL
	d.navigateBrowser(page, resolveBrowserAddress(""))
	d.finishBrowserPreparation("/prepared", nil, func(string) (b.Engine, error) {
		t.Fatal("late preparation started CEF after the address was cleared")
		return nil, nil
	})
	if page.failed || page.loading || page.displayedAddress() != "" || page.guestAddress() != "" {
		t.Fatal("clearing the address left the old webpage selected for restoration")
	}
	d.saveBrowser(page)
	if len(d.worktreeWrites) != 1 {
		t.Fatal("the blank destination was not queued for persistence")
	}
	saved, err := d.worktreeWrites[0].transform(d.data.Session)
	if err != nil {
		t.Fatal(err)
	}
	if tab := saved.Tabs[0].(*c.BrowserTab); tab.URL != blankBrowserPage || tab.FaviconURL != nil {
		t.Fatalf("the restored tab would still carry the old webpage: %+v", tab)
	}
	if len(saved.Browser.RecentEntries) != 0 {
		t.Fatal("clearing a failed address created a recent webpage entry")
	}
}

func TestBrowserRecentRowAndRemoveHaveSeparateActions(t *testing.T) {
	const address = "https://recent.example/"
	const title = "Recent page"
	for _, action := range []string{"row padding", "remove button", "remove keyboard"} {
		t.Run(action, func(t *testing.T) {
			d, page, _ := browserStartupFixture(t)
			d.theme = u.NewTheme(false, nil)
			d.tr = i18n.Translator{Locale: "en"}
			label := title
			d.data.Session.Browser.RecentEntries = []c.BrowserRecentEntry{{URL: address, Title: &label}}
			view := n.NewTester(func(ctx *n.Context) {
				d.theme.Apply(ctx)
				d.browserRecent(ctx, page)
			}, 720, 340)

			row, ok := view.AccessByRole(n.RoleButton, title)
			if !ok {
				t.Fatal("recent row is not independently actionable")
			}
			remove, ok := view.AccessByRole(n.RoleButton, d.tr.BrowserRemoveRecent())
			if !ok {
				t.Fatal("remove is not independently actionable")
			}
			before := page.displayedAddress()
			if action == "row padding" {
				view.ClickAt(row.Bounds.X+row.Bounds.W-3, row.Bounds.Y+row.Bounds.H/2)
				d.saveBrowser(page)
				if page.displayedAddress() != address || len(d.worktreeWrites) != 1 {
					t.Fatalf("clicking the row padding set address %q and queued %d writes", page.displayedAddress(), len(d.worktreeWrites))
				}
				saved, err := d.worktreeWrites[0].transform(d.data.Session)
				if err != nil || len(saved.Browser.RecentEntries) != 1 {
					t.Fatalf("opening the page removed the recent entry: %v", err)
				}
				return
			}
			if action == "remove keyboard" {
				view.Key(0, n.KeyTab)
				view.Key(0, n.KeyTab)
				view.Key(0, n.KeyEnter)
			} else {
				view.ClickAt(remove.Bounds.X+remove.Bounds.W/2, remove.Bounds.Y+remove.Bounds.H/2)
			}
			if page.displayedAddress() != before || len(d.worktreeWrites) != 1 {
				t.Fatal("removing the entry navigated or did not queue exactly one removal")
			}
			saved, err := d.worktreeWrites[0].transform(d.data.Session)
			if err != nil || len(saved.Browser.RecentEntries) != 0 {
				t.Fatalf("recent entry was not removed: %v", err)
			}
		})
	}
}

func TestBrowserPreparationRespectsCurrentNavigationAndVisibility(t *testing.T) {
	for _, scenario := range []string{"new address", "hidden", "closed", "app quitting"} {
		t.Run(scenario, func(t *testing.T) {
			d, page, key := browserStartupFixture(t)
			d.navigateBrowser(page, "https://first.example")
			d.navigateBrowser(page, "https://latest.example")
			switch scenario {
			case "hidden":
				d.data.Session.Sidebar.Visible = false
			case "closed":
				d.releaseBrowserPage(key, page)
			case "app quitting":
				d.drainBrowser()
			}
			engine := &testBrowserEngine{}
			d.finishBrowserPreparation("/prepared", nil, func(string) (b.Engine, error) {
				if scenario != "new address" {
					t.Fatalf("late preparation started CEF for a Browser that is %s", scenario)
				}
				return engine, nil
			})
			d.saveBrowser(page)
			if scenario == "new address" && engine.openedURL != "https://latest.example" {
				t.Fatalf("guest was opened for the wrong destination: %q", engine.openedURL)
			}
			if scenario == "hidden" && page.guestAddress() != "https://latest.example" {
				t.Fatal("hiding the tab lost the destination intended for its next activation")
			}
		})
	}
}

func TestBrowserStartupFailureRoutesChatLinksExternallyUntilRetrySucceeds(t *testing.T) {
	for _, scenario := range []struct {
		name       string
		prepareErr error
		startErr   error
	}{
		{name: "data directory failure", prepareErr: errors.New("cannot create Browser data directory")},
		{name: "Chromium framework unavailable", startErr: b.ErrUnavailable},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			d, page, _ := browserStartupFixture(t)
			d.browser.available = true
			address := page.tab.URL
			if !d.browser.canOpenLinks() {
				t.Fatal("Chat could not use the Browser before its first startup")
			}
			d.navigateBrowser(page, address)
			d.finishBrowserPreparation("/prepared", scenario.prepareErr, func(string) (b.Engine, error) {
				return nil, scenario.startErr
			})
			if d.browser.canOpenLinks() || !page.failed || page.displayedAddress() != address {
				t.Fatal("failed startup did not fall back for Chat while keeping the Browser tab recoverable")
			}
			// A finished directory check is insufficient to prove CEF now works.
			d.finishBrowserPreparation("/prepared", nil, func(string) (b.Engine, error) {
				t.Fatal("startup was attempted without a retry")
				return nil, nil
			})
			if d.browser.canOpenLinks() {
				t.Fatal("Chat stopped falling back before the engine started")
			}
			d.browser.preparing = true
			d.navigateBrowser(page, page.displayedAddress())
			engine := &testBrowserEngine{}
			d.finishBrowserPreparation("/prepared", nil, func(string) (b.Engine, error) { return engine, nil })
			if !d.browser.canOpenLinks() || engine.openedURL != address {
				t.Fatal("retry did not restore the in-app link route after CEF startup")
			}
		})
	}
}

func TestBrowserFlushPersistsLatestValidSubmissionWithoutStartingHiddenGuest(t *testing.T) {
	d, page, _ := browserStartupFixture(t)
	d.navigateBrowser(page, "https://first.example")
	d.navigateBrowser(page, "https://latest.example")
	d.navigateBrowser(page, "https://")
	d.data.Session.Sidebar.Visible = false
	d.finishBrowserPreparation("/prepared", nil, func(string) (b.Engine, error) {
		t.Fatal("preparation started CEF for a hidden tab before quit")
		return nil, nil
	})
	if !d.flushBrowserBeforeClose() || len(d.worktreeWrites) != 1 {
		t.Fatal("quit did not wait for the latest valid navigation to be saved")
	}
	saved, err := d.worktreeWrites[0].transform(d.data.Session)
	if err != nil {
		t.Fatal(err)
	}
	if restored := saved.Tabs[0].(*c.BrowserTab).URL; restored != "https://latest.example" {
		t.Fatalf("reopening the worktree would restore %q", restored)
	}
	if len(saved.Browser.RecentEntries) != 0 {
		t.Fatal("the submitted webpage was recorded as visited without a guest")
	}
}

func TestBrowserQuitWaitsForAddressWriteAndBlocksLateStartup(t *testing.T) {
	for _, scenario := range []string{"saved", "write failed"} {
		t.Run(scenario, func(t *testing.T) {
			d, page, key := browserStartupFixture(t)
			d.fileClose.approved = true
			const address = "https://new.example"
			d.navigateBrowser(page, address)
			d.saveBrowser(page)
			// Keep the autosave in flight until the quit request has returned.
			delete(d.worktreeInFlight, key.worktree)
			write, ok := d.takeWorktreeWrite()
			if !ok {
				t.Fatal("the submitted destination was not queued for persistence")
			}
			downloadCtx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if scenario == "write failed" {
				d.downloads.tasks = []*downloadTask{{cancel: cancel}}
			}
			firstClose := &mygo.CloseEvent{}
			d.handleApplicationClose(firstClose)
			if !firstClose.DefaultPrevented() {
				t.Fatal("quit proceeded before the Browser destination was saved")
			}
			d.finishBrowserPreparation("/prepared", nil, func(string) (b.Engine, error) {
				t.Fatal("quit was waiting on the save, but late preparation could still start CEF")
				return nil, nil
			})
			before := d.data.Session
			if scenario == "write failed" {
				if d.finishWorktreeWrite(write, before, nil, errors.New("session unavailable")) {
					t.Fatal("quit continued after the Browser destination failed to save")
				}
				if downloadCtx.Err() != nil || !d.downloads.meter().active {
					t.Fatal("a Browser save failure must leave the download running")
				}
				engine := &testBrowserEngine{}
				d.finishBrowserPreparation("/prepared", nil, func(string) (b.Engine, error) { return engine, nil })
				if engine.openedURL != address || !page.dirty {
					t.Fatal("failed quit discarded the destination or prevented the Browser from opening it")
				}
				return
			}
			after, err := write.transform(before)
			if err != nil {
				t.Fatal(err)
			}
			if !d.finishWorktreeWrite(write, before, after, nil) {
				t.Fatal("the completed save did not resume the accepted quit request")
			}
			if saved := d.data.Session.Tabs[0].(*c.BrowserTab).URL; saved != address {
				t.Fatalf("quit would restore the wrong destination: %q", saved)
			}
			d.terminalShutdownStarted = true
			nextClose := &mygo.CloseEvent{}
			d.handleApplicationClose(nextClose)
			if !nextClose.DefaultPrevented() {
				t.Fatal("quit proceeded while Terminal was still shutting down")
			}
			d.finishBrowserPreparation("/prepared", nil, func(string) (b.Engine, error) {
				t.Fatal("late preparation started CEF during Terminal shutdown")
				return nil, nil
			})
			if !d.completeTerminalShutdown(nil) {
				t.Fatal("Terminal completion did not resume the pending quit")
			}
			lastClose := &mygo.CloseEvent{}
			d.handleApplicationClose(lastClose)
			if lastClose.DefaultPrevented() {
				t.Fatal("quit stayed blocked after Browser and Terminal work completed")
			}
		})
	}
}

// The Runtime cannot restart PTYs after terminal.shutdown. A Browser
// save that fails during that shutdown must not cancel the quit, or the
// window stays open with dead Terminals and no way to create new ones.
func TestBrowserSaveFailureDuringTerminalShutdownStillQuits(t *testing.T) {
	d, page, key := browserStartupFixture(t)
	delete(d.worktreeInFlight, key.worktree)
	d.fileClose.approved = true
	d.terminalShutdownStarted = true
	closeEvent := &mygo.CloseEvent{}
	d.handleApplicationClose(closeEvent)
	if !closeEvent.DefaultPrevented() {
		t.Fatal("quit did not wait for Terminal shutdown")
	}

	d.navigateBrowser(page, "https://new.example")
	d.worktreeInFlight[key.worktree] = true
	d.saveBrowser(page)
	delete(d.worktreeInFlight, key.worktree)
	write, ok := d.takeWorktreeWrite()
	if !ok {
		t.Fatal("the Browser destination was not queued for persistence")
	}
	d.finishWorktreeWrite(write, d.data.Session, nil, errors.New("session unavailable"))
	if !d.browser.quitRequested {
		t.Fatal("a late Browser save failure canceled a quit after Terminal shutdown began")
	}
	if !d.completeTerminalShutdown(nil) {
		t.Fatal("Terminal completion did not resume the quit")
	}
	lastClose := &mygo.CloseEvent{}
	d.handleApplicationClose(lastClose)
	if lastClose.DefaultPrevented() {
		t.Fatal("quit stayed blocked after Terminals were stopped")
	}
}

func TestBrowserRetryRestoresCrashedBlankPageWithoutOpeningGuest(t *testing.T) {
	d, page, _ := browserStartupFixture(t)
	d.browser.available = true
	engine := &testBrowserEngine{}
	d.browser.engine = engine
	d.theme, d.tr = u.NewTheme(false, nil), i18n.Translator{Locale: "en"}
	page.tab.URL, page.failed = blankBrowserPage, true
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.browserContent(ctx, &page.tab)
	}, 800, 500)
	if err := tester.Click(d.tr.EditorRetryFile()); err != nil {
		t.Fatal(err)
	}
	if page.failed || !tester.HasText(d.tr.BrowserNoPreviewTitle()) || engine.openedURL != "" {
		t.Fatal("retry did not return to the blank Browser state")
	}
}

func TestBrowserRecordsVisitWhenGuestConfirmsSavedSubmission(t *testing.T) {
	d, page, key := browserStartupFixture(t)
	address := "https://new.example"
	d.navigateBrowser(page, address)
	d.saveBrowser(page)
	d.browser.events = []browserEvent{{key: key, generation: page.generation, event: b.Event{Kind: b.Address, Text: address}}}
	d.processBrowserEvents()
	d.saveBrowser(page)
	if len(d.worktreeWrites) != 2 {
		t.Fatal("CEF confirmed the address but the visit was not saved")
	}
	saved, err := d.worktreeWrites[1].transform(d.data.Session)
	if err != nil {
		t.Fatal(err)
	}
	if recent := saved.Browser.RecentEntries; len(recent) != 1 || recent[0].URL != address {
		t.Fatalf("unexpected recent visits after navigation: %+v", recent)
	}
}

func TestBrowserCloseRequestSuppressesStartupUntilWorktreeWriteSettles(t *testing.T) {
	for _, writeFails := range []bool{false, true} {
		name := "commit"
		if writeFails {
			name = "rollback"
		}
		t.Run(name, func(t *testing.T) {
			d, page, key := browserStartupFixture(t)
			d.navigateBrowser(page, page.tab.URL)
			d.closeChatTab(key.tab)
			d.closeChatTab(key.tab)
			if len(d.worktreeWrites) != 1 {
				t.Fatal("repeated close requests should share a pending removal")
			}
			d.finishBrowserPreparation("/prepared", nil, func(string) (b.Engine, error) {
				t.Fatal("late preparation opened a tab whose close was already requested")
				return nil, nil
			})

			write := d.worktreeWrites[0]
			d.worktreeWrites = nil
			before := d.data.Session
			if !writeFails {
				after, err := write.transform(before)
				if err != nil {
					t.Fatal(err)
				}
				d.finishWorktreeWrite(write, before, after, nil)
				if worktreeHasTab(d.data.Session, key.tab) || d.browser.pages[key] != nil {
					t.Fatal("a committed close did not release the Browser")
				}
				return
			}
			d.finishWorktreeWrite(write, before, nil, errors.New("worktree write failed"))
			engine := &testBrowserEngine{}
			d.finishBrowserPreparation("/prepared", nil, func(string) (b.Engine, error) { return engine, nil })
			if engine.openedURL != page.tab.URL {
				t.Fatal("the Browser could not open its pending destination after close failed")
			}
		})
	}
}

func TestBlankBrowserClearDataShowsSelectedScopeAndCanBeCanceled(t *testing.T) {
	d, page, key := browserStartupFixture(t)
	d.browser.available = true
	page.tab.URL, page.address = blankBrowserPage, ""
	d.theme, d.tr = u.NewTheme(false, nil), i18n.Translator{Locale: "en"}
	page.profileScopeID = d.data.Session.Browser.ProfileScopeID
	profile := d.browserStorageProfile(key, page)

	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.browserContent(ctx.Key("browser"), &page.tab)
		d.browserClearDataDialog(ctx.Key("clear-data"))
	}, 800, 500)
	tester.SetPreferences(n.Preferences{ReduceMotion: true})

	if err := tester.Click(d.tr.BrowserMore()); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click(d.tr.BrowserClearData()); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText(d.tr.BrowserClearSharedDataDescription()) {
		t.Fatal("the default confirmation should disclose the shared profiles affected")
	}
	if err := tester.Click(d.tr.BrowserClearGlobalData()); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText(d.tr.BrowserClearGlobalDataDescription()) {
		t.Fatal("checking global data should show the warning for all Chats")
	}
	if err := tester.Click(d.tr.CommonCancel()); err != nil {
		t.Fatal(err)
	}
	if d.browser.clearData.open || d.browser.clearData.busy || d.browserStorageProfile(key, page) != profile {
		t.Fatal("canceling should leave saved browser data available")
	}
}

func TestBrowserProfileSwitchRecoversLastValidAddressAndPreservesBlank(t *testing.T) {
	t.Run("invalid address", func(t *testing.T) {
		d, page, _ := browserStartupFixture(t)
		want := page.tab.URL
		d.navigateBrowser(page, "https://")
		engine := &testBrowserEngine{}
		d.browser.engine = engine
		page.storageProfile, page.profileScopeID = "default", "chat"
		d.preferences = app.OpenPreferences(filepath.Join(t.TempDir(), "preferences.json"), nil)
		d.setBrowserCookiePolicy(string(app.BrowserCookiesUntilExit))
		if engine.openedURL != want || !strings.HasPrefix(engine.openedProfile, "private-chat-") || page.displayedAddress() != want {
			t.Fatalf("the private guest did not get the last valid destination: %q", engine.openedURL)
		}
	})
	t.Run("explicit blank", func(t *testing.T) {
		d, page, _ := browserStartupFixture(t)
		// A profile can change before CEF acknowledges navigation to blank.
		page.pendingAddress = blankBrowserPage
		engine := &testBrowserEngine{}
		d.browser.engine = engine
		page.storageProfile, page.profileScopeID = "default", "chat"
		d.preferences = app.OpenPreferences(filepath.Join(t.TempDir(), "preferences.json"), nil)
		d.setBrowserCookiePolicy(string(app.BrowserCookiesPerChat))
		if page.tab.URL != blankBrowserPage || page.displayedAddress() != "" || engine.openedURL != "" {
			t.Fatal("switching profiles restored a webpage the user cleared")
		}
	})
}

func TestBrowserMountAfterDelayedSubmissionPreservesChatInput(t *testing.T) {
	d, page, _ := browserStartupFixture(t)
	d.browser.available = true
	d.theme, d.tr = u.NewTheme(false, nil), i18n.Translator{Locale: "en"}
	page.focusAddress = true
	var draft string
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		n.Row(ctx).Fill().Children(func() {
			n.TextInput(ctx.Key("chat"), &draft).Label("Chat").Width(250)
			n.Column(ctx.Key("sidebar")).Grow(1).Children(func() { d.browserContent(ctx, &page.tab) })
		})
	}, 800, 500)
	tester.Command("selectAll")
	tester.Type("https://new.example")
	tester.Key(0, n.KeyEnter)
	if page.pendingAddress != "https://new.example" || page.page != nil {
		t.Fatal("the address submission did not enter the delayed startup path")
	}
	if err := tester.Click("Chat"); err != nil {
		t.Fatal(err)
	}
	// Mount the Browser in the same frame tree with a headless guest placeholder.
	page.page = &b.Page{}
	tester.Frame()
	tester.Type("keep writing")
	if draft != "keep writing" {
		t.Fatalf("mounting the Browser intercepted text meant for Chat: %q", draft)
	}
}

// An accepted quit waits for all acknowledged writes, including a write started
// by another completion. A canceled attempt must not take over the next quit.
func TestApplicationQuitWaitsForDependentWritesAndHonorsCancellation(t *testing.T) {
	d := &desktop{}
	first, second := d.beginCloseWork(), d.beginCloseWork()
	request := func() {
		t.Helper()
		event := &mygo.CloseEvent{}
		d.handleApplicationClose(event)
		if !event.DefaultPrevented() {
			t.Fatal("closed while a write was pending")
		}
	}
	request()
	original := d.quitRequest
	request()
	if original != d.quitRequest {
		t.Fatal("repeated quit replaced the pending request")
	}
	first()
	followup := d.beginCloseWork()
	second()
	exits := 0
	finish := func() { exits++ }
	if d.nextCloseAttempt(finish) != nil {
		t.Fatal("quit skipped a dependent write")
	}
	followup()
	stale := d.nextCloseAttempt(finish)
	if stale == nil || d.nextCloseAttempt(finish) != nil {
		t.Fatal("completion did not coalesce quit requests")
	}
	d.cancelApplicationClose(errors.New("draft could not be saved"))
	retry := d.beginCloseWork()
	request()
	stale()
	if exits != 0 {
		t.Fatal("canceled quit closed a later session")
	}
	retry()
	next := d.nextCloseAttempt(finish)
	if next == nil {
		t.Fatal("explicit retry stayed blocked")
	}
	next()
	if exits != 1 {
		t.Fatal("retry failed to resume the quit")
	}
}

func TestBrowserGuestCloseAllowsFreshNavigation(t *testing.T) {
	d, page, key := browserStartupFixture(t)
	engine := &testBrowserEngine{}
	d.browser.engine = engine
	page.page = &b.Page{}
	page.rendererFrames = map[string]c.BrowserRendererUsage{"old": {RendererToken: "host.1"}}
	d.browser.events = []browserEvent{
		{key, page.generation, b.Event{Kind: b.GuestClosed}},
		{key, page.generation, b.Event{Kind: b.LoadStart}},
	}
	d.processBrowserEvents()
	if page.page != nil || !page.failed || page.guestAddress() != "" || len(page.rendererFrames) != 0 {
		t.Fatal("closed guest was reused or automatically reopened")
	}
	d.navigateBrowser(page, "https://new.example")
	if engine.openedURL != "https://new.example" {
		t.Fatal("new navigation did not create a guest")
	}
}

func TestBrowserTabSurvivesEditsToAnotherChatView(t *testing.T) {
	d, page, key := browserStartupFixture(t)
	before := &c.WorktreeSession{WorktreeID: key.worktree, ViewID: "other-chat"}
	after := &c.WorktreeSession{WorktreeID: key.worktree, ViewID: "other-chat"}
	d.releaseClosedBrowsers(before, after)
	if d.browser.pages[key] != page {
		t.Fatal("editing another Chat view closed the Agent's Browser tab")
	}
}

// Reopening a browser restores its own preview without enabling it on older tabs.
func TestBrowserDeviceViewportPersistsForItsTab(t *testing.T) {
	d, page, key := browserStartupFixture(t)
	legacy := page.tab
	legacy.ID = "legacy-browser"
	legacy.Viewport = c.BrowserViewport{Mode: "fill"}
	var err error
	d.data.Session, err = core.InsertWorktreeSidebarTab(d.data.Session, &legacy)
	if err != nil {
		t.Fatal(err)
	}
	d.window = &mygo.Window{}
	page.device.areaW, page.device.areaH = 780, 900
	d.toggleBrowserDeviceToolbar(page)
	d.resizeBrowserDevice(page, true, 390, true)
	viewport := page.tab.Viewport
	viewport.ScalePercent = 150
	d.setBrowserViewport(page, viewport, true)
	d.saveBrowser(page)
	saved, err := d.worktreeWrites[0].transform(d.data.Session)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	var restored c.WorktreeSession
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatal(err)
	}
	fresh := desktop{browser: browserWorktree{pages: make(map[browserKey]*browserPage)}}
	for _, item := range restored.Tabs {
		tab := item.(*c.BrowserTab)
		expected := c.BrowserViewport{Mode: "fill"}
		if tab.ID == key.tab {
			expected = c.BrowserViewport{Mode: browserDeviceMode, Width: 390, Height: 900, ScalePercent: 150}
		}
		if got := fresh.browserView(tab).tab.Viewport; got != expected {
			t.Fatalf("reopening %s showed viewport %+v, want %+v", tab.ID, got, expected)
		}
	}
}

// Switching devices must let the page use the new CSS viewport without carrying
// over magnification from the previous device.
func TestBrowserDevicePresetRestoresDefaultPageZoom(t *testing.T) {
	d, page, _ := browserStartupFixture(t)
	d.window = &mygo.Window{}
	page.device.areaW, page.device.areaH = 780, 900
	page.tab.Zoom = 1.5
	page.tab.Viewport = c.BrowserViewport{Mode: browserDeviceMode, Width: 768, Height: 1024, PresetID: "ipad-mini", ScalePercent: 200}

	d.selectBrowserDevicePreset(page, "iphone-15-pro-max")
	metrics, zoom := page.browserDeviceRenderMetrics(), page.tab.Zoom
	if metrics.Width != 430 || metrics.Height != 932 || zoom != 1 {
		t.Fatalf("selected phone uses %dx%d at page zoom %g, want 430x932 at 1", metrics.Width, metrics.Height, zoom)
	}
	if page.tab.Zoom != 1 || page.tab.Viewport.ScalePercent != 0 {
		t.Fatalf("switching devices retained the previous zoom: %+v at %g", page.tab.Viewport, page.tab.Zoom)
	}
}

// A source hint must not point the agent at code for an adjacent, unmapped element.
func TestBrowserAnnotationSourceOwnership(t *testing.T) {
	source := []byte(`{"version":3,"sources":["first.tsx","second.tsx"],"sourcesContent":["first","second"],"mappings":"AAAA,K,KCAA"}`)
	for _, tc := range []struct {
		column int
		file   string
	}{{0, "first.tsx"}, {4, "first.tsx"}, {5, ""}, {9, ""}, {10, "second.tsx"}, {80, "second.tsx"}} {
		file, _, _ := annotationMappedLine(source, 1, tc.column)
		if file != tc.file {
			t.Errorf("column %d resolved to %q, want %q", tc.column, file, tc.file)
		}
	}
	if file, _, _ := annotationMappedLine(source, 2, 0); file != "" {
		t.Fatal("unmapped line inherited a previous element's source")
	}
}

func TestBrowserAgentTargetsAndReferencesKeepTheirTabAndOwner(t *testing.T) {
	d, foreground, key := browserStartupFixture(t)
	d.resetBrowserAgents()
	req := c.BrowserAgentRequest{
		Owner: "chat", WorktreeID: key.worktree, ViewID: d.data.Session.ViewID,
		Tool: "browser_snapshot", LocalChat: true, SelectedTabID: foreground.tab.ID,
	}
	front, err := d.reserveBrowserAgentTab(req, browserAgentArguments{}, false)
	if err != nil || front.key != key {
		t.Fatalf("default observation missed the selected tab: %+v, %v", front, err)
	}
	front.referenceVersion, front.busy = "foreground", false
	back, err := d.reserveBrowserAgentTab(req, browserAgentArguments{TabID: "background"}, false)
	if err != nil || back == front {
		t.Fatalf("explicit observation missed the background tab: %+v, %v", back, err)
	}
	back.referenceVersion, back.busy = "background", false
	req.Tool = "browser_click"
	ref := browserAgentArguments{Ref: "@ebackground.1"}
	got, err := d.reserveBrowserAgentTab(req, ref, false)
	if err != nil || got != back {
		t.Fatalf("click followed the selection instead of its reference: %+v, %v", got, err)
	}
	back.busy = false
	ref.TabID = front.key.tab
	if _, err := d.reserveBrowserAgentTab(req, ref, false); err == nil {
		t.Fatal("a click accepted an element reference from another tab")
	}
	ref.TabID = back.key.tab
	req.Owner, req.ConnectionID, req.RemoteNetwork, req.LocalChat = "remote-chat", "ssh-connection", true, false
	if _, err := d.reserveBrowserAgentTab(req, ref, false); err == nil {
		t.Fatal("a remote Chat acquired a local Chat's element reference")
	}
	req.Tool = "browser_snapshot"
	if _, err := d.reserveBrowserAgentTab(req, browserAgentArguments{TabID: front.key.tab}, false); err == nil {
		t.Fatal("a remote Chat acquired a local Chat's page by ID")
	}
}

func TestSSHBrowserHistoryRejectsReleasedForward(t *testing.T) {
	active := c.SSHPortForward{ID: "new-forward", LocalPort: 54001}
	remote := &browserPage{
		remoteGuest: true, sshForward: active, retiredForwardPorts: map[int]bool{53001: true},
	}
	for _, address := range []string{"http://127.0.0.1:53001/service", "http://localhost:54001/service"} {
		if _, err := remote.browserHistoryForward(address, "back"); !errors.Is(err, errBrowserHistoryForward) {
			t.Fatalf("expired or unauthorized history entry %q was admitted: %v", address, err)
		}
	}
	if forward, err := remote.browserHistoryForward("http://127.0.0.1:54001/service", "back"); err != nil || forward != active {
		t.Fatalf("live SSH history entry was unavailable: %+v, %v", forward, err)
	}
	remote.retiredForwardPorts[54001] = true
	if _, err := remote.browserHistoryForward("http://127.0.0.1:54001/service", "forward"); !errors.Is(err, errBrowserHistoryForward) {
		t.Fatal("a recycled port could lead to the wrong remote service")
	}
	if forward, err := remote.browserHistoryForward("http://127.0.0.1:54001/service", "reload"); err != nil || forward != active {
		t.Fatalf("the current entry could not reload its live forward: %+v, %v", forward, err)
	}
	if forward, err := remote.browserHistoryForward("https://example.com/", "back"); err != nil || forward.ID != "" {
		t.Fatalf("ordinary SSH history was incorrectly rejected: %+v, %v", forward, err)
	}
}

func TestBrowserAgentDiagnosticsPreserveFailureURLWithoutCredentials(t *testing.T) {
	state := browserAgentEvents{}
	state.applyDiagnostic(decodeBrowserAgentDiagnostic(`{"method":"Network.requestWillBeSent","params":{"requestId":"one","request":{"url":"https://user:password@example.com/api?token=secret"}}}`))
	state.applyDiagnostic(decodeBrowserAgentDiagnostic(`{"method":"Network.loadingFailed","params":{"requestId":"one","errorText":"net::ERR_CONNECTION_RESET"}}`))
	if len(state.diagnostics) != 1 || state.diagnostics[0].URL != "https://example.com/api" ||
		state.diagnostics[0].Message != "net::ERR_CONNECTION_RESET" || len(state.requests) != 0 {
		t.Fatalf("diagnostics lost the request association or exposed credentials: %+v", state.diagnostics)
	}
}
