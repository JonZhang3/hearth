package main

import (
	"slices"
	"testing"

	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

type profileEngine struct {
	b.Engine
	released []string
}

func (e *profileEngine) ReleasePrivateProfile(profile string) {
	e.released = append(e.released, profile)
}

// A link opened from a private page stays signed in: both Tabs use one
// in-memory profile, which lasts until the last of them closes.
func TestPrivatePopupSharesItsOpenersProfile(t *testing.T) {
	t.Parallel()
	engine := &profileEngine{}
	d := &desktop{}
	d.browser.engine = engine
	d.browser.pages = map[browserKey]*browserPage{}
	open := func(id string) (browserKey, *browserPage) {
		key := browserKey{"w", id}
		page := &browserPage{tab: c.BrowserTab{ViewTabBase: c.ViewTabBase{ID: id}, WorktreeID: "w", ProfileID: "private"}}
		d.browser.pages[key] = page
		return key, page
	}
	openerKey, opener := open("opener")
	profile := d.browserProfileBase(openerKey, opener)
	popupKey := browserKey{"w", "popup"}
	d.sharePrivateProfile(opener, popupKey)
	_, popup := open("popup")
	if got := d.browserProfileBase(popupKey, popup); got != profile {
		t.Fatalf("the popup lost its opener's session: %s, want %s", got, profile)
	}
	unrelatedKey, unrelated := open("unrelated")
	if d.browserProfileBase(unrelatedKey, unrelated) == profile {
		t.Fatal("an unrelated private Tab gained the session")
	}
	d.releasePrivateProfile(openerKey)
	delete(d.browser.pages, openerKey)
	if len(engine.released) != 0 {
		t.Fatal("closing the opener signed its popup out")
	}
	d.releasePrivateProfile(popupKey)
	if !slices.Equal(engine.released, []string{profile}) {
		t.Fatalf("the private session outlived its last Tab: %v", engine.released)
	}
}

// A link opened from a page on an SSH host stays in that page's network and
// session, which last until the last of their Tabs closes. Elsewhere its
// address would reach this computer instead of the host.
func TestRemotePopupSharesItsOpenersNetwork(t *testing.T) {
	t.Parallel()
	proxy, err := b.NewRemoteProxy()
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	engine := &profileEngine{}
	d := &desktop{}
	d.browser.engine = engine
	d.browser.pages = map[browserKey]*browserPage{}
	openerKey := browserKey{"w", "opener"}
	forward := c.SSHPortForward{ID: "forward", LocalPort: 4100}
	opener := &browserPage{tab: c.BrowserTab{ViewTabBase: c.ViewTabBase{ID: "opener"}, WorktreeID: "w", ProfileID: "private"},
		remoteGuest: true, remoteProxy: proxy, sshForward: forward}
	d.browser.pages[openerKey] = opener
	window := func(address string) (browserKey, *browserPage) {
		tab := newBrowserTab("w", blankBrowserPage, opener.tab.ProfileID)
		return browserKey{"w", tab.ID}, d.shareRemoteNetwork(opener, tab, address)
	}
	popupKey, popup := window("http://127.0.0.1:4100/next")
	if popup.guestAddress() != "http://127.0.0.1:4100/next" || popup.sshForward != forward || d.browserProfileBase(popupKey, popup) != proxy.Profile() {
		t.Fatalf("the window left its opener's network: %+v", popup)
	}
	if _, other := window("http://127.0.0.1:9000/"); other.sshForward.ID != "" {
		t.Fatal("a link to this computer's own port gained a forward")
	} else {
		d.releaseBrowserPage(browserKey{"w", other.tab.ID}, other)
	}
	if _, err := d.reserveBrowserAgentTab(c.BrowserAgentRequest{Owner: "chat", WorktreeID: "w", ViewID: "view", LocalChat: true},
		browserAgentArguments{TabID: popupKey.tab}, false); err == nil {
		t.Fatal("a local Agent took a page of the SSH host")
	}
	// Removing the shared forward here would need a Runtime, and panic.
	d.releaseBrowserPage(openerKey, opener)
	if slices.Contains(engine.released, proxy.Profile()) || popup.sshForward != forward {
		t.Fatal("closing the opener cut its window off")
	}
	popup.sshForward = c.SSHPortForward{}
	d.releaseBrowserPage(popupKey, popup)
	if !slices.Contains(engine.released, proxy.Profile()) {
		t.Fatal("the session outlived its last Tab")
	}
}

// Agents of one view take turns on its Tabs, but never interrupt a running
// operation, reach another view's Tab, or close a Tab another Agent opened.
func TestAgentsTakeTurnsOnATab(t *testing.T) {
	t.Parallel()
	d := &desktop{}
	d.browser.pages = map[browserKey]*browserPage{}
	d.browser.agents = map[string]*browserAgentLease{}
	request := func(owner, view string) c.BrowserAgentRequest {
		return c.BrowserAgentRequest{Owner: owner, WorktreeID: "w", ViewID: view, LocalChat: true, Tool: "browser_snapshot"}
	}
	chat, terminal := request("chat", "view"), request("terminal", "view")
	first, err := d.reserveBrowserAgentTab(chat, browserAgentArguments{}, true)
	if err != nil {
		t.Fatal(err)
	}
	args := browserAgentArguments{TabID: first.key.tab}
	if _, err := d.reserveBrowserAgentTab(terminal, args, false); err == nil {
		t.Fatal("an Agent interrupted another's running operation")
	}
	first.busy = false
	if _, err := d.reserveBrowserAgentTab(request("other", "elsewhere"), args, false); err == nil {
		t.Fatal("an Agent took a Tab of another view")
	}
	second, err := d.reserveBrowserAgentTab(terminal, args, false)
	if err != nil {
		t.Fatalf("an idle Agent locked the Tab: %v", err)
	}
	if d.browser.agents[first.id] != nil || !second.existingTab {
		t.Fatal("the Tab has two owners, or its new user may close it")
	}
	second.busy = false
	again, err := d.reserveBrowserAgentTab(chat, args, false)
	if err != nil || again.existingTab {
		t.Fatalf("the Agent that opened the Tab could not take it back: %+v, %v", again, err)
	}
	again.busy = false
	third, err := d.reserveBrowserAgentTab(terminal, args, false)
	if err != nil {
		t.Fatal(err)
	}
	third.busy = false
	d.releaseBrowserAgentLease(third)
	d.returnBrowserAgentTab(third)
	held, err := d.reserveBrowserAgentTab(chat, args, false)
	if err != nil || held.existingTab || len(d.browser.agents) != 1 {
		t.Fatalf("the Tab did not return to the Agent that opened it: %+v, %v", held, err)
	}
}

// Warming starts the engine before any page needs it, but never once a quit
// has begun: teardown would then run beside an engine it did not account for.
func TestBrowserWarmupStopsAtQuit(t *testing.T) {
	t.Parallel()
	for _, quitting := range []bool{false, true} {
		d := &desktop{}
		d.browser.warming = true
		if quitting {
			d.quitRequest = &desktopQuitRequest{}
		}
		started := false
		d.finishBrowserPreparation("root", nil, func(string) (b.Engine, error) {
			started = true
			return &profileEngine{}, nil
		})
		if started == quitting || (d.browser.engine != nil) == quitting {
			t.Fatalf("quitting %v: started %v", quitting, started)
		}
	}
}

// A failed warm-up nobody asked for must not turn links and Agent browsing
// off, unless the engine can no longer start in this process.
func TestFailedBrowserWarmupKeepsLinksAvailable(t *testing.T) {
	t.Parallel()
	for _, failure := range []error{b.ErrUnavailable, b.ErrRestartRequired} {
		d := &desktop{}
		d.browser.available, d.browser.warming = true, true
		d.finishBrowserPreparation("root", nil, func(string) (b.Engine, error) { return nil, failure })
		if want := failure == b.ErrUnavailable; d.browser.canOpenLinks() != want {
			t.Fatalf("%v: links available %v, want %v", failure, !want, want)
		}
		if !d.requestBrowserWarmup() {
			t.Fatalf("%v: warm-up would repeat", failure)
		}
	}
}
