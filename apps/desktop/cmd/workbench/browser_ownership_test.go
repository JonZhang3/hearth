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
