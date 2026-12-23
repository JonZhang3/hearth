package main

import (
	"slices"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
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

// A link opened from an SSH Agent's page stays in that page's session, which
// lasts until the last of their Tabs closes, and stays out of reach of an
// Agent on this computer.
func TestRemotePopupSharesItsOpenersSession(t *testing.T) {
	t.Parallel()
	engine := &profileEngine{}
	d := &desktop{}
	d.browser.engine = engine
	d.browser.pages = map[browserKey]*browserPage{}
	openerKey := browserKey{"w", "opener"}
	opener := &browserPage{tab: c.BrowserTab{ViewTabBase: c.ViewTabBase{ID: "opener"}, WorktreeID: "w", ProfileID: "private"}, remoteGuest: true}
	d.browser.pages[openerKey] = opener
	profile := d.browserProfileBase(openerKey, opener)
	tab := newBrowserTab("w", blankBrowserPage, opener.tab.ProfileID)
	popupKey := browserKey{"w", tab.ID}
	popup := d.openRemoteWindow(opener, tab, "http://localhost:4100/next")
	if popup.guestAddress() != "http://localhost:4100/next" || !popup.remoteGuest || d.browserProfileBase(popupKey, popup) != profile {
		t.Fatalf("the window left its opener's session: %+v", popup)
	}
	if _, err := d.reserveBrowserAgentTab(c.BrowserAgentRequest{Owner: "chat", WorktreeID: "w", ViewID: "view", LocalChat: true},
		browserAgentArguments{TabID: popupKey.tab}, false); err == nil {
		t.Fatal("a local Agent took a page of the SSH host")
	}
	d.releaseBrowserPage(openerKey, opener)
	if slices.Contains(engine.released, profile) {
		t.Fatal("closing the opener signed its window out")
	}
	d.releaseBrowserPage(popupKey, popup)
	if !slices.Contains(engine.released, profile) {
		t.Fatal("the session outlived its last Tab")
	}
}

// Each SSH host answers to localhost, so its pages must not share cookies with
// this computer's or another host's, and must never open without its network.
func TestHostPagesKeepTheirOwnStorage(t *testing.T) {
	t.Parallel()
	d := &desktop{data: &app.ActivatedProjects{}}
	for _, id := range []string{"", "a", "b"} {
		worktree := c.Worktree{ID: "local"}
		project := c.ProjectWithWorktrees{}
		if id != "" {
			binding := "binding-" + id
			worktree = c.Worktree{ID: "on-" + id, BindingID: &binding}
			project.HostBindings = &[]c.ProjectHostBinding{{ID: binding, Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &id}}}
		}
		project.Worktrees = []c.Worktree{worktree}
		d.data.Projects = append(d.data.Projects, project)
	}
	missing := "gone"
	d.data.Projects = append(d.data.Projects, c.ProjectWithWorktrees{Worktrees: []c.Worktree{{ID: "unbound", BindingID: &missing}}})
	base := func(worktree string) string {
		return d.browserProfileBase(browserKey{worktree, "tab"}, &browserPage{tab: *newBrowserTab(worktree, "http://localhost:3000", "default")})
	}
	if local, a, b := base("local"), base("on-a"), base("on-b"); local == a || a == b || local == b {
		t.Fatalf("hosts share cookies: %s, %s, %s", local, a, b)
	}
	if _, err := d.browserGuestProfile(browserKey{"unbound", "tab"}, &browserPage{tab: *newBrowserTab("unbound", "http://localhost:3000", "default")}); err == nil {
		t.Fatal("a page whose host is unknown would load from this computer")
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

// Marks made on a page go to the view's agent Terminal only when the view is
// one. In a Chat's view, or on the new-chat page, they belong to the Composer;
// naming a Terminal there would send them to one that does not exist.
func TestOnlyAgentTerminalViewsNameATerminal(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"worktree", "chat-thread"} {
		if tab, ok := (&c.ChatView{ViewID: id}).TerminalViewTab(); ok || tab != "" {
			t.Fatalf("view %q named Terminal %q", id, tab)
		}
	}
	if tab, ok := (&c.ChatView{ViewID: c.TerminalChatKey("tab")}).TerminalViewTab(); !ok || tab != "tab" {
		t.Fatalf("an agent Terminal's view lost its Terminal: %q", tab)
	}
}
