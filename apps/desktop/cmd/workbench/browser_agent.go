package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	"github.com/google/uuid"
)

const maxBrowserSnapshotBytes = 24 << 10

var errBrowserPageUnavailable = errors.New("Browser page is unavailable")
var errBrowserOutcomeUnknown = errors.New("Browser action was submitted; observe the page before trying again")
var errBrowserActionDialogOpened = errors.New("Browser action opened a JavaScript dialog")
var errBrowserDialogOpen = errors.New("A JavaScript dialog is open. Read it with browser_observe format dialog, then accept or cancel it")

const browserPageClosedMessage = "Browser page closed"

// browserAgentReply routes one DevTools reply to its caller. owner names the
// Agent lease that issued it, or is empty for other page features.
type browserAgentReply struct {
	ch    chan b.Event
	page  *browserPage
	owner string
}

type browserAgentLease struct {
	lastTitle, lastURL string
	lastTruncated      bool
	connection, id     string
	lastUse            uint64
	key                browserKey
	view, owner        string
	epoch, generation  int
	busy, existingTab  bool
	// openedBy is the Agent that opened the tab, which alone may close it.
	openedBy string
	// revealedTurn names the turn that last showed this tab in its view.
	revealedTurn                string
	contextID                   int
	document, snapshotID, scope string
	referenceVersion            string
	items                       []browserAgentItem
	refs                        map[int]struct{}
	events                      browserAgentEvents
}

type browserAgentItem struct {
	ID               int             `json:"id"`
	Role             string          `json:"role"`
	Text             string          `json:"text,omitempty"`
	Area             string          `json:"area,omitempty"`
	Disabled         bool            `json:"disabled,omitempty"`
	Checked          string          `json:"checked,omitempty"`
	Options          json.RawMessage `json:"options,omitempty"`
	OptionsTruncated bool            `json:"optionsTruncated,omitempty"`
	Frames           []string        `json:"frames,omitempty"`
	Inaccessible     bool            `json:"inaccessible,omitempty"`
}

type browserAgentArguments struct {
	URL    string            `json:"url"`
	Action string            `json:"action"`
	TabID  string            `json:"tab_id"`
	Mode   string            `json:"mode"`
	Scope  string            `json:"scope_ref"`
	Since  string            `json:"since"`
	Ref    string            `json:"ref"`
	Text   string            `json:"text"`
	Key    string            `json:"key"`
	Value  *string           `json:"value"`
	DeltaX int               `json:"delta_x"`
	DeltaY int               `json:"delta_y"`
	Width  int               `json:"width"`
	Offset int               `json:"offset"`
	Height int               `json:"height"`
	Wait   *browserAgentWait `json:"wait"`
	Expect *struct {
		Text         string `json:"text"`
		URLChanged   bool   `json:"url_changed"`
		ElementState string `json:"element_state"`
	} `json:"expect"`
}

type browserAgentError struct{ message string }

func (e browserAgentError) Error() string { return e.message }

func browserOnMain[T any](ctx context.Context, fn func() (T, error)) (T, error) {
	type response struct {
		value T
		err   error
	}
	var admission atomic.Int32
	ch := make(chan response, 1)
	mygo.RunOnMain(func() {
		if admission.CompareAndSwap(0, 1) {
			var value T
			err := ctx.Err()
			if err == nil {
				value, err = fn()
			}
			ch <- response{value, err}
		}
	})
	select {
	case result := <-ch:
		return result.value, result.err
	case <-ctx.Done():
		if admission.CompareAndSwap(0, 2) {
			var zero T
			return zero, ctx.Err()
		}
		// A synchronous UI mutation already started. Return its result so
		// callers can dispose reservations it may have acquired.
		result := <-ch
		return result.value, result.err
	}
}

func (d *desktop) callBrowserAgent(ctx context.Context, req c.BrowserAgentRequest) c.BrowserAgentResult {
	if req.Tool == "release" {
		_, _ = browserOnMain(ctx, func() (bool, error) {
			released := false
			for _, lease := range d.browser.agents {
				if lease.connection != req.ConnectionID {
					continue
				}
				if lease.owner == req.Owner {
					d.releaseBrowserAgentLease(lease)
					d.returnBrowserAgentTab(lease)
					released = true
				} else if lease.openedBy == req.Owner {
					lease.openedBy = ""
				}
			}
			// A released SSH guest resets its tab to a blank page.
			if released && d.window != nil {
				d.window.Invalidate()
			}
			return true, nil
		})
		return c.BrowserAgentResult{}
	}

	var args browserAgentArguments
	decoder := json.NewDecoder(bytes.NewReader(req.Arguments))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&args) != nil || len(args.Text) > 16384 || req.Owner == "" || req.WorktreeID == "" || req.ViewID == "" {
		return c.BrowserAgentResult{Error: "Invalid browser arguments"}
	}
	if req.Tool == "browser_open" && (args.Action == "new" || args.Action == "navigate") {
		address, err := url.Parse(args.URL)
		if err != nil || address.User != nil || args.URL == blankBrowserPage || !validBrowserURL(args.URL) {
			return c.BrowserAgentResult{Error: "An HTTP(S) URL is required"}
		}
	}
	if args.Expect != nil {
		state := args.Expect.ElementState
		if len(args.Expect.Text) > 2048 || state != "" && state != "enabled" && state != "disabled" && state != "removed" ||
			args.Expect.Text == "" && state == "" && !args.Expect.URLChanged {
			return c.BrowserAgentResult{Error: "Invalid browser result condition"}
		}
		if state != "" && args.Ref == "" {
			return c.BrowserAgentResult{Error: "element_state requires the action's ref"}
		}
	}
	if err := validateBrowserAgentTarget(req, args); err != nil {
		return c.BrowserAgentResult{Error: err.Error()}
	}
	if req.Tool == "browser_tabs" {
		if args.Action == "close" {
			result, err := d.closeBrowserAgentTab(ctx, req, args.TabID)
			if err != nil {
				result.Error = err.Error()
			}
			return result
		}
		result, _ := browserOnMain(ctx, func() (c.BrowserAgentResult, error) { return d.listBrowserAgentTabs(req), nil })
		return result
	}
	createTab := req.Tool == "browser_open" && args.Action == "new"
	lease, err := browserOnMain(ctx, func() (*browserAgentLease, error) {
		if d.window == nil || !d.browser.canOpenLinks() || d.browser.guestStartupBlocked() {
			return nil, errors.New("Browser is unavailable")
		}
		return d.reserveBrowserAgentTab(req, args, createTab)
	})
	if err != nil {
		return c.BrowserAgentResult{Error: err.Error()}
	}
	defer mygo.RunOnMain(func() { lease.busy = false })
	// A Terminal Agent has no turns; it shows each tab once per lease.
	turn := req.TurnID
	if turn == "" {
		turn = "terminal"
	}
	create, err := browserOnMain(ctx, func() (c.BrowserAgentTabInput, error) {
		// The first page change of a turn opens the Chat's hidden right
		// Sidebar on the tab. The presented view never changes, so a user in
		// another Chat finds the page open on returning. An open Sidebar keeps
		// what the user is looking at, and reads stay in the background.
		reveal := !createTab && lease.revealedTurn != turn && browserAgentChangesPage(req.Tool, args)
		return c.BrowserAgentTabInput{WorktreeID: req.WorktreeID, ViewID: req.ViewID, TabID: lease.key.tab,
			Create: createTab, Reveal: reveal, LocalChat: req.LocalChat && !req.RemoteNetwork}, nil
	})
	if err != nil {
		if createTab {
			mygo.RunOnMain(func() { d.releaseBrowserAgentLease(lease) })
		}
		return c.BrowserAgentResult{Error: err.Error()}
	}
	tab, err := d.resolveBrowserAgentTab(ctx, create)
	if err != nil {
		mygo.RunOnMain(func() { d.releaseBrowserAgentLease(lease) })
		return c.BrowserAgentResult{Error: "Browser tab or its view is unavailable"}
	}
	if create.Create || create.Reveal {
		// Once shown, a tab the user hides stays hidden for the rest of the turn.
		mygo.RunOnMain(func() { lease.revealedTurn = turn })
	}
	var proxy *b.RemoteProxy
	if create.Create && req.RemoteNetwork {
		proxy, err = b.NewRemoteProxy()
		if err != nil {
			mygo.RunOnMain(func() { d.removeBrowserAgentTab(browserKey{req.WorktreeID, tab.ID}, req.ViewID) })
			return c.BrowserAgentResult{Error: "Could not start the SSH browser network"}
		}
	}
	result, err := d.executeBrowserAgent(ctx, lease, &tab, req, args, proxy)
	if err != nil {
		result.Error = err.Error()
	}
	return result
}

// browserAgentViewSession applies an Agent's tab change to the view that owns
// the tab. It returns that view's session only when it is the presented view;
// any other presented view did not change, and the desktop keeps presenting it.
func (d *desktop) browserAgentViewSession(ctx context.Context, input c.BrowserAgentTabInput, tab *c.BrowserTab) (*c.ChatView, error) {
	if err := d.client.Request(ctx, "chatView.browserAgentTab", input, tab); err != nil {
		return nil, err
	}
	session, _ := d.client.GetChatView(ctx, input.WorktreeID)
	if session == nil || session.ViewID != input.ViewID {
		return nil, nil
	}
	return session, nil
}

func (d *desktop) removeOrphanBrowserAgentTab(input c.BrowserAgentTabInput, tab c.BrowserTab, err error) {
	if input.Create && err == nil && tab.ID != "" {
		d.removeBrowserAgentTab(browserKey{input.WorktreeID, tab.ID}, input.ViewID)
	}
}

// browserAgentReadsOnly reports tools that only read a page. They run in the
// background and may default to the view's selected tab.
func browserAgentReadsOnly(tool string) bool {
	switch tool {
	case "browser_snapshot", "browser_text", "browser_screenshot", "browser_dialog":
		return true
	}
	return false
}

// browserAgentChangesPage reports whether a call acts on the page rather than
// only reading it.
func browserAgentChangesPage(tool string, args browserAgentArguments) bool {
	switch tool {
	case "browser_tabs":
		return false
	case "browser_inspect":
		return args.Action == "set_viewport" || args.Action == "reset_viewport"
	}
	return !browserAgentReadsOnly(tool)
}

func (d *desktop) browserAgentViewPresented(lease *browserAgentLease) bool {
	session := d.presentedChatView()
	return session != nil && session.ViewID == lease.view && session.WorktreeID == lease.key.worktree
}

func (d *desktop) resolveBrowserAgentTab(ctx context.Context, input c.BrowserAgentTabInput) (c.BrowserTab, error) {
	type resolution struct {
		tab c.BrowserTab
		err error
	}
	// Changes to a view are ordered with the desktop's own writes to it.
	if !input.Create && !input.Reveal {
		var tab c.BrowserTab
		err := d.client.Request(ctx, "chatView.browserAgentTab", input, &tab)
		return tab, err
	}
	ch := make(chan resolution, 1)
	_, err := browserOnMain(ctx, func() (bool, error) {
		var output resolution
		d.enqueueWorktreeOperation(input.WorktreeID, func(context.Context) (*c.ChatView, error) {
			if output.err = ctx.Err(); output.err != nil {
				return nil, nil
			}
			var session *c.ChatView
			session, output.err = d.browserAgentViewSession(ctx, input, &output.tab)
			return session, nil
		}, func(error) {
			// The Agent never learns the ID of a tab created after its call
			// ended, so remove it instead of leaving an orphaned blank tab.
			if ctx.Err() != nil {
				d.removeOrphanBrowserAgentTab(input, output.tab, output.err)
			}
			ch <- output
		})
		return true, nil
	})
	if err != nil {
		return c.BrowserTab{}, err
	}
	select {
	case output := <-ch:
		return output.tab, output.err
	case <-ctx.Done():
		// A result that settled before the deadline is orphaned here; a later
		// one is removed when it settles.
		select {
		case output := <-ch:
			mygo.RunOnMain(func() { d.removeOrphanBrowserAgentTab(input, output.tab, output.err) })
		default:
		}
		return c.BrowserTab{}, ctx.Err()
	}
}

func (d *desktop) executeBrowserAgent(ctx context.Context, lease *browserAgentLease, tab *c.BrowserTab, req c.BrowserAgentRequest, args browserAgentArguments, proxy *b.RemoteProxy) (c.BrowserAgentResult, error) {
	tool := req.Tool
	result := c.BrowserAgentResult{}
	_, err := browserOnMain(ctx, func() (bool, error) {
		if d.browser.agents[lease.id] != lease || d.browser.closingTabs[lease.key] {
			return false, errBrowserPageUnavailable
		}
		page := d.browserView(tab)
		if req.LocalChat && !req.RemoteNetwork {
			page.profileScopeID = req.ProfileScopeID
		}
		if lease.generation != 0 && lease.generation != int(page.generation) {
			return false, errors.New("Browser page was replaced")
		}
		lease.generation = int(page.generation)
		if req.RemoteNetwork {
			if proxy != nil && page.page == nil && page.remoteProxy == nil {
				page.remoteProxy, proxy = proxy, nil
			}
			if page.remoteProxy == nil {
				return false, errors.New("SSH browser network is unavailable")
			}
			page.remoteGuest = true
		}
		if page.agentOwner != "" && page.agentOwner != lease.id {
			return false, errors.New("A browser operation is already running in this tab")
		}
		page.agentOwner = lease.id
		if page.page != nil {
			return true, nil
		}
		address := page.guestAddress()
		if tool == "browser_open" && args.URL != "" {
			page.agentStarting = true
			address = args.URL
		} else if address == "" {
			if page.failed {
				return false, errBrowserPageUnavailable
			}
			return false, errors.New("The browser tab is empty. Use browser_open to navigate")
		}
		page.pendingAddress = address
		d.openBrowserGuest(lease.key, page, address)
		return true, nil
	})
	if proxy != nil {
		proxy.Close()
	}
	if err != nil {
		return result, err
	}
	if err := d.waitBrowserAgentGuest(ctx, lease, tool == "browser_open"); err != nil {
		return result, err
	}
	epoch, err := browserOnMain(ctx, func() (int, error) { return lease.epoch, nil })
	if err != nil {
		return result, err
	}
	if err := d.enableBrowserAgentEvents(ctx, lease, tool == "browser_open" && args.URL != ""); err != nil {
		return result, err
	}
	switch {
	case tool == "browser_open":
		status := "opening"
		switch args.Action {
		case "back", "forward", "reload":
			status = args.Action
		}
		defer d.beginBrowserAgentStatus(lease, status)()
	case tool == "browser_snapshot" || tool == "browser_text":
		defer d.beginBrowserAgentStatus(lease, "read")()
	case tool == "browser_screenshot":
		defer d.beginBrowserAgentStatus(lease, "screenshot")()
	case tool == "browser_files" && args.Action == "download":
		defer d.beginBrowserAgentStatus(lease, "download")()
	}
	if tool == "browser_open" && args.URL == "" {
		return d.browserAgentHistory(ctx, lease, epoch, args.Action)
	}
	var expectedDocument string
	if tool == "browser_open" {
		address, err := d.prepareBrowserNavigation(ctx, lease, epoch, req, args.URL)
		if err != nil {
			return result, err
		}
		args.URL = address
		var finalURL string
		defer mygo.RunOnMain(func() {
			page := d.browser.pages[lease.key]
			if page != nil && d.browser.agents[lease.id] == lease {
				page.forwardNavigating = false
				d.releaseForwardOutsidePage(page, finalURL)
			}
		})
		// Native guest creation and its first main frame are asynchronous.
		if err := browserPollAgent(ctx, func() (bool, error) {
			var tree struct{ FrameTree json.RawMessage }
			err := d.browserCDP(ctx, lease, 0, "Page.getFrameTree", nil, &tree)
			return len(tree.FrameTree) > 0, err
		}); err != nil {
			return result, err
		}
		var navigation struct {
			Error    string `json:"errorText"`
			LoaderID string
		}
		if err := d.browserCDP(ctx, lease, epoch, "Page.navigate", map[string]any{"url": args.URL}, &navigation); err != nil {
			return result, err
		}
		if navigation.Error != "" {
			return result, errors.New("Browser navigation failed")
		}
		expectedDocument = navigation.LoaderID
		var page struct {
			Title, URL string
			Ready      bool
		}
		err = browserPollAgent(ctx, func() (bool, error) {
			observed, err := d.browserAgentEvaluate(ctx, lease, 0, "ready", nil, &page)
			if err != nil || observed == 0 {
				return false, err
			}
			current, _ := browserOnMain(ctx, func() (string, error) { return lease.document, nil })
			return (expectedDocument == "" || current == expectedDocument) && page.Ready && page.URL != "" && page.URL != blankBrowserPage, nil
		})
		if browserAgentStopsPolling(err) {
			return result, err
		}
		if err != nil {
			return result, errBrowserOutcomeUnknown
		}
		finalURL = page.URL
		return browserJSONResult(map[string]any{"tab_id": lease.key.tab, "title": page.Title, "url": page.URL}), err
	}
	switch tool {
	case "browser_dialog", "browser_accept_dialog", "browser_cancel_dialog", "browser_fill_dialog":
		return d.browserAgentDialog(ctx, lease, epoch, tool, args)
	case "browser_inspect":
		return d.browserAgentInspect(ctx, lease, args)
	case "browser_files":
		if args.Action == "download" && req.RemoteNetwork {
			// The file is saved on this computer, which a remote Agent cannot read.
			return result, errors.New("Downloads are unavailable to an Agent on an SSH host")
		}
		return d.browserAgentFiles(ctx, lease, epoch, args)
	}
	if args.Wait != nil {
		// An element_gone wait validates the previous snapshot before polling
		// the document, which may already have replaced the referenced element.
		end := d.beginBrowserAgentStatus(lease, "wait")
		err := d.waitForBrowserAgentCondition(ctx, lease, *args.Wait)
		end()
		if err != nil {
			return result, err
		}
	}
	world, err := d.browserAgentWorld(ctx, lease)
	if err != nil {
		return result, err
	}
	if tool == "browser_snapshot" {
		return d.browserAgentSnapshot(ctx, lease, world, args)
	}
	if tool == "browser_text" {
		return d.browserAgentText(ctx, lease, world, args)
	}
	refLabel := args.Ref
	if tool == "browser_screenshot" {
		refLabel = args.Scope
	}
	var rect struct{ X, Y, W, H float64 }
	var ref int
	// Press without a ref goes to the element that has page focus.
	if refLabel != "" || tool != "browser_screenshot" && tool != "browser_scroll" && tool != "browser_press" {
		ref, err = d.browserAgentRef(ctx, lease, refLabel)
		if err != nil {
			return result, err
		}
		if tool == "browser_screenshot" {
			if err := d.browserEvaluate(ctx, lease, world, 0, "target", map[string]any{"ref": ref}, &rect); err != nil {
				return result, err
			}
		}
	}
	if tool == "browser_screenshot" {
		var dimensions struct {
			CSSVisualViewport struct{ PageX, PageY, ClientWidth, ClientHeight float64 }
		}
		if err := d.browserCDP(ctx, lease, 0, "Page.getLayoutMetrics", nil, &dimensions); err != nil {
			return result, err
		}
		viewport := dimensions.CSSVisualViewport
		if ref == 0 {
			rect.W, rect.H = viewport.ClientWidth, viewport.ClientHeight
		}
		longest := math.Max(rect.W, rect.H)
		if longest <= 0 {
			return result, errors.New("Show the Browser tab before capturing it")
		}
		params := map[string]any{"format": "jpeg", "quality": 65, "fromSurface": true,
			"clip": map[string]any{"x": viewport.PageX + rect.X, "y": viewport.PageY + rect.Y,
				"width": rect.W, "height": rect.H, "scale": math.Min(1, 1280/longest)}}
		var shot struct{ Data string }
		if err := d.browserCDP(ctx, lease, 0, "Hearth.captureViewport", params, &shot); err != nil {
			return result, err
		}
		result.Image, err = base64.StdEncoding.DecodeString(shot.Data)
		if err == nil && len(result.Image) == 0 {
			err = errors.New("Browser returned an empty image")
		}
		return result, err
	}
	var before struct{ URL string }
	var expectArgs map[string]any
	conditionAlreadyMet := false
	if args.Expect != nil {
		if err := d.browserEvaluate(ctx, lease, world, 0, "ready", nil, &before); err != nil {
			return result, err
		}
		expectArgs = map[string]any{
			"ref": ref, "url": before.URL, "url_changed": args.Expect.URLChanged,
			"text": args.Expect.Text, "element_state": args.Expect.ElementState,
		}
		_ = d.browserEvaluate(ctx, lease, world, 0, "expect", expectArgs, &conditionAlreadyMet)
	}

	dispatched, err := d.browserAgentInteract(ctx, lease, world, epoch, tool, args, ref)
	if err != nil {
		if errors.Is(err, errBrowserActionDialogOpened) {
			return browserJSONResult(map[string]any{
				"tab_id": lease.key.tab, "dispatched": true, "outcome": "dialog_opened",
			}), nil
		}
		if errors.Is(err, errBrowserOutcomeUnknown) {
			return browserJSONResult(map[string]any{"outcome": "unknown", "observe_before_retry": true}), nil
		}
		return result, err
	}
	outcome := map[string]any{"tab_id": lease.key.tab, "dispatched": dispatched}
	if conditionAlreadyMet {
		outcome["condition_already_met"] = true
	} else if args.Expect != nil {
		wait, stop := context.WithTimeout(ctx, 6*time.Second)
		defer stop()
		err := browserPollAgent(wait, func() (bool, error) {
			var matched bool
			_, err := d.browserAgentEvaluate(wait, lease, 0, "expect", expectArgs, &matched)
			return matched, err
		})
		switch {
		case browserDialogBlocks(err):
			outcome["outcome"] = "dialog_opened"
		case browserAgentStopsPolling(err):
			return result, err
		default:
			outcome["condition_met"] = err == nil
		}
	}
	return browserJSONResult(outcome), nil
}

// Acquire the listener only after resolving the tab. Its ID belongs to this
// page, so releasing it cannot remove a manual forward.
func (d *desktop) prepareBrowserNavigation(ctx context.Context, lease *browserAgentLease, epoch int, req c.BrowserAgentRequest, address string) (string, error) {
	current, err := browserOnMain(ctx, func() (c.SSHPortForward, error) {
		page := d.browser.pages[lease.key]
		if d.browser.agents[lease.id] != lease || page == nil || page.page == nil {
			return c.SSHPortForward{}, errBrowserPageUnavailable
		}
		return page.sshForward, nil
	})
	if err != nil {
		return "", err
	}
	var next c.SSHPortForward
	if dest := req.RemoteForward; req.RemoteNetwork && dest != nil {
		if current.ID != "" && current.SSHForwardInput == *dest {
			var active []c.SSHPortForward
			if err := d.client.Request(ctx, "sshForward.list", struct{}{}, &active); err != nil {
				return "", err
			}
			if slices.Contains(active, current) {
				next = current
			}
		}
		if next.ID == "" {
			if err := d.client.RequestWrite(ctx, "sshForward.create", *dest, &next); err != nil {
				return "", err
			}
		}
		target, _ := url.Parse(address) // Validated by callBrowserAgent.
		target.Host = net.JoinHostPort("127.0.0.1", strconv.Itoa(next.LocalPort))
		address = target.String()
	}
	_, err = browserOnMain(ctx, func() (bool, error) {
		page := d.browser.pages[lease.key]
		if d.browser.agents[lease.id] != lease || page == nil || page.page == nil || lease.epoch != epoch {
			return false, errBrowserPageUnavailable
		}
		page.agentStarting = false
		if req.RemoteNetwork {
			if page.sshForward.ID != next.ID {
				d.releasePageForward(page)
			}
			page.sshForward = next
			d.syncRemoteForwards(page.remoteProxy)
			page.page.Send(b.AutomationNetwork, "", float64(next.LocalPort))
			page.forwardNavigating = true
		}
		return true, nil
	})
	if err != nil && next.ID != "" && next.ID != current.ID {
		d.removeBrowserForward(next.ID)
	}
	return address, err
}

func (d *desktop) removeBrowserForward(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = d.client.RequestWrite(ctx, "sshForward.remove", map[string]string{"id": id}, nil)
}

// syncRemoteForwards lets a proxy reach the SSH listeners of its pages only.
func (d *desktop) syncRemoteForwards(proxy *b.RemoteProxy) {
	if proxy == nil {
		return
	}
	var ports []int
	for _, page := range d.browser.pages {
		if page.remoteProxy == proxy && page.sshForward.ID != "" {
			ports = append(ports, page.sshForward.LocalPort)
		}
	}
	proxy.SetForwards(ports...)
}

// releasePageForward removes a page's forward once no window opened from the
// page, nor the page that opened it, uses it.
func (d *desktop) releasePageForward(page *browserPage) {
	if id := page.sshForward.ID; id != "" {
		if page.retiredForwardPorts == nil {
			page.retiredForwardPorts = make(map[int]bool)
		}
		page.retiredForwardPorts[page.sshForward.LocalPort] = true
		page.sshForward = c.SSHPortForward{}
		d.syncRemoteForwards(page.remoteProxy)
		for _, other := range d.browser.pages {
			if other.sshForward.ID == id {
				return
			}
		}
		d.runCloseWork(func() { d.removeBrowserForward(id) })
	}
}

func (d *desktop) releaseForwardOutsidePage(page *browserPage, address string) {
	if page.sshForward.ID == "" {
		return
	}
	target, err := url.Parse(address)
	if err == nil && target.Hostname() == "127.0.0.1" && target.Port() == strconv.Itoa(page.sshForward.LocalPort) {
		return
	}
	if page.page != nil {
		page.page.Send(b.AutomationNetwork, "", 0)
	}
	d.releasePageForward(page)
}

// browserPollAgent polls until check succeeds, or returns an error waiting
// cannot resolve, such as a closed page or an open JavaScript dialog.
func browserPollAgent(ctx context.Context, check func() (bool, error)) error {
	var stopped error
	err := browserPoll(ctx, func() bool {
		done, err := check()
		if browserAgentStopsPolling(err) {
			stopped = err
			return true
		}
		return done && err == nil
	})
	if stopped != nil {
		return stopped
	}
	return err
}

func browserPoll(ctx context.Context, check func() bool) error {
	t := time.NewTicker(95 * time.Millisecond)
	defer t.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if check() {
			return nil
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (d *desktop) waitBrowserAgentGuest(ctx context.Context, lease *browserAgentLease, navigating bool) error {
	for {
		ready, err := browserOnMain(ctx, func() (bool, error) {
			page := d.browser.pages[lease.key]
			if page == nil || d.browser.agents[lease.id] != lease || int(page.generation) != lease.generation || d.browser.closingTabs[lease.key] || page.failed && (!navigating || page.page == nil) {
				return false, errBrowserPageUnavailable
			}
			if page.page == nil {
				// openBrowserGuest returns without starting a guest when the
				// desktop is quitting or startup is blocked.
				if d.quitRequest != nil || d.browser.guestStartupBlocked() || !page.loading {
					return false, errBrowserPageUnavailable
				}
				return false, nil
			}
			if lease.epoch == 0 {
				lease.epoch = 1
				page.page.Send(b.AutomationEpoch, "", float64(lease.epoch))
				if !page.visible {
					page.updateBrowserAgentSurface()
				}
			}
			return true, nil
		})
		if ready || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(60 * time.Millisecond):
		}
	}
}

func (d *desktop) browserCDP(ctx context.Context, lease *browserAgentLease, epoch int, method string, params any, result any) error {
	return d.agentPageCDP(ctx, lease, false, epoch, method, params, result, func() (*browserPage, error) {
		return d.browserAgentPage(lease, epoch)
	})
}

func (d *desktop) browserAgentPage(lease *browserAgentLease, epoch int) (*browserPage, error) {
	page := d.browser.pages[lease.key]
	if d.browser.agents[lease.id] != lease || page == nil || page.page == nil || int(page.generation) != lease.generation || d.browser.closingTabs[lease.key] {
		return nil, errBrowserPageUnavailable
	}
	if epoch != 0 && epoch != lease.epoch {
		return nil, errors.New("Browser page changed. Observe it again before retrying")
	}
	return page, nil
}

// pageCDP admits each command on the UI thread so a retired document or lease
// cannot issue a command against the replacement page.
func (d *desktop) pageCDP(ctx context.Context, epoch int, method string, params, result any, admit func() (*browserPage, error)) error {
	return d.agentPageCDP(ctx, nil, false, epoch, method, params, result, admit)
}

// browserCDPDuringDialog sends a command that the browser process or the
// bridge answers while a JavaScript dialog blocks the renderer. Page and
// Runtime queries such as Page.getFrameTree wait for the renderer instead.
func (d *desktop) browserCDPDuringDialog(ctx context.Context, lease *browserAgentLease, epoch int, method string, params any) error {
	return d.agentPageCDP(ctx, lease, true, epoch, method, params, nil, func() (*browserPage, error) {
		return d.browserAgentPage(lease, epoch)
	})
}

func (d *desktop) agentPageCDP(ctx context.Context, lease *browserAgentLease, duringDialog bool, epoch int, method string, params, result any, admit func() (*browserPage, error)) error {
	responses := make(chan b.Event, 1)
	type admission struct {
		id     int
		events *browserAgentEvents
		dialog chan struct{}
	}
	call, err := browserOnMain(ctx, func() (admission, error) {
		page, err := admit()
		if err != nil {
			return admission{}, err
		}
		agent := lease != nil && d.browser.agents[lease.id] == lease
		if agent && lease.events.dialog != nil && !duringDialog {
			return admission{}, errBrowserDialogOpen
		}
		d.browser.agentCall++
		id := d.browser.agentCall
		wire := map[string]any{"id": id, "method": method, "epoch": epoch}
		if params != nil {
			wire["params"] = params
		}
		msg, err := json.Marshal(wire)
		if err != nil {
			return admission{}, err
		}
		call := admission{id: id}
		reply := browserAgentReply{ch: responses, page: page}
		if agent {
			reply.owner = lease.id
			if !duringDialog {
				call.events, call.dialog = &lease.events, make(chan struct{})
				call.events.watchDialog(id, call.dialog)
			}
		}
		d.browser.agentReplies[id] = reply
		page.page.Send(b.AutomationCommand, string(msg), 0)
		return call, nil
	})
	if err != nil {
		return err
	}
	defer mygo.RunOnMain(func() {
		delete(d.browser.agentReplies, call.id)
		if call.events != nil {
			delete(call.events.dialogWaiters, call.id)
		}
	})
	select {
	case ev := <-responses:
		if ev.B == 0 {
			var failure struct{ Message string }
			_ = json.Unmarshal([]byte(ev.Text), &failure)
			switch failure.Message {
			case "Stale browser operation":
				return errors.New("Browser page changed. Observe it again before retrying")
			case browserPageClosedMessage:
				return errBrowserPageUnavailable
			}
			return errors.New("Browser did not complete " + method)
		}
		if result != nil {
			return json.Unmarshal([]byte(ev.Text), result)
		}
		return nil
	case <-call.dialog:
		// The dialog blocks the renderer, so this command may stay pending until
		// the Agent handles the dialog in a separate tool call.
		return errBrowserActionDialogOpened
	case <-ctx.Done():
		if epoch != 0 {
			return errBrowserOutcomeUnknown
		}
		return ctx.Err()
	}
}

// failBrowserPageReplies answers commands a closed guest can no longer answer.
// An empty owner fails every command for the page.
func (d *desktop) failBrowserPageReplies(page *browserPage, owner string) {
	for id, reply := range d.browser.agentReplies {
		if reply.page == page && (owner == "" || reply.owner == owner) {
			reply.ch <- b.Event{Kind: b.AutomationReply, A: id, Text: `{"message":"` + browserPageClosedMessage + `"}`}
			delete(d.browser.agentReplies, id)
		}
	}
}

func (d *desktop) browserAgentWorld(ctx context.Context, lease *browserAgentLease) (int, error) {
	var tree struct {
		FrameTree struct{ Frame struct{ ID, LoaderID string } }
	}
	if err := d.browserCDP(ctx, lease, 0, "Page.getFrameTree", nil, &tree); err != nil {
		return 0, err
	}
	frame := tree.FrameTree.Frame
	cached, err := browserOnMain(ctx, func() (int, error) {
		if lease.document != frame.LoaderID {
			lease.document, lease.contextID = frame.LoaderID, 0
			lease.referenceVersion = uuid.NewString()
			lease.refs, lease.items, lease.snapshotID = nil, nil, ""
		}
		return lease.contextID, nil
	})
	if cached != 0 || err != nil {
		return cached, err
	}
	var world struct{ ExecutionContextID int }
	err = d.browserCDP(ctx, lease, 0, "Page.createIsolatedWorld", map[string]any{"frameId": frame.ID, "worldName": "Hearth Browser"}, &world)
	if err != nil || world.ExecutionContextID == 0 {
		return 0, errors.New("Browser document is unavailable")
	}
	if err := d.browserCDP(ctx, lease, 0, "Runtime.evaluate", map[string]any{
		// Return a primitive so DevTools does not retain the automation object.
		"expression": b.AutomationBootstrap + "\n;0", "contextId": world.ExecutionContextID,
	}, nil); err != nil {
		return 0, err
	}
	return browserOnMain(ctx, func() (int, error) {
		lease.contextID = world.ExecutionContextID
		return lease.contextID, nil
	})
}

func (d *desktop) browserAgentEvaluate(ctx context.Context, lease *browserAgentLease, epoch int, operation string, args any, out any) (int, error) {
	world, err := d.browserAgentWorld(ctx, lease)
	if err != nil {
		return 0, err
	}
	return world, d.browserEvaluate(ctx, lease, world, epoch, operation, args, out)
}

func (d *desktop) browserEvaluate(ctx context.Context, lease *browserAgentLease, world, epoch int, operation string, args any, out any) error {
	value, err := json.Marshal(args)
	if err != nil {
		return err
	}
	var response struct {
		Result           struct{ Value json.RawMessage }
		ExceptionDetails json.RawMessage
	}
	expression := "globalThis.hearthBrowser." + operation + "(" + string(value) + ")"
	if err := d.browserCDP(ctx, lease, epoch, "Runtime.evaluate", map[string]any{
		"expression": expression, "contextId": world, "returnByValue": true,
	}, &response); err != nil {
		return err
	}
	if len(response.ExceptionDetails) > 0 || len(response.Result.Value) == 0 {
		return browserAgentError{"The browser element or document changed. Take a new snapshot."}
	}
	return json.Unmarshal(response.Result.Value, out)
}

func browserElementLabel(version string, id int) string {
	return fmt.Sprintf("@e%s.%d", version, id)
}

func (d *desktop) browserAgentRef(ctx context.Context, lease *browserAgentLease, label string) (int, error) {
	return browserOnMain(ctx, func() (int, error) {
		version, node, ok := strings.Cut(label, ".")
		id, err := strconv.Atoi(node)
		if !ok || err != nil || id < 1 || version != "@e"+lease.referenceVersion {
			return 0, errors.New("stale_ref: use an element from a new snapshot")
		}
		if _, ok := lease.refs[id]; !ok {
			return 0, errors.New("stale_ref: take a new snapshot")
		}
		return id, nil
	})
}

func (d *desktop) browserAgentSnapshot(ctx context.Context, lease *browserAgentLease, world int, args browserAgentArguments) (c.BrowserAgentResult, error) {
	var scope int
	if args.Scope != "" {
		ref, err := d.browserAgentRef(ctx, lease, args.Scope)
		if err != nil {
			return c.BrowserAgentResult{}, err
		}
		scope = ref
	}
	var observed struct {
		Title, URL string
		Items      []browserAgentItem
		Truncated  bool
	}
	if err := d.browserEvaluate(ctx, lease, world, 0, "snapshot", map[string]any{"scope": scope, "full": args.Mode == "full"}, &observed); err != nil {
		return c.BrowserAgentResult{}, err
	}
	return browserOnMain(ctx, func() (c.BrowserAgentResult, error) {
		key := fmt.Sprintf("%d:%t", scope, args.Mode == "full")
		items := make([]map[string]any, 0, len(observed.Items))
		removed := []string{}
		delta := args.Since != "" && args.Since == lease.snapshotID && lease.scope == key
		before := make(map[int]browserAgentItem)
		if delta {
			for _, item := range lease.items {
				before[item.ID] = item
			}
		}
		next := make(map[int]struct{})
		budget := maxBrowserSnapshotBytes
		for i, item := range observed.Items {
			label := browserElementLabel(lease.referenceVersion, item.ID)
			row := map[string]any{"ref": label, "role": item.Role, "text": item.Text}
			if item.Area != "" {
				row["area"] = item.Area
			}
			if item.Disabled {
				row["disabled"] = true
			}
			if item.Checked != "" {
				row["checked"] = item.Checked
			}
			if len(item.Frames) > 0 {
				row["frames"] = item.Frames
			}
			if item.Inaccessible {
				row["inaccessible"] = true
			}
			if len(item.Options) > 0 {
				row["options"] = item.Options
			}
			if item.OptionsTruncated {
				row["options_truncated"] = true
			}
			data, _ := json.Marshal(row)
			if len(data)+1 > budget && len(item.Options) > 0 {
				item.Options, item.OptionsTruncated = nil, true
				observed.Items[i] = item
				delete(row, "options")
				row["options_truncated"] = true
				data, _ = json.Marshal(row)
			}
			budget -= len(data) + 1
			if budget < 0 {
				observed.Items = observed.Items[:i]
				observed.Truncated = true
				break
			}
			next[item.ID] = struct{}{}
			if old, ok := before[item.ID]; !ok || !reflect.DeepEqual(old, item) {
				items = append(items, row)
			}
		}
		if delta {
			for _, item := range lease.items {
				if _, exists := next[item.ID]; !exists {
					removed = append(removed, browserElementLabel(lease.referenceVersion, item.ID))
				}
			}
		}
		if scope != 0 {
			next[scope] = struct{}{}
		}
		if delta && len(items) == 0 && len(removed) == 0 && observed.Title == lease.lastTitle &&
			observed.URL == lease.lastURL && observed.Truncated == lease.lastTruncated {
			return browserJSONResult(map[string]any{"tab_id": lease.key.tab, "snapshot_id": lease.snapshotID, "unchanged": true}), nil
		}
		lease.items, lease.refs, lease.snapshotID, lease.scope = slices.Clone(observed.Items), next, uuid.NewString(), key
		lease.lastTitle, lease.lastURL, lease.lastTruncated = observed.Title, observed.URL, observed.Truncated
		return browserJSONResult(map[string]any{
			"tab_id": lease.key.tab, "snapshot_id": lease.snapshotID, "title": observed.Title, "url": observed.URL, "items": items,
			"removed": removed, "delta": delta, "truncated": observed.Truncated,
		}), nil
	})
}

// browserAgentText reads a chunk of the page's rendered text.
func (d *desktop) browserAgentText(ctx context.Context, lease *browserAgentLease, world int, args browserAgentArguments) (c.BrowserAgentResult, error) {
	if args.Offset < 0 {
		return c.BrowserAgentResult{}, errors.New("offset must not be negative")
	}
	var scope int
	if args.Scope != "" {
		ref, err := d.browserAgentRef(ctx, lease, args.Scope)
		if err != nil {
			return c.BrowserAgentResult{}, err
		}
		scope = ref
	}
	var page struct {
		Title, URL, Text string
		Offset, Total    int
		NextOffset       *int `json:"nextOffset"`
	}
	if err := d.browserEvaluate(ctx, lease, world, 0, "text", map[string]any{"scope": scope, "offset": args.Offset}, &page); err != nil {
		return c.BrowserAgentResult{}, err
	}
	output := map[string]any{"tab_id": lease.key.tab, "title": page.Title, "url": page.URL,
		"text": page.Text, "offset": page.Offset, "total": page.Total}
	if page.NextOffset != nil {
		output["next_offset"] = *page.NextOffset
	}
	return browserJSONResult(output), nil
}

func browserJSONResult(value any) c.BrowserAgentResult {
	text, _ := json.Marshal(value)
	return c.BrowserAgentResult{Text: string(text)}
}

// Manual navigation invalidates operations queued for the previous document.
func (d *desktop) invalidateBrowserAgentDocument(page *browserPage) {
	if lease := d.browser.agents[page.agentOwner]; lease != nil {
		lease.document, lease.snapshotID, lease.contextID = "", "", 0
		lease.refs, lease.items = nil, nil
		if page.page != nil {
			lease.epoch++
			page.page.Send(b.AutomationEpoch, "", float64(lease.epoch))
			page.clearBrowserPointer()
		}
	}
}

func (d *desktop) releaseBrowserAgent(page *browserPage) {
	if page.remoteGuest {
		d.closeBrowserGuest(page)
		return
	}
	if lease := d.browser.agents[page.agentOwner]; lease != nil && lease.existingTab {
		d.saveBrowser(page)
	}
	d.detachBrowserAgent(page)
}

func (d *desktop) releaseBrowserAgentLease(lease *browserAgentLease) {
	if d.browser.agents[lease.id] != lease {
		return
	}
	if page := d.browser.pages[lease.key]; page != nil && page.agentOwner == lease.id {
		d.releaseBrowserAgent(page)
	}
	delete(d.browser.agents, lease.id)
}

func (d *desktop) detachBrowserAgent(page *browserPage) {
	if page.agentOwner == "" {
		return
	}
	d.failBrowserPageReplies(page, page.agentOwner)
	delete(d.browser.agents, page.agentOwner)
	page.agentOwner = ""
	page.agentStarting = false
	page.forwardNavigating = false
	if page.page != nil {
		if page.remoteGuest {
			page.page.Send(b.AutomationNetwork, "", 0)
		}
		page.page.Send(b.AutomationEpoch, "", 0)
		page.page.Send(b.BackgroundSurface, "0 0", 0)
		page.clearBrowserPointer()
	}
	d.releasePageForward(page)
}

func (d *desktop) resetBrowserAgents() {
	for _, page := range d.browser.pages {
		d.releaseBrowserAgent(page)
	}
	d.browser.agents = make(map[string]*browserAgentLease)
	d.browser.agentReplies = make(map[int]browserAgentReply)
}
