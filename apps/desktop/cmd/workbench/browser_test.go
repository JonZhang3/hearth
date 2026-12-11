package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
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
			d.beginQuit()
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
				if downloadCtx.Err() != nil || !d.downloads.downloading() {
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
			d.beginQuit()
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
			d.beginQuit()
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
	d.beginQuit()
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
	d.beginQuit()
	d.handleApplicationClose(lastClose)
	if lastClose.DefaultPrevented() {
		t.Fatal("quit stayed blocked after Terminals were stopped")
	}
}

// The main window's close button is not a quit: closing it must keep the app,
// its Runtime and Terminals running, and must not start the quit barrier.
// Without a Dock to show it again (Windows, Linux), a hidden window would
// leave the app running unreachable, so there the close button quits.
func TestMainWindowCloseButtonKeepsApplicationRunning(t *testing.T) {
	hides := closeButtonHidesWindow
	t.Cleanup(func() { closeButtonHidesWindow = hides })

	closeButtonHidesWindow = true
	d := &desktop{}
	event := &mygo.CloseEvent{}
	d.handleApplicationClose(event)
	if !event.DefaultPrevented() || d.quitRequest != nil {
		t.Fatal("the close button quit the application")
	}

	closeButtonHidesWindow = false
	d = &desktop{closeOperations: 1}
	event = &mygo.CloseEvent{}
	d.handleApplicationClose(event)
	if d.quitRequest == nil || !d.quitRequest.waiting {
		t.Fatal("the close button hid the only window without a Dock to show it")
	}
}

// A quit canceled before the window saw it must not stay pending, or the
// next close button click would quit instead of hiding the window.
func TestQuitCanceledBeforeCloseLetsCloseButtonHideAgain(t *testing.T) {
	hides := closeButtonHidesWindow
	t.Cleanup(func() { closeButtonHidesWindow = hides })
	closeButtonHidesWindow = true

	d := &desktop{closeOperations: 1}
	d.beginQuit()
	d.dropUnstartedQuit()
	event := &mygo.CloseEvent{}
	d.handleApplicationClose(event)
	if !event.DefaultPrevented() || d.quitRequest != nil {
		t.Fatal("a canceled quit made the close button quit")
	}

	d.beginQuit()
	d.handleApplicationClose(&mygo.CloseEvent{})
	d.dropUnstartedQuit()
	if d.quitRequest == nil {
		t.Fatal("a quit waiting on pending work was dropped")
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
		d.beginQuit()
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

func TestBrowserTabSurvivesEditsToAnotherChatView(t *testing.T) {
	d, page, key := browserStartupFixture(t)
	before := &c.WorktreeSession{WorktreeID: key.worktree, ViewID: "other-chat"}
	after := &c.WorktreeSession{WorktreeID: key.worktree, ViewID: "other-chat"}
	d.releaseClosedBrowsers(before, after)
	if d.browser.pages[key] != page {
		t.Fatal("editing another Chat view closed the Agent's Browser tab")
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

// A status the Agent's operation outlives must not come back once it ended:
// a file chooser closed during a page read would otherwise tell the user the
// Agent still waits for a file.
func TestBrowserAgentStatusEndedOutOfOrderDoesNotReturn(t *testing.T) {
	page := &browserPage{}
	choose := &browserAgentStatus{status: "choose_file", shown: true}
	page.agentStatus = choose
	read := &browserAgentStatus{status: "read", shown: true, outer: choose}
	page.agentStatus = read

	page.endAgentStatus(choose)
	if page.agentStatus != read {
		t.Fatal("ending a covered status replaced the one shown")
	}
	page.endAgentStatus(read)
	if page.agentStatus != nil {
		t.Fatalf("the page still shows %q after every operation ended", page.agentStatus.status)
	}
}

// An Agent must name the element it selects in; a missing ref has to say so
// instead of failing later as a stale or missing page.
func TestBrowserSelectRequiresRef(t *testing.T) {
	value := "b"
	err := validateBrowserAgentTarget(c.BrowserAgentRequest{Tool: "browser_select", LocalChat: true}, browserAgentArguments{TabID: "tab", Value: &value})
	if err == nil || !strings.Contains(err.Error(), "ref") {
		t.Fatalf("select without a ref passed validation: %v", err)
	}
}
