package main

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	b "github.com/JonZhang3/hearth/apps/desktop-native/internal/browser"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const blankBrowserPage = "about:blank"

var loopbackBrowserAddress = regexp.MustCompile(`(?i)^(localhost|127\.0\.0\.1|\[::1\])(:[0-9]+)?(/.*)?$`)
var bareBrowserAddress = regexp.MustCompile(`^[\w.-]+(:[0-9]+)?(/.*)?$`)
var browserSearchEscapes = strings.NewReplacer("+", "%20", "%21", "!", "%27", "'", "%28", "(", "%29", ")", "%2A", "*")

func resolveBrowserAddress(value string) string {
	value = strings.TrimSpace(value)
	switch {
	case value == "", value == blankBrowserPage:
		return blankBrowserPage
	case strings.HasPrefix(strings.ToLower(value), "http://"), strings.HasPrefix(strings.ToLower(value), "https://"):
		return value
	case loopbackBrowserAddress.MatchString(value):
		return "http://" + value
	case bareBrowserAddress.MatchString(value):
		return "https://" + value
	default:
		return "https://www.google.com/search?q=" + browserSearchEscapes.Replace(url.QueryEscape(value))
	}
}

func validBrowserURL(value string) bool {
	if value == blankBrowserPage {
		return true
	}
	if len(value) > 16_384 {
		return false
	}
	parsed, err := url.Parse(value)
	return err == nil && parsed.Hostname() != "" && (strings.EqualFold(parsed.Scheme, "https") || strings.EqualFold(parsed.Scheme, "http"))
}

type browserKey struct{ workspace, tab string }

type browserEvent struct {
	key        browserKey
	generation uint64
	event      b.Event
}

type browserWorkspace struct {
	startupError  error
	engine        b.Engine
	root          string
	available     bool
	pages         map[browserKey]*browserPage
	closingTabs   map[browserKey]bool
	events        []browserEvent
	generation    uint64
	preparing     bool
	quitRequested bool
	closing       bool
	redrawPending bool
}

func (browser *browserWorkspace) canOpenLinks() bool {
	return browser.available && browser.startupError == nil
}

func (browser *browserWorkspace) guestStartupBlocked() bool {
	return browser.quitRequested || browser.closing
}

type browserPage struct {
	rendererFrames                              map[string]c.BrowserRendererUsage
	visible                                     bool
	icon                                        n.ImageSource
	tab                                         c.BrowserTab
	page                                        *b.Page
	generation                                  uint64
	address, pendingAddress, blankAddress       string
	query, searched                             string
	loading, back, forward, failed              bool
	find, focusAddress, focusFind               bool
	addressEditing, focusPage, selectFirstMatch bool
	findCount, findIndex                        int
	menu                                        u.ContextMenuState
	dirty, recordRecent                         bool
	recordSubmittedAddress                      bool
	timer                                       *time.Timer
}

func (d *desktop) mountBrowser(root string) {
	d.browser.root = root
	d.browser.available = b.Available()
	d.browser.pages = make(map[browserKey]*browserPage)
}

func (d *desktop) createBrowser() {
	d.createBrowserAt(blankBrowserPage)
}

func (d *desktop) createBrowserAt(address string) {
	if !d.browser.available || d.data == nil || d.data.Session == nil || d.workspaceUnavailable(d.data.Session.WorkspaceID) || !validBrowserURL(address) {
		return
	}
	session := d.data.Session
	tab := &c.BrowserTab{
		WorkspaceTabBase: c.WorkspaceTabBase{ID: uuid.NewString(), Kind: "browser", Title: "New Browser", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
		WorkspaceID:      session.WorkspaceID, URL: address, ProfileID: "default",
		Viewport: c.BrowserViewport{Mode: "fill"}, Zoom: 1, ColorScheme: "system",
	}
	d.changeWorkspaceSession(session.WorkspaceID, func(current *c.WorkspaceSession) (*c.WorkspaceSession, error) {
		return core.InsertWorkspaceSidebarTab(current, tab)
	})
}

func (d *desktop) browserView(tab *c.BrowserTab) *browserPage {
	key := browserKey{tab.WorkspaceID, tab.ID}
	if page := d.browser.pages[key]; page != nil {
		return page
	}
	d.browser.generation++
	page := &browserPage{tab: *tab, generation: d.browser.generation, focusAddress: tab.URL == blankBrowserPage}
	page.menu.Width, page.menu.AlignEnd = 240, true
	if tab.URL != blankBrowserPage {
		page.address = tab.URL
	}
	d.browser.pages[key] = page
	return page
}

func (d *desktop) openBrowserGuest(key browserKey, page *browserPage, address string) {
	if d.browser.guestStartupBlocked() || d.browser.closingTabs[key] || page.page != nil || address == blankBrowserPage || !validBrowserURL(address) {
		return
	}
	profile := page.tab.ProfileID
	switch profile {
	case "workspace":
		profile = fmt.Sprintf("workspace-%x", sha256.Sum256([]byte(key.workspace)))
	case "private":
		profile = privateBrowserProfile(key)
	case "default":
	default:
		page.failed = true
		return
	}
	if errors.Is(d.browser.startupError, b.ErrRestartRequired) {
		d.failBrowserStart(page, address)
		return
	}
	page.loading = true
	if d.browser.engine == nil {
		page.pendingAddress = address
		d.prepareBrowserEngine()
		return
	}
	generation := page.generation
	guest, err := d.browser.engine.Open(d.window, profile, address, func(event b.Event) {
		d.browser.events = append(d.browser.events, browserEvent{key, generation, event})
		// The AppKit pump can dispatch CEF callbacks while waiting for an
		// event. Post from a goroutine so MyGo also wakes that native wait.
		if !d.browser.redrawPending {
			d.browser.redrawPending = true
			go d.window.Invalidate()
		}
	})
	if err != nil {
		d.failBrowserStart(page, address)
		log.Printf("Create Browser guest: %v", err)
		return
	}
	page.failed = false
	page.page = guest
	if !page.visible {
		guest.Send(b.Visible, "", 0)
	}
	guest.Send(b.Zoom, "", page.tab.Zoom)
}

func (d *desktop) prepareBrowserEngine() {
	if d.browser.preparing {
		return
	}
	d.browser.preparing = true
	root := d.browser.root
	go func() {
		preparedRoot, err := b.PrepareDataRoot(root)
		mygo.RunOnMain(func() {
			d.finishBrowserPreparation(preparedRoot, err, b.Start)
			if !d.browser.closing {
				d.window.Invalidate()
			}
		})
	}()
}

// Re-read navigation intent and visibility after preparation. A late result
// must not open a page that was cleared, closed, or switched out of view.
func (d *desktop) finishBrowserPreparation(root string, err error, start func(string) (b.Engine, error)) {
	defer func() {
		d.browser.preparing = false
		// Pages skipped here have no guest to report progress. Reactivating
		// the tab requests the guest again and restores the loading state.
		for _, page := range d.browser.pages {
			if page.page == nil {
				page.loading = false
			}
		}
	}()
	pending := func(key browserKey, page *browserPage) bool {
		return !d.browser.closingTabs[key] && page.pendingAddress != "" && page.guestAddress() != "" && d.browserActive(key)
	}
	if err == nil && !d.browser.guestStartupBlocked() {
		for key, page := range d.browser.pages {
			if pending(key, page) {
				d.browser.engine, err = start(root)
				break
			}
		}
	}
	// Only an actual engine startup clears a previous failure. Preparation
	// can finish successfully after its last eligible tab has gone away.
	if err != nil || d.browser.engine != nil {
		d.browser.startupError = err
	}
	if d.browser.guestStartupBlocked() {
		return
	}
	if err != nil {
		log.Printf("Browser engine unavailable: %v", err)
	}
	for key, page := range d.browser.pages {
		if !pending(key, page) {
			continue
		}
		address := page.guestAddress()
		if err != nil {
			d.failBrowserStart(page, address)
		} else {
			d.openBrowserGuest(key, page, address)
		}
	}
}

func (d *desktop) failBrowserStart(page *browserPage, address string) {
	page.failed, page.loading = true, false
	d.saveBrowserAddressWithoutGuest(page, address)
}

func (d *desktop) saveBrowserAddressWithoutGuest(page *browserPage, address string) {
	if page.tab.URL != address {
		page.tab.URL, page.tab.Title, page.tab.FaviconURL = address, "New Browser", nil
		page.icon = nil
		page.recordRecent = false
		d.saveBrowserSoon(page)
	}
}

func (d *desktop) closeBrowserGuest(page *browserPage) {
	d.browser.generation++
	page.generation = d.browser.generation
	page.rendererFrames = nil
	if page.page != nil {
		page.page.Close()
		page.page = nil
	}
	page.visible = false
}

func privateBrowserProfile(key browserKey) string {
	return fmt.Sprintf("private-%x", sha256.Sum256([]byte(key.workspace+"\x00"+key.tab)))
}

func (d *desktop) closeBrowserTab(tab *c.BrowserTab) {
	key := browserKey{tab.WorkspaceID, tab.ID}
	if d.browser.closingTabs[key] {
		return
	}
	if d.browser.closingTabs == nil {
		d.browser.closingTabs = make(map[browserKey]bool)
	}
	// Suppress guest startup while the tab still exists in the durable session.
	d.browser.closingTabs[key] = true
	d.workspaceWrites = append(d.workspaceWrites, workspaceWrite{
		workspaceID: key.workspace,
		transform: func(current *c.WorkspaceSession) (*c.WorkspaceSession, error) {
			return core.RemoveWorkspaceTabFromSession(current, key.tab)
		},
		finished: func() { delete(d.browser.closingTabs, key) },
	})
	d.flushWorkspaceWrites()
}

func (d *desktop) releaseBrowserPage(key browserKey, page *browserPage) {
	if page.timer != nil {
		page.timer.Stop()
	}
	d.closeBrowserGuest(page)
	// The tab can still own an in-memory context after switching profiles.
	if d.browser.engine != nil {
		d.browser.engine.ReleasePrivateProfile(privateBrowserProfile(key))
	}
	delete(d.browser.pages, key)
}

func (d *desktop) releaseClosedBrowsers(before, after *c.WorkspaceSession) {
	if before == nil || after == nil || before.WorkspaceID != after.WorkspaceID {
		return
	}
	for key, page := range d.browser.pages {
		if key.workspace == before.WorkspaceID && !slices.ContainsFunc(after.Tabs, func(tab c.WorkspaceTab) bool { return tab.TabIdentity().ID == key.tab }) {
			d.releaseBrowserPage(key, page)
		}
	}
}

func (d *desktop) drainBrowser() bool {
	if !d.browser.closing {
		d.browser.closing = true
		for _, page := range d.browser.pages {
			d.closeBrowserGuest(page)
		}
	}
	if d.browser.engine == nil || d.browser.engine.Drain() {
		return true
	}
	d.retryBrowserWindowClose()
	return false
}

func (d *desktop) processBrowserEvents() {
	d.browser.redrawPending = false
	for key, page := range d.browser.pages {
		if page.visible && !d.browserActive(key) {
			page.closeFind()
			if page.page != nil {
				page.page.Send(b.Visible, "", 0)
			}
			page.visible = false
		}
	}
	events := d.browser.events
	d.browser.events = nil
	for _, item := range events {
		page := d.browser.pages[item.key]
		if page == nil || page.generation != item.generation || d.browser.closing {
			continue
		}
		event := item.event
		switch event.Kind {
		case b.RendererFrameAttached, b.RendererFrameIdentified, b.RendererFrameDetached:
			page.trackRendererFrame(item.key.workspace, event)
		case b.Loading:
			page.loading, page.back, page.forward = event.A != 0, event.B != 0, event.C != 0
			if !page.loading && !page.failed {
				page.pendingAddress = ""
			}
		case b.Address:
			page.pendingAddress = ""
			urlChanged := page.tab.URL != event.Text
			if urlChanged {
				page.tab.URL, page.tab.FaviconURL = event.Text, nil
				if event.Text == blankBrowserPage {
					page.tab.Title = "New Browser"
				}
				page.icon = nil
			}
			if urlChanged || page.recordSubmittedAddress {
				page.recordRecent = true
				d.saveBrowserSoon(page)
			}
			page.recordSubmittedAddress = false
		case b.Title:
			if title := strings.TrimSpace(event.Text); title != "" && page.tab.Title != title {
				page.tab.Title = truncateBrowserText(title, 512)
				page.recordRecent = true
				d.saveBrowserSoon(page)
			}
		case b.Favicon:
			if page.tab.FaviconURL != nil && *page.tab.FaviconURL == event.Text {
				continue
			}
			if parsed, err := url.Parse(event.Text); err == nil && parsed.User == nil && len(event.Text) <= 4096 && validBrowserURL(event.Text) && event.Text != blankBrowserPage {
				page.tab.FaviconURL = &event.Text
				page.recordRecent = true
				d.saveBrowserSoon(page)
			}
		case b.FaviconImage:
			iconURL, encoded, found := strings.Cut(event.Text, "\n")
			if found && page.tab.FaviconURL != nil && iconURL == *page.tab.FaviconURL {
				if bytes, err := base64.StdEncoding.DecodeString(encoded); err == nil {
					page.icon, _ = n.DecodeImage(bytes)
				}
			}
		case b.LoadStart:
			page.failed = false
			page.closeFind()
			if page.visible {
				page.page.Send(b.Zoom, "", page.tab.Zoom)
			}
		case b.LoadError, b.Crash:
			page.failed, page.loading = true, false
			if event.Kind == b.LoadError && validBrowserURL(event.Text) {
				page.pendingAddress = event.Text
				page.recordRecent = false
			}
		case b.FindResult:
			// Chromium's FindTabHelper drops replies from superseded search sessions.
			if page.find && page.query != "" && page.query == page.searched {
				if event.A >= 0 {
					page.findCount = event.A
				}
				if event.B >= 0 {
					page.findIndex = event.B
				}
				if event.C != 0 && page.selectFirstMatch && page.findCount > 0 {
					page.selectFirstMatch = false
					if page.findIndex == 0 {
						page.page.Send(b.Find, page.query, 1)
					}
				}
			}
		case b.Popup:
			if d.browserActive(item.key) {
				d.openBrowserExternal(event.Text)
			}
		case b.Shortcut:
			if d.browserActive(item.key) {
				d.browserShortcut(page, event.A, event.B != 0)
			}
		}
	}
}

func (p *browserPage) trackRendererFrame(workspace string, event b.Event) {
	switch event.Kind {
	case b.RendererFrameAttached:
		if p.rendererFrames == nil {
			p.rendererFrames = make(map[string]c.BrowserRendererUsage)
		}
		p.rendererFrames[event.Text] = c.BrowserRendererUsage{}
	case b.RendererFrameIdentified:
		frame, started, ok := strings.Cut(event.Text, "\n")
		value, err := strconv.ParseInt(started, 10, 64)
		if _, attached := p.rendererFrames[frame]; ok && attached && err == nil && value > 0 && event.A > 0 {
			p.rendererFrames[frame] = c.BrowserRendererUsage{PID: event.A, StartedAtUS: value, WorkspaceID: workspace}
		}
	case b.RendererFrameDetached:
		delete(p.rendererFrames, event.Text)
	}
}

// Capture all open guests, including hidden pages from other Workspaces.
// An in-flight frame handshake may reveal another owner of an existing PID.
func (d *desktop) browserRendererUsage() ([]c.BrowserRendererUsage, bool) {
	for _, pending := range d.browser.events {
		switch pending.event.Kind {
		case b.RendererFrameAttached, b.RendererFrameIdentified, b.RendererFrameDetached:
			return nil, false
		}
	}
	var result []c.BrowserRendererUsage
	for _, page := range d.browser.pages {
		if page.page == nil {
			continue
		}
		if len(page.rendererFrames) == 0 && !page.failed {
			return nil, false
		}
		for _, renderer := range page.rendererFrames {
			if renderer.PID == 0 {
				return nil, false
			}
			result = append(result, renderer)
		}
	}
	return c.CanonicalBrowserRendererUsage(result), true
}

func (d *desktop) refreshBrowserRendererUsage() {
	for _, page := range d.browser.pages {
		if page.page != nil {
			page.page.Send(b.RefreshRendererUsage, "", 0)
		}
	}
}

func (d *desktop) browserActive(key browserKey) bool {
	s := d.presentedWorkspaceSession()
	if d.settings.open || s == nil || s.WorkspaceID != key.workspace {
		return false
	}
	active := mainWorkspaceActiveTab(s)
	if containsTool(s.Sidebar.TabIDs, key.tab) {
		if !s.Sidebar.Visible {
			return false
		}
		active = s.Sidebar.ActiveTabID
	}
	return active != nil && *active == key.tab
}

func truncateBrowserText(value string, limit int) string {
	runes := []rune(value)
	if len(runes) > limit {
		return string(runes[:limit])
	}
	return value
}

func (d *desktop) saveBrowserSoon(page *browserPage) {
	page.dirty = true
	if page.timer != nil {
		page.timer.Stop()
	}
	page.timer = time.AfterFunc(180*time.Millisecond, func() {
		mygo.RunOnMain(func() {
			if d.browser.pages[browserKey{page.tab.WorkspaceID, page.tab.ID}] == page {
				d.saveBrowser(page)
			}
		})
	})
}

func (d *desktop) saveBrowser(page *browserPage) {
	if !page.dirty {
		return
	}
	page.dirty = false
	recordRecent := page.recordRecent
	page.recordRecent = false
	if page.timer != nil {
		page.timer.Stop()
		page.timer = nil
	}
	browser := page.tab
	d.workspaceWrites = append(d.workspaceWrites, workspaceWrite{
		workspaceID: browser.WorkspaceID, browserSave: true,
		transform: func(previous *c.WorkspaceSession) (*c.WorkspaceSession, error) {
			next := *previous
			for i, item := range previous.Tabs {
				if current, ok := item.(*c.BrowserTab); ok && current.ID == browser.ID {
					copy := *current
					copy.URL, copy.Title, copy.FaviconURL = browser.URL, browser.Title, browser.FaviconURL
					copy.Zoom, copy.ProfileID = browser.Zoom, browser.ProfileID
					next.Tabs = slices.Clone(previous.Tabs)
					next.Tabs[i] = &copy
					if recordRecent && browser.URL != blankBrowserPage && validBrowserURL(browser.URL) {
						recent := c.BrowserRecentEntry{URL: browser.URL, FaviconURL: browser.FaviconURL}
						if browser.Title != "New Browser" {
							recent.Title = &browser.Title
						}
						entries := []c.BrowserRecentEntry{recent}
						for _, entry := range previous.Browser.RecentEntries {
							if entry.URL != recent.URL && len(entries) < 20 {
								entries = append(entries, entry)
							}
						}
						next.Browser.RecentEntries = entries
					}
					return &next, nil
				}
			}
			return previous, nil
		},
		settled: func(err error) {
			if err != nil {
				d.reportWorkspaceError(err, "workspace.errors.generic")
				// Terminal shutdown is irreversible in the Runtime. Once it has
				// started, canceling the quit would leave the window without
				// Terminals, so a late Browser change is dropped instead.
				if d.browser.quitRequested && (d.terminalShutdownStarted || d.terminalShutdownDone) {
					return
				}
				page.dirty = true
				page.recordRecent = page.recordRecent || (recordRecent && page.tab.URL == browser.URL)
				if d.browser.quitRequested {
					d.cancelApplicationClose(err)
				}
			}
		},
	})
	d.flushWorkspaceWrites()
}

func (d *desktop) flushBrowserBeforeClose() bool {
	for _, page := range d.browser.pages {
		d.saveBrowser(page)
	}
	return d.workspaceWriting || len(d.workspaceWrites) > 0
}

func (d *desktop) navigateBrowser(page *browserPage, address string) {
	page.address = address
	page.pendingAddress = address
	if address == blankBrowserPage {
		page.address = ""
	}
	page.failed = false
	if !validBrowserURL(address) {
		page.failed = true
		return
	}
	switch {
	case page.page != nil:
		page.recordSubmittedAddress = false
		page.page.Send(b.Navigate, address, 0)
	case address == blankBrowserPage:
		page.pendingAddress = ""
		page.recordSubmittedAddress = false
		page.loading, page.back, page.forward = false, false, false
		d.saveBrowserAddressWithoutGuest(page, address)
	default:
		// Save a submission even if the user leaves before CEF starts. Wait
		// for a guest address event before counting it as a recent visit.
		if page.tab.URL != address {
			page.recordSubmittedAddress = true
			d.saveBrowserAddressWithoutGuest(page, address)
		}
		d.openBrowserGuest(browserKey{page.tab.WorkspaceID, page.tab.ID}, page, address)
	}
}

func (page *browserPage) guestAddress() string {
	if page.page == nil && !page.failed {
		if address := page.displayedAddress(); address != "" && validBrowserURL(address) {
			return address
		}
	}
	return ""
}

func (page *browserPage) displayedAddress() string {
	address := page.tab.URL
	if page.pendingAddress != "" {
		address = page.pendingAddress
	}
	if address == blankBrowserPage {
		return ""
	}
	return address
}

func (d *desktop) browserZoom(page *browserPage, value float64) {
	value = max(.25, min(5, math.Round(value*10)/10))
	page.tab.Zoom = value
	if page.page != nil {
		page.page.Send(b.Zoom, "", value)
	}
	d.saveBrowserSoon(page)
}

func (d *desktop) browserShortcut(page *browserPage, key int, shift bool) {
	if shift {
		for _, command := range shortcuts.Commands() {
			if command.Scope == shortcuts.Workbench && int(command.Key) == key {
				d.runResourceShortcut(command.ID)
				return
			}
		}
	}
	switch key {
	case 'L':
		if page.page != nil {
			page.page.RestoreHostFocus()
		}
		page.focusAddress = true
	case 'F':
		if page.page != nil {
			page.page.RestoreHostFocus()
		}
		page.find, page.focusFind = true, true
	case 0xBB:
		d.browserZoom(page, page.tab.Zoom+.1)
	case 0xBD:
		d.browserZoom(page, page.tab.Zoom-.1)
	case '0':
		d.browserZoom(page, 1)
	case 'W':
		d.closeChatTab(page.tab.ID)
	default:
		if page.page == nil {
			return
		}
		switch key {
		case 'R':
			if shift {
				page.page.Send(b.HardReload, "", 0)
			} else {
				page.page.Send(b.Reload, "", 0)
			}
		case 0x25:
			page.page.Send(b.Back, "", 0)
		case 0x27:
			page.page.Send(b.Forward, "", 0)
		}
	}
}

func (d *desktop) browserContent(ctx *n.Context, tab *c.BrowserTab) {
	t, tr := d.theme, d.tr
	if !d.browser.available || d.browser.closing {
		n.Text(ctx, tr.BrowserNoPreviewDescription()).Padding(16)
		return
	}
	page := d.browserView(tab)
	key := browserKey{tab.WorkspaceID, tab.ID}
	active := d.browserActive(key)
	if address := page.guestAddress(); active && address != "" {
		d.openBrowserGuest(key, page, address)
	}
	if active && !page.visible {
		page.visible = true
		if page.page != nil {
			page.page.Send(b.Visible, "", 1)
			page.page.Send(b.Zoom, "", page.tab.Zoom)
		}
	}
	pane := n.Column(ctx).Fill().MinHeight(0).MinWidth(0)
	if active && !d.palette && !d.quickOpen.open {
		for _, binding := range []struct {
			modifiers n.Modifiers
			key       n.Key
			code      int
		}{
			{n.Super, n.KeyL, 'L'}, {n.Super, n.KeyF, 'F'}, {n.Super, n.KeyR, 'R'},
			{n.Super, n.KeyMinus, 0xBD}, {n.Super, n.KeyEqual, 0xBB}, {n.Super, n.Key0, '0'},
			{n.Super | n.Shift, n.KeyEqual, 0xBB}, {n.Super | n.Shift, n.KeyR, 'R'},
			{n.Alt, n.KeyLeft, 0x25}, {n.Alt, n.KeyRight, 0x27},
		} {
			if pane.Shortcut(binding.modifiers, binding.key) {
				d.browserShortcut(page, binding.code, binding.modifiers&n.Shift != 0)
			}
		}
	}
	narrow := containsTool(d.data.Session.Sidebar.TabIDs, tab.ID) && d.explorer.panelWidth < 360
	pane.Children(func() {
		if narrow {
			n.Row(ctx.Key("browser-narrow-address")).FillWidth().Height(34).Shrink(0).PaddingX(8).AlignItems(n.Center).Children(func() {
				d.browserAddressBar(ctx, page)
			})
		}
		n.Row(ctx.Key("browser-toolbar")).FillWidth().Height(39).Shrink(0).Padding(0, 8).Gap(4).AlignItems(n.Center).Children(func() {
			if d.browserButton(ctx, tr.BrowserBack(), "ArrowLeft02Icon", !page.back || page.page == nil) {
				page.page.Send(b.Back, "", 0)
			}
			if d.browserButton(ctx, tr.BrowserForward(), "ArrowRight02Icon", !page.forward || page.page == nil) {
				page.page.Send(b.Forward, "", 0)
			}
			label := tr.BrowserRefresh()
			if page.loading {
				label = tr.BrowserStop()
			}
			if d.browserControl(ctx, label, page.page == nil, func() {
				if page.loading {
					t.Spinner(ctx, "").AccessHidden(true)
				} else {
					n.Icon(ctx, icons.Get("Refresh01Icon", false)).Size(16, 16)
				}
			}) {
				if page.loading {
					page.page.Send(b.Stop, "", 0)
				} else {
					page.page.Send(b.Reload, "", 0)
				}
			}
			if !narrow {
				d.browserAddressBar(ctx, page)
			}
			if d.browserButton(ctx, tr.EditorFind(), "Search01Icon", page.page == nil) {
				d.browserShortcut(page, 'F', false)
			}
			d.browserMenu(ctx, page)
		})
		n.Box(ctx).FillWidth().Height(1).Shrink(0).Background(t.Tokens.Color("edge"))
		n.Box(ctx).Grow(1).FillWidth().MinHeight(0).MinWidth(0).Children(func() {
			focusPage := page.focusPage
			page.focusPage = false
			switch {
			case page.failed:
				n.Column(ctx).Fill().Center().Gap(8).Children(func() {
					if errors.Is(d.browser.startupError, b.ErrRestartRequired) {
						n.Text(ctx, tr.BrowserEngineRestartRequired()).Wrap()
						return
					}
					n.Text(ctx, tr.BrowserPageLoadFailed())
					if t.Button(ctx, u.ButtonOptions{Label: tr.EditorRetryFile(), Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
						address := page.displayedAddress()
						if address == "" {
							address = blankBrowserPage
						}
						d.closeBrowserGuest(page)
						d.navigateBrowser(page, address)
					}
				})
			case page.tab.URL == blankBrowserPage && !page.loading:
				d.browserRecent(ctx, page)
			case page.page != nil && active:
				view := n.WebView(ctx, page.page.Surface).Fill().MinHeight(0).MinWidth(0)
				if focusPage {
					view.Focus()
					page.page.Send(b.Focus, "", 0)
				}
			}
			if page.find && active {
				d.browserFindBar(ctx, page)
			}
		})
	})
}

func (d *desktop) browserAddressBar(ctx *n.Context, page *browserPage) {
	t, tr := d.theme, d.tr
	label := tr.BrowserAddress()
	t.InputGroup(ctx.Key("address"), u.InputGroupOptions{Label: label}, func(group *u.InputGroupContent) {
		address := group.Input(&page.address, u.FieldOptions{Label: label, Placeholder: tr.BrowserAddressPlaceholder()}).Height(28)
		if page.focusAddress {
			address.Focus()
		}
		if page.focusAddress || address.Focused() && !page.addressEditing {
			address.SetTextSelection(0, len([]rune(page.address)))
			page.focusAddress = false
		}
		page.addressEditing = address.Focused()
		if address.Submitted() {
			d.navigateBrowser(page, resolveBrowserAddress(page.address))
			// A guest created on a later frame must leave current input focus alone.
			page.focusPage = address.Focused() && page.page != nil && !page.failed
		} else if !address.Focused() {
			page.address = page.displayedAddress()
		}
		if address.Focused() && ctx.Shortcut(0, n.KeyEscape) {
			page.address = page.displayedAddress()
			page.focusPage = page.page != nil && !page.failed
		}
		if display := page.displayedAddress(); !address.Focused() && validBrowserURL(display) {
			group.Addon(u.InlineEnd, func() {
				if d.browserButton(ctx, tr.BrowserOpenInSystemBrowser(), "LinkSquare01Icon", false) {
					d.openBrowserExternal(display)
				}
			}).Padding(0, 2)
		}
	}).Width(0).Grow(1).Height(28).MinHeight(28).Background(t.Tokens.Color("well"))
}

func (d *desktop) browserButton(ctx *n.Context, label, icon string, disabled bool) bool {
	return d.browserControl(ctx, label, disabled, func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(16, 16)
	})
}

func (d *desktop) browserControl(ctx *n.Context, label string, disabled bool, content func()) bool {
	t := d.theme
	button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Disabled: disabled, Children: content})
	return t.TooltipWithOptions(ctx, button, label, u.TooltipOptions{Side: n.AnchorBottom}).Clicked()
}

func (d *desktop) browserMenu(ctx *n.Context, page *browserPage) {
	t, tr := d.theme, d.tr
	trigger := t.Button(ctx, u.ButtonOptions{Label: tr.BrowserMore(), Variant: u.ButtonGhost, Size: "icon-sm", Children: func() {
		n.Icon(ctx, icons.Get("MoreVerticalIcon", false)).Size(16, 16)
	}})
	if trigger.Clicked() && page.page != nil {
		page.page.RestoreHostFocus()
	}
	defaultProfile, workspaceProfile := page.tab.ProfileID == "default", page.tab.ProfileID == "workspace"
	privateProfile := page.tab.ProfileID == "private"
	actions := []u.ContextMenuAction{
		{ID: "hard-reload", Label: tr.BrowserHardReload(), Icon: "ReloadIcon", Disabled: page.page == nil},
		{}, {ID: "profile", Label: tr.BrowserProfile(), Icon: "UserCircleIcon", Children: []u.ContextMenuAction{
			{ID: "default", Label: tr.BrowserProfileDefault(), Checked: &defaultProfile},
			{ID: "workspace", Label: tr.BrowserProfileWorkspace(), Checked: &workspaceProfile},
			{ID: "private", Label: tr.BrowserProfilePrivate(), Checked: &privateProfile},
		}},
		{}, {ID: "zoom", Label: tr.BrowserZoom(), Icon: "SearchAreaIcon", Disabled: page.page == nil, Inline: []u.ContextMenuAction{
			{ID: "zoom-out", Label: tr.BrowserZoomOut(), Icon: "ZoomOutIcon"},
			{Label: fmt.Sprintf("%d%%", int(math.Round(page.tab.Zoom*100)))},
			{ID: "zoom-in", Label: tr.BrowserZoomIn(), Icon: "ZoomInIcon"},
			{ID: "zoom-reset", Label: tr.BrowserResetZoom(), Icon: "ReloadIcon"},
		}},
	}
	switch action := t.ContextMenu(ctx, &page.menu, trigger, actions); action {
	case "hard-reload":
		page.page.Send(b.HardReload, "", 0)
	case "zoom-in":
		d.browserZoom(page, page.tab.Zoom+.1)
	case "zoom-out":
		d.browserZoom(page, page.tab.Zoom-.1)
	case "zoom-reset":
		d.browserZoom(page, 1)
	case "default", "workspace", "private":
		d.switchBrowserProfile(page, action)
	}
}

func (d *desktop) switchBrowserProfile(page *browserPage, profile string) {
	if page.tab.ProfileID == profile {
		return
	}
	if page.pendingAddress != "" && !validBrowserURL(page.pendingAddress) {
		page.pendingAddress = ""
	}
	address := page.displayedAddress()
	d.closeBrowserGuest(page)
	page.tab.ProfileID = profile
	page.loading, page.back, page.forward = false, false, false
	page.failed = address != "" && !validBrowserURL(address)
	if page.pendingAddress == blankBrowserPage {
		page.pendingAddress = ""
		d.saveBrowserAddressWithoutGuest(page, blankBrowserPage)
	}
	if !page.failed && address != "" {
		d.openBrowserGuest(browserKey{page.tab.WorkspaceID, page.tab.ID}, page, address)
	}
	d.saveBrowserSoon(page)
}

func (page *browserPage) closeFind() {
	if !page.find {
		return
	}
	page.find, page.focusFind = false, false
	page.searched = ""
	page.selectFirstMatch = false
	page.findCount, page.findIndex = 0, 0
	if page.page != nil {
		page.page.Send(b.StopFind, "", 0)
	}
}

func (d *desktop) openBrowserExternal(address string) {
	if validBrowserURL(address) && address != blankBrowserPage {
		if err := mygo.Shell.OpenExternal(address); err != nil {
			d.toasts.Show(u.ToastError, d.tr.BrowserActionFailed(), u.ToastOptions{})
		}
	}
}

func (d *desktop) browserFindBar(ctx *n.Context, page *browserPage) {
	t, tr := d.theme, d.tr
	panel := n.Row(ctx.Key("browser-find")).Absolute().Top(8).Right(8).Width(448).MaxWidthPercent(98).ZIndex(30).
		Padding(6).Gap(4).AlignItems(n.Center).Radius(10).Border(1, t.Tokens.Color("edge")).
		Background(t.Tokens.Color("popover")).TextColor(t.Tokens.Color("popover-foreground")).Label(tr.EditorFind())
	t.Tokens.Elevate(panel, "overlay")
	panel.Children(func() {
		var input n.Element
		t.InputGroup(ctx.Key("field"), u.InputGroupOptions{Label: tr.EditorFind()}, func(group *u.InputGroupContent) {
			input = group.Input(&page.query, u.FieldOptions{Label: tr.EditorFind(), Placeholder: tr.EditorFind()})
			if page.focusFind {
				input.Focus().SetTextSelection(0, len([]rune(page.query)))
				page.focusFind = false
			}
		}).Width(0).Grow(1)
		if page.page != nil && page.searched != page.query && !input.Composing() {
			page.query = truncateBrowserText(page.query, 2048)
			page.findCount, page.findIndex = 0, 0
			page.searched = page.query
			page.selectFirstMatch = page.query != ""
			if page.query == "" {
				page.page.Send(b.StopFind, "", 0)
			} else {
				page.page.Send(b.Find, page.query, 0)
			}
		}
		count := ""
		if page.query != "" {
			count = fmt.Sprintf("%d/%d", page.findIndex, page.findCount)
		}
		n.Text(ctx, count).Width(56).TextAlign(n.Center).FontFeatures("tnum").FontSize(t.UIFontSize - 2).TextColor(t.Tokens.Color("muted-foreground"))
		disabled := page.page == nil || page.query == "" || page.findCount == 0
		previous := input.Focused() && ctx.Shortcut(n.Shift, n.KeyEnter)
		if (d.browserButton(ctx, tr.EditorPreviousMatch(), "ArrowUp01Icon", disabled) || previous) && !disabled {
			page.page.Send(b.Find, page.query, -1)
		}
		if (d.browserButton(ctx, tr.EditorNextMatch(), "ArrowDown01Icon", disabled) || input.Submitted() && !previous) && !disabled {
			page.page.Send(b.Find, page.query, 1)
		}
		if d.browserButton(ctx, tr.CommonClose(), "Cancel01Icon", false) || input.Focused() && ctx.Shortcut(0, n.KeyEscape) {
			page.closeFind()
			if page.page != nil {
				page.focusPage = true
			}
		}
	})
}

func (d *desktop) browserRecent(ctx *n.Context, page *browserPage) {
	t, tr := d.theme, d.tr
	entries := d.data.Session.Browser.RecentEntries
	if len(entries) == 0 {
		n.Column(ctx).Fill().MinWidth(0).Center().Padding(24).Gap(12).Children(func() {
			n.Row(ctx).Size(40, 40).Center().Radius(10).Background(t.Tokens.Color("well")).Children(func() {
				n.Icon(ctx, icons.Get("Globe02Icon", false)).Size(24, 24)
			})
			n.Text(ctx, tr.BrowserNoPreviewTitle()).FontSize(t.UIFontSize + 2).FontWeight(600)
			n.Text(ctx, tr.BrowserNoPreviewDescription()).TextAlign(n.Center).TextColor(t.Tokens.Color("muted-foreground"))
			t.InputGroup(ctx.Key("blank-address"), u.InputGroupOptions{Label: tr.BrowserAddress()}, func(group *u.InputGroupContent) {
				group.Addon(u.InlineStart, func() {
					n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16)
				})
				if group.Input(&page.blankAddress, u.FieldOptions{Label: tr.BrowserAddress(), Placeholder: tr.BrowserAddressEmptyPlaceholder()}).Submitted() {
					d.navigateBrowser(page, resolveBrowserAddress(page.blankAddress))
				}
			}).MaxWidth(576).Height(40)
		})
		return
	}
	n.Scroll(ctx).Fill().MinHeight(0).Children(func() {
		n.Column(ctx).FillWidth().AlignItems(n.Center).Padding(32, 20).Children(func() {
			n.Column(ctx).FillWidth().MaxWidth(576).Gap(12).Children(func() {
				n.Row(ctx).Gap(8).AlignItems(n.Center).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
					n.Icon(ctx, icons.Get("Globe02Icon", false)).Size(16, 16)
					n.Text(ctx, tr.BrowserRecentlyUsed()).FontWeight(500)
				})
				n.Column(ctx).FillWidth().Radius(12).Border(1, t.Tokens.Color("edge")).Children(func() {
					for i, entry := range entries[:min(8, len(entries))] {
						if i > 0 {
							n.Box(ctx).FillWidth().Height(1).Background(t.Tokens.Color("edge"))
						}
						n.Row(ctx.Key(entry.URL)).FillWidth().AlignItems(n.Center).Padding(0, 8).Children(func() {
							label := entry.URL
							if entry.Title != nil {
								label = *entry.Title
							}
							if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Children: func() {
								n.Icon(ctx, icons.Get("Globe02Icon", false)).Size(20, 20).TextColor(t.Tokens.Color("muted-foreground"))
								n.Column(ctx).MinWidth(0).AlignItems(n.Start).Children(func() {
									n.Text(ctx, label).SingleLine().FontWeight(500)
									n.Text(ctx, entry.URL).SingleLine().FontSize(t.UIFontSize - 2).TextColor(t.Tokens.Color("muted-foreground"))
								})
							}}).Grow(1).MinWidth(0).Height(52).Justify(n.Start).Clicked() {
								d.navigateBrowser(page, entry.URL)
							}
							if d.browserButton(ctx, tr.BrowserRemoveRecent(), "Cancel01Icon", false) {
								d.reconcileWorkspaceSession(page.tab.WorkspaceID, func(previous *c.WorkspaceSession) *c.WorkspaceSession {
									next := *previous
									next.Browser.RecentEntries = slices.DeleteFunc(slices.Clone(previous.Browser.RecentEntries), func(e c.BrowserRecentEntry) bool { return e.URL == entry.URL })
									return &next
								}, nil)
							}
						})
					}
				})
			})
		})
	})
}

func (d *desktop) retryBrowserWindowClose() {
	time.AfterFunc(30*time.Millisecond, func() { mygo.RunOnMain(func() { d.window.Close() }) })
}
