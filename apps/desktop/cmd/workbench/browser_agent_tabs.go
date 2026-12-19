package main

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

func validateBrowserAgentTarget(req c.BrowserAgentRequest, args browserAgentArguments) error {
	switch req.Tool {
	case "browser_dialog":
		if args.Wait != nil || args.Scope != "" {
			return errors.New("wait and scope_ref apply only to snapshots and screenshots")
		}
	case "browser_open":
		switch args.Action {
		case "new":
			if args.TabID != "" {
				return errors.New("new creates a tab and does not accept tab_id")
			}
		case "navigate":
			if args.TabID != "" {
				return nil
			}
			return errors.New("navigate requires tab_id")
		case "back", "forward", "reload":
			if args.TabID == "" || args.URL != "" {
				return errors.New("History actions require tab_id and do not accept url")
			}
		default:
			return errors.New("Specify a browser_open action")
		}
	case "browser_files":
		if !req.LocalChat {
			return errors.New("Browser transfers are available to local Chats")
		}
		fallthrough
	case "browser_inspect", "browser_accept_dialog", "browser_cancel_dialog", "browser_fill_dialog":
		if args.TabID == "" {
			return errors.New("Specify tab_id from browser_tabs")
		}
	case "browser_select":
		if args.Value == nil {
			return errors.New("select requires an explicit option value")
		}
		if args.Ref == "" {
			return errors.New("Specify an element ref from browser_observe")
		}
	case "browser_tabs":
		switch args.Action {
		case "", "list":
		case "close":
			if args.TabID == "" {
				return errors.New("close requires tab_id")
			}
		default:
			return errors.New("Specify list or close")
		}
	case "browser_click", "browser_hover", "browser_type", "browser_fill", "browser_check", "browser_uncheck":
		if args.Ref == "" {
			return errors.New("Specify an element ref from browser_observe")
		}
	case "browser_press":
		// A key without a ref goes to the focused element. Name the page so
		// it cannot reach a tab the Agent used earlier.
		if args.Ref == "" && args.TabID == "" {
			return errors.New("Specify ref, or tab_id to press a key on the focused element")
		}
	}
	return nil
}

// closeBrowserAgentTab closes a tab the requesting Agent opened, also while
// another Agent of the view holds it idle. Tabs the user opened stay under the
// user's control.
func (d *desktop) closeBrowserAgentTab(ctx context.Context, req c.BrowserAgentRequest, tab string) (c.BrowserAgentResult, error) {
	key := browserKey{req.WorktreeID, tab}
	removed, err := browserOnMain(ctx, func() (<-chan error, error) {
		for _, lease := range d.browser.agents {
			if lease.key != key || lease.openedBy != req.Owner || lease.connection != req.ConnectionID || lease.view != req.ViewID {
				continue
			}
			if lease.busy {
				return nil, errors.New("A browser operation is already running in this tab")
			}
			return d.removeBrowserAgentTab(key, req.ViewID), nil
		}
		return nil, errors.New("Only a tab opened with browser_open new can be closed")
	})
	if err != nil {
		return c.BrowserAgentResult{}, err
	}
	// Report the durable removal, not the request to remove.
	select {
	case err := <-removed:
		if err != nil {
			return c.BrowserAgentResult{}, err
		}
		return browserJSONResult(map[string]any{"tab_id": tab, "closed": true}), nil
	case <-ctx.Done():
		return c.BrowserAgentResult{}, ctx.Err()
	}
}

// removeBrowserAgentTab retires an Agent's tab and removes it from the view
// that owns it, which need not be the presented view. The returned channel
// receives the Runtime's result.
func (d *desktop) removeBrowserAgentTab(key browserKey, view string) <-chan error {
	result := make(chan error, 1)
	if !d.beginClosingBrowserTab(key) {
		result <- errors.New("The tab is already closing")
		return result
	}
	if page := d.browser.pages[key]; page != nil {
		d.releaseBrowserPage(key, page)
	}
	input := c.BrowserAgentTabInput{WorktreeID: key.worktree, ViewID: view, TabID: key.tab, Close: true}
	var failure error
	d.enqueueWorktreeOperation(key.worktree, func(ctx context.Context) (*c.ChatView, error) {
		var removed c.BrowserTab
		session, err := d.browserAgentViewSession(ctx, input, &removed)
		failure = err
		return session, nil
	}, func(err error) {
		delete(d.browser.closingTabs, key)
		result <- errors.Join(failure, err)
	})
	return result
}

func (lease *browserAgentLease) belongsTo(req c.BrowserAgentRequest) bool {
	return lease.owner == req.Owner && lease.connection == req.ConnectionID &&
		lease.key.worktree == req.WorktreeID && lease.view == req.ViewID
}

func (d *desktop) listBrowserAgentTabs(req c.BrowserAgentRequest) c.BrowserAgentResult {
	tabs := make([]c.BrowserAgentTab, 0)
	if req.LocalChat {
		tabs = append(tabs, req.Tabs...)
	} else {
		for _, lease := range d.browser.agents {
			if lease.belongsTo(req) && !lease.existingTab {
				tabs = append(tabs, c.BrowserAgentTab{ID: lease.key.tab})
			}
		}
	}
	tabs = slices.DeleteFunc(tabs, func(tab c.BrowserAgentTab) bool {
		key := browserKey{req.WorktreeID, tab.ID}
		page := d.browser.pages[key]
		return d.browser.closingTabs[key] || !req.LocalChat && page == nil ||
			req.LocalChat && page != nil && page.remoteGuest
	})
	for i := range tabs {
		if page := d.browser.pages[browserKey{req.WorktreeID, tabs[i].ID}]; page != nil {
			tabs[i].Title, tabs[i].URL = page.tab.Title, page.tab.URL
			if !req.LocalChat {
				tabs[i].Selected = d.browserActive(browserKey{req.WorktreeID, tabs[i].ID})
			}
		}
	}
	if !req.LocalChat {
		slices.SortFunc(tabs, func(a, b c.BrowserAgentTab) int { return strings.Compare(a.ID, b.ID) })
	}
	return browserJSONResult(map[string]any{"tabs": tabs})
}

func (d *desktop) reserveBrowserAgentTab(req c.BrowserAgentRequest, args browserAgentArguments, create bool) (*browserAgentLease, error) {
	ref := args.Ref
	if ref == "" {
		ref = args.Scope
	}
	if ref == "" && args.Wait != nil {
		ref = args.Wait.Ref
	}
	target := args.TabID
	if !create && target == "" && ref == "" && args.Since == "" &&
		browserAgentReadsOnly(req.Tool) {
		target = req.SelectedTabID
	}
	version, _, _ := strings.Cut(ref, ".")
	var chosen *browserAgentLease
	if !create {
		for _, lease := range d.browser.agents {
			if !lease.belongsTo(req) || target != "" && target != lease.key.tab ||
				ref != "" && version != "@e"+lease.referenceVersion ||
				args.Since != "" && target == "" && ref == "" && args.Since != lease.snapshotID {
				continue
			}
			if chosen == nil || lease.lastUse > chosen.lastUse {
				chosen = lease
			}
		}
		if chosen == nil && ref != "" {
			return nil, errors.New("stale_ref: take a new snapshot of the intended tab")
		}
	}
	if chosen == nil {
		switch {
		case create:
			target = uuid.NewString()
		case target == "":
			return nil, errors.New("No browser page is selected. Use browser_tabs or browser_open")
		case !req.LocalChat:
			return nil, errors.New("Browser tab is unavailable")
		}
		key := browserKey{req.WorktreeID, target}
		if page := d.browser.pages[key]; page != nil && page.remoteGuest {
			// Its network belongs to the SSH session it was opened from.
			return nil, errors.New("Browser tab is already attached to another browser session")
		}
		chosen = &browserAgentLease{
			id: uuid.NewString(), owner: req.Owner, view: req.ViewID, connection: req.ConnectionID,
			key: key, existingTab: !create,
		}
		if create {
			chosen.openedBy = req.Owner
		}
		for _, current := range d.browser.agents {
			if current.key == key {
				if err := d.takeOverBrowserAgentTab(current, chosen); err != nil {
					return nil, err
				}
				break
			}
		}
		d.browser.agents[chosen.id] = chosen
	}
	if chosen.busy {
		return nil, errors.New("A browser operation is already running in this tab")
	}
	d.browser.agentUse++
	chosen.lastUse, chosen.busy = d.browser.agentUse, true
	return chosen, nil
}

// takeOverBrowserAgentTab ends another local Agent's idle lease on a tab of the
// same view. A lease outlives the calls that use it, so waiting for its owner
// would lock the tab. The owner's refs go stale, so it must observe the page
// again before acting on it.
func (d *desktop) takeOverBrowserAgentTab(current, next *browserAgentLease) error {
	page := d.browser.pages[current.key]
	if current.connection != next.connection || current.view != next.view || page != nil && page.remoteGuest {
		return errors.New("Browser tab is already attached to another browser session")
	}
	if current.busy {
		return errors.New("A browser operation is already running in this tab")
	}
	next.openedBy = current.openedBy
	next.existingTab = next.openedBy != next.owner
	next.keepDialog(current)
	if page != nil {
		d.saveBrowser(page)
	}
	d.releaseBrowserAgentLease(current)
	return nil
}

// returnBrowserAgentTab gives a tab back to the Agent that opened it once the
// Agent that took it over is done, so its opener can still close it.
func (d *desktop) returnBrowserAgentTab(released *browserAgentLease) {
	if released.openedBy == "" || released.openedBy == released.owner || d.browser.closingTabs[released.key] {
		return
	}
	lease := &browserAgentLease{
		id: uuid.NewString(), owner: released.openedBy, openedBy: released.openedBy, view: released.view,
		connection: released.connection, key: released.key,
	}
	lease.keepDialog(released)
	d.browser.agents[lease.id] = lease
}

// keepDialog carries an open dialog over to the tab's next lease: it blocks
// the page from reporting it again.
func (lease *browserAgentLease) keepDialog(previous *browserAgentLease) {
	if previous.events.dialog != nil {
		lease.events.enabled, lease.events.dialog = previous.events.enabled, previous.events.dialog
	}
}

type browserAgentNavigationHistory struct {
	CurrentIndex int
	Entries      []struct {
		ID  int
		URL string
	}
}

func (d *desktop) browserAgentHistory(ctx context.Context, lease *browserAgentLease, epoch int, action string) (c.BrowserAgentResult, error) {
	var history browserAgentNavigationHistory
	if err := d.browserCDP(ctx, lease, 0, "Page.getNavigationHistory", nil, &history); err != nil {
		return c.BrowserAgentResult{}, err
	}
	target := history.CurrentIndex
	if target < 0 || target >= len(history.Entries) {
		return c.BrowserAgentResult{}, errors.New("Browser navigation history is unavailable")
	}
	method := "Page.reload"
	var params any
	if action != "reload" {
		if action == "back" {
			target--
		} else {
			target++
		}
		if target < 0 || target >= len(history.Entries) {
			return c.BrowserAgentResult{}, errors.New("There is no entry in that direction")
		}
		method, params = "Page.navigateToHistoryEntry", map[string]any{"entryId": history.Entries[target].ID}
	}
	if err := d.checkBrowserHistoryForward(ctx, lease, history.Entries[target].URL, action); err != nil {
		return c.BrowserAgentResult{}, err
	}
	_, err := d.browserAgentWorld(ctx, lease)
	if err != nil {
		return c.BrowserAgentResult{}, err
	}
	before, err := browserOnMain(ctx, func() (string, error) { return lease.document, nil })
	if err != nil {
		return c.BrowserAgentResult{}, err
	}
	if err := d.browserCDP(ctx, lease, epoch, method, params, nil); err != nil {
		return c.BrowserAgentResult{}, err
	}
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var page struct {
		Title, URL string
		Ready      bool
	}
	err = browserPoll(wait, func() bool {
		if _, err := d.browserAgentEvaluate(wait, lease, 0, "ready", nil, &page); err != nil || !page.Ready {
			return false
		}
		if action == "reload" {
			loader, _ := browserOnMain(wait, func() (string, error) { return lease.document, nil })
			return loader != before
		}
		var current browserAgentNavigationHistory
		return page.URL == history.Entries[target].URL &&
			d.browserCDP(wait, lease, 0, "Page.getNavigationHistory", nil, &current) == nil &&
			current.CurrentIndex == target && target < len(current.Entries) &&
			current.Entries[target].ID == history.Entries[target].ID
	})
	if err != nil {
		return c.BrowserAgentResult{}, errBrowserOutcomeUnknown
	}
	return browserJSONResult(map[string]any{"tab_id": lease.key.tab, "title": page.Title, "url": page.URL}), nil
}

var errBrowserHistoryForward = errors.New("The SSH forward for this history entry is unavailable. Navigate explicitly to the original remote URL")

func (d *desktop) checkBrowserHistoryForward(ctx context.Context, lease *browserAgentLease, address, action string) error {
	current, err := browserOnMain(ctx, func() (c.SSHPortForward, error) {
		page := d.browser.pages[lease.key]
		if page == nil || d.browser.agents[lease.id] != lease {
			return c.SSHPortForward{}, errBrowserPageUnavailable
		}
		return page.browserHistoryForward(address, action)
	})
	if err != nil || current.ID == "" {
		return err
	}
	var active []c.SSHPortForward
	if err := d.client.Request(ctx, "sshForward.list", struct{}{}, &active); err != nil {
		return err
	}
	if !slices.Contains(active, current) {
		return errBrowserHistoryForward
	}
	return nil
}

func (page *browserPage) browserHistoryForward(address, action string) (c.SSHPortForward, error) {
	if !page.remoteGuest {
		return c.SSHPortForward{}, nil
	}
	target, err := url.Parse(address)
	if err != nil {
		return c.SSHPortForward{}, errBrowserHistoryForward
	}
	host := strings.TrimSuffix(strings.ToLower(target.Hostname()), ".")
	ip := net.ParseIP(host)
	if host != "localhost" && !strings.HasSuffix(host, ".localhost") &&
		(ip == nil || !ip.IsLoopback() && !ip.IsUnspecified()) {
		return c.SSHPortForward{}, nil
	}
	current := page.sshForward
	// Chromium stores the rewritten loopback URL. If a listener port has
	// been recycled, an older entry can designate a different remote target.
	if host != "127.0.0.1" || current.ID == "" || target.Port() != strconv.Itoa(current.LocalPort) ||
		action != "reload" && page.retiredForwardPorts[current.LocalPort] {
		return c.SSHPortForward{}, errBrowserHistoryForward
	}
	return current, nil
}
