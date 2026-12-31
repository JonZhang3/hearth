package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	"golang.org/x/net/publicsuffix"
)

const blankBrowserPage = "about:blank"

var browserAddressScheme = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://`)
var loopbackBrowserAddress = regexp.MustCompile(`(?i)^(localhost|127\.0\.0\.1|\[::1\])(:[0-9]+)?([/?#].*)?$`)
var bareBrowserAddress = regexp.MustCompile(`^([\w-]+(?:\.[\w-]+)*\.?)(:[0-9]+)?([/?#].*)?$`)
var browserSearchEscapes = strings.NewReplacer("+", "%20", "%21", "!", "%27", "'", "%28", "(", "%29", ")", "%2A", "*")

// resolveBrowserAddress treats address bar input as a URL only when it names
// a scheme, a file, a loopback or IP host, an explicit port, a host with a
// public or private-network suffix, or a single-label host followed by a path.
// Anything else searches Google. A file the browser cannot show still counts as
// an address, so its path is never sent to a search engine.
func resolveBrowserAddress(value string) string {
	value = strings.TrimSpace(value)
	switch {
	case value == "", value == blankBrowserPage:
		return blankBrowserPage
	case len(value) >= 5 && strings.EqualFold(value[:5], "file:"):
		if parsed, err := url.Parse(value); err == nil {
			if strings.EqualFold(parsed.Host, "localhost") {
				parsed.Host = ""
			}
			parsed.OmitHost = false
			return parsed.String()
		}
		return value
	case browserAddressScheme.MatchString(value):
		return value
	case strings.HasPrefix(value, "~/"):
		if home, err := os.UserHomeDir(); err == nil {
			return fileURL(filepath.Join(home, value[2:]))
		}
		return fileURL(value)
	case filepath.IsAbs(value):
		return fileURL(value)
	case loopbackBrowserAddress.MatchString(value):
		return "http://" + value
	case bareBrowserHost(value):
		return "https://" + value
	default:
		return "https://www.google.com/search?q=" + browserSearchEscapes.Replace(url.QueryEscape(value))
	}
}

func bareBrowserHost(value string) bool {
	match := bareBrowserAddress.FindStringSubmatch(value)
	if match == nil {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(match[1]), ".")
	if match[2] != "" || net.ParseIP(host) != nil && strings.Count(host, ".") == 3 {
		return true
	}
	if !strings.Contains(host, ".") {
		return strings.HasPrefix(match[3], "/") && strings.ContainsAny(host, "abcdefghijklmnopqrstuvwxyz")
	}
	// An unlisted suffix comes back as the last label alone, not ICANN-managed.
	// Hosting suffixes such as github.io are listed but not ICANN-managed.
	suffix, icann := publicsuffix.PublicSuffix(host)
	if icann || strings.Contains(suffix, ".") {
		return true
	}
	switch suffix {
	case "local", "localhost", "internal", "test", "lan", "home", "corp":
		return true
	}
	return false
}

// validPageURL reports whether a Browser Tab may show an address: a website, a
// local page, or the blank page. Addresses that come from a website or an Agent
// must pass validBrowserURL, which leaves out files on this computer.
func validPageURL(value string) bool {
	return validBrowserURL(value) || localPagePath(value) != ""
}

// isLocalPage reports whether a file is a web page, the only kind of file a
// Browser Tab shows.
func isLocalPage(path string) bool {
	extension := strings.ToLower(filepath.Ext(path))
	return extension == ".html" || extension == ".htm"
}

func fileURL(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

// localPageURL is the address of a web page on this computer, or empty when a
// Browser Tab cannot show the file, such as one on a network share.
func localPageURL(path string) string {
	if address := fileURL(path); localPagePath(address) != "" {
		return address
	}
	return ""
}

// localPagePath is the file a local page address names, or empty.
func localPagePath(value string) string {
	if len(value) > 16_384 {
		return ""
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "file" || parsed.Host != "" || parsed.User != nil ||
		!strings.HasPrefix(parsed.Path, "/") || strings.HasPrefix(parsed.Path, "//") || strings.ContainsRune(parsed.Path, 0) || !isLocalPage(parsed.Path) {
		return ""
	}
	path := parsed.Path
	if runtime.GOOS == "windows" {
		path = strings.TrimPrefix(path, "/")
	}
	return filepath.FromSlash(path)
}

// resolveLocalPage follows links to the file a page address names. The system
// opens a file by what it is, so a link named like a page must not reach a
// script or an application.
func resolveLocalPage(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || !isLocalPage(resolved) {
		return "", errors.New("the file is not a web page")
	}
	return resolved, nil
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

type browserKey struct{ worktree, tab string }

type browserEvent struct {
	key        browserKey
	generation uint64
	event      b.Event
}

type browserWorktree struct {
	edit         *annotationEditRequest
	agents       map[string]*browserAgentLease
	agentUse     uint64
	uploadPicker *browserUploadPicker
	diagnostics  browserAgentDiagnosticQueue
	agentReplies map[int]browserAgentReply
	downloads    map[browserDownloadKey]*downloadTask
	// downloadsDirectory replaces the user's Downloads folder in tests.
	downloadsDirectory      string
	agentCall               int
	beforeAgentClickRecheck func(context.Context, *browserAgentLease) error
	startupError            error
	engine                  b.Engine
	root                    string
	profileRoot             string
	profileVersions         map[string]string
	temporaryVersions       map[string]string
	clearData               browserClearDataState
	available               bool
	pages                   map[browserKey]*browserPage
	// popupProfiles names the private profile a new-window Tab shares with the
	// page that opened it. It lasts as long as that in-memory profile.
	popupProfiles map[browserKey]string
	// networks holds one network per SSH host for the app's lifetime.
	networks    map[string]*b.RemoteProxy
	closingTabs map[browserKey]bool
	events      []browserEvent
	generation  uint64
	preparing   bool
	// warming starts the engine without a page waiting for it.
	warming       bool
	warmupFailed  bool
	quitRequested bool
	closing       bool
	redrawPending bool
}

func (browser *browserWorktree) canOpenLinks() bool {
	return browser.available && browser.startupError == nil
}

func (browser *browserWorktree) guestStartupBlocked() bool {
	return browser.quitRequested || browser.closing
}

type browserPage struct {
	pointerSequence uint64
	agentStatus     *browserAgentStatus
	// agentDownload is the Agent waiting for this page's next download.
	agentDownload              *browserAgentLease
	downloadSites              browserDownloadSites
	annotation                 *browserAnnotationSession
	device                     browserDeviceState
	agentStarting, remoteGuest bool
	// remoteStarting is a window of an SSH page until it leaves the blank page
	// it starts on, which it must while its network is set up.
	remoteStarting                              bool
	agentOwner                                  string
	rendererFrames                              map[string]c.BrowserRendererUsage
	visible                                     bool
	icon                                        n.ImageSource
	tab                                         c.BrowserTab
	profileScopeID, storageProfile              string
	page                                        *b.Page
	dialog                                      *browserDialog
	generation                                  uint64
	address, pendingAddress, blankAddress       string
	query, searched                             string
	loading, back, forward, failed              bool
	find, focusAddress, focusFind               bool
	addressEditing, focusPage, selectFirstMatch bool
	findCount, findIndex                        int
	findPending                                 bool
	menu                                        u.ContextMenuState
	dirty, recordRecent                         bool
	recordSubmittedAddress                      bool
	timer                                       *time.Timer
}

func (d *desktop) mountBrowser(root string) {
	d.browser.root = root
	d.browser.available = b.Available()
	d.browser.pages = make(map[browserKey]*browserPage)
	d.resetBrowserAgents()
}

func (d *desktop) createBrowser() {
	d.createBrowserAt(blankBrowserPage)
}

func (d *desktop) createBrowserAt(address string) string {
	if !d.browser.available || d.data == nil || d.data.Session == nil || d.worktreeBusy(d.data.Session.WorktreeID) || !validPageURL(address) {
		return ""
	}
	session := d.data.Session
	tab := newBrowserTab(session.WorktreeID, address, "default")
	d.changeChatView(session.WorktreeID, func(current *c.ChatView) (*c.ChatView, error) {
		return core.InsertViewSidebarTab(current, tab)
	})
	return tab.ID
}

func newBrowserTab(worktree, address, profile string) *c.BrowserTab {
	return &c.BrowserTab{
		ViewTabBase: c.ViewTabBase{ID: uuid.NewString(), Kind: "browser", Title: "New Browser", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
		WorktreeID:  worktree, URL: address, ProfileID: profile,
		Viewport: c.BrowserViewport{Mode: "fill"}, Zoom: 1, ColorScheme: "system",
	}
}

// openBrowserPopup opens a link the page sent to a new window in a Browser
// Tab beside the page, with the page's profile. When no Tab can open, the
// link goes to the system browser rather than being dropped. An SSH page's
// link means something only in that page's network, so it never leaves it.
func (d *desktop) openBrowserPopup(opener *browserPage, address string, background bool) {
	// Only a local page may open another one; a website must not reach files.
	if (!validBrowserURL(address) || address == blankBrowserPage) && (localPagePath(address) == "" || localPagePath(opener.tab.URL) == "") {
		return
	}
	remote := opener.remoteGuest
	unopened := func() {
		if remote {
			d.toasts.Show(u.ToastError, d.tr.BrowserActionFailed(), u.ToastOptions{})
			return
		}
		d.openBrowserExternal(opener.tab.WorktreeID, address)
	}
	session := d.data.Session
	if session == nil || session.WorktreeID != opener.tab.WorktreeID || d.worktreeBusy(session.WorktreeID) || !viewHasTab(session, opener.tab.ID) {
		unopened()
		return
	}
	tab := newBrowserTab(session.WorktreeID, address, opener.tab.ProfileID)
	key := browserKey{tab.WorktreeID, tab.ID}
	release := func() { d.releasePrivateProfile(key) }
	if remote {
		// The address and its network do not outlast this run.
		tab.URL = blankBrowserPage
		page := d.openRemoteWindow(opener, tab, address)
		release = func() { d.releaseBrowserPage(key, page) }
	} else {
		d.sharePrivateProfile(opener, key)
	}
	d.changeChatView(session.WorktreeID, func(current *c.ChatView) (*c.ChatView, error) {
		next, err := core.InsertViewTabBeside(current, tab, opener.tab.ID, background)
		if err != nil {
			mygo.RunOnMain(release)
		} else if !viewHasTab(next, tab.ID) {
			// The page closed or moved before the write ran.
			mygo.RunOnMain(func() {
				release()
				unopened()
			})
		}
		return next, err
	})
}

// openRemoteWindow gives a window opened from an SSH Agent's page that page's
// session, which lasts until the last of them closes.
func (d *desktop) openRemoteWindow(opener *browserPage, tab *c.BrowserTab, address string) *browserPage {
	d.sharePrivateProfile(opener, browserKey{tab.WorktreeID, tab.ID})
	page := d.browserView(tab)
	page.remoteGuest = true
	page.tab.URL, page.address, page.pendingAddress, page.focusAddress = address, address, address, false
	return page
}

func (d *desktop) browserView(tab *c.BrowserTab) *browserPage {
	key := browserKey{tab.WorktreeID, tab.ID}
	if page := d.browser.pages[key]; page != nil {
		return page
	}
	d.browser.generation++
	page := &browserPage{tab: *tab, generation: d.browser.generation, focusAddress: tab.URL == blankBrowserPage}
	page.tab.Viewport = restoreBrowserViewport(page.tab.Viewport)
	page.menu.Width, page.menu.AlignEnd = 240, true
	if tab.URL != blankBrowserPage {
		page.address = tab.URL
		// Older private SSH tabs stored the forwarded address without ownership.
		// Keep it available for explicit entry, but never auto-load a reused port.
		// A link just opened from a live page is not such an address.
		if _, popup := d.browser.popupProfiles[key]; tab.ProfileID == "private" && !popup {
			if host, ok := d.chatWorktreeHost(tab.WorktreeID); ok && host.Kind == "ssh" {
				if address, err := url.Parse(tab.URL); err == nil && address.Hostname() == "127.0.0.1" && address.Port() != "" {
					page.tab.URL, page.tab.Title, page.tab.FaviconURL = blankBrowserPage, "New Browser", nil
					page.focusAddress = true
				}
			}
		}
	}
	d.browser.pages[key] = page
	return page
}

func (d *desktop) openBrowserGuest(key browserKey, page *browserPage, address string) {
	if d.quitRequest != nil || d.browser.guestStartupBlocked() || d.browser.closingTabs[key] || page.page != nil || (address == blankBrowserPage && (d.browser.edit == nil || d.browser.edit.tab != key.tab)) || !page.canShow(address) {
		return
	}
	if errors.Is(d.browser.startupError, b.ErrRestartRequired) {
		d.failBrowserStart(page, address)
		return
	}
	page.loading = true
	if d.browser.engine == nil {
		page.pendingAddress = address
		if !d.browser.clearData.busy {
			d.prepareBrowserEngine()
		}
		return
	}
	profile, err := d.browserGuestProfile(key, page)
	if err != nil {
		d.failBrowserStart(page, address)
		log.Printf("Start SSH browser network: %v", err)
		return
	}
	base := d.browserProfileBase(key, page)
	if strings.HasPrefix(base, "private-chat-") {
		if d.browser.temporaryVersions == nil {
			d.browser.temporaryVersions = make(map[string]string)
		}
		if _, known := d.browser.temporaryVersions[base]; !known {
			d.browser.temporaryVersions[base] = ""
		}
	}
	generation := page.generation
	guestURL := address
	// Nothing may load before the page is restricted to its host.
	remoteWindow := page.remoteGuest && page.agentOwner == "" && address != blankBrowserPage
	if page.agentStarting || remoteWindow {
		guestURL = blankBrowserPage
	}
	guest, err := d.browser.engine.Open(d.window, profile, guestURL, func(event b.Event) {
		// The page may have moved with its Chat since it opened.
		key := browserKey{page.tab.WorktreeID, page.tab.ID}
		if event.Kind == b.AutomationReply {
			if page.generation == generation && event.A == page.device.call {
				d.finishBrowserDeviceRequest(page, event.A, event.B != 0)
			} else if wait, ok := d.browser.agentReplies[event.A]; ok {
				wait.ch <- event
				delete(d.browser.agentReplies, event.A)
			}
			return
		}
		if event.Kind == b.AutomationEvent {
			if page.generation == generation && strings.HasPrefix(event.Text, browserDownloadEventPrefix) {
				d.receiveBrowserDownload(key, page, event.Text)
			} else if page.generation == generation {
				if lease := d.browser.agents[page.agentOwner]; lease != nil {
					d.receiveBrowserAgentEvent(lease, event.Text)
				}
			}
			return
		}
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
	page.storageProfile = d.browserStorageProfile(key, page)
	if remoteWindow {
		page.remoteStarting = true
		guest.Send(b.RestrictToHost, "", 0)
		guest.Send(b.Navigate, address, 0)
	}
	if !page.visible {
		guest.Send(b.Visible, "", 0)
	}
	page.syncPageZoom(true)
}

func (d *desktop) prepareBrowserEngine() {
	if d.browser.preparing {
		return
	}
	d.browser.preparing = true
	start := func(root string) (b.Engine, error) {
		return b.StartWithLanguage(root, d.browserLanguage())
	}
	if root := d.browser.profileRoot; root != "" {
		d.finishBrowserPreparation(root, nil, start)
		return
	}
	root := d.browser.root
	go func() {
		preparedRoot, err := b.PrepareDataRoot(root)
		var versions map[string]string
		if err == nil {
			versions, err = b.ReadProfileVersions(preparedRoot)
		}
		if err == nil {
			if purgeErr := b.PurgeRetiredProfiles(preparedRoot, versions); purgeErr != nil {
				log.Printf("Remove retired browser profiles: %v", purgeErr)
			}
		}
		mygo.RunOnMain(func() {
			if err == nil {
				d.browser.profileRoot, d.browser.profileVersions = preparedRoot, versions
			}
			if afterPreparation := d.browser.clearData.afterPreparation; afterPreparation != nil {
				d.browser.clearData.afterPreparation = nil
				if err == nil {
					// Pending guests must use the reset version when the engine first starts.
					d.browser.preparing = false
					afterPreparation(nil)
					return
				}
				afterPreparation(err)
			}
			d.finishBrowserPreparation(preparedRoot, err, start)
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
		d.browser.preparing, d.browser.warming = false, false
		// Pages skipped here have no guest to report progress. Reactivating
		// the tab requests the guest again and restores the loading state.
		for _, page := range d.browser.pages {
			if page.page == nil {
				page.loading = false
			}
		}
	}()
	pending := func(key browserKey, page *browserPage) bool {
		return !d.browser.closingTabs[key] && page.pendingAddress != "" && page.guestAddress() != "" && (d.browserActive(key) || page.agentOwner != "")
	}
	waiting := false
	for key, page := range d.browser.pages {
		waiting = waiting || pending(key, page)
	}
	if err == nil && d.quitRequest == nil && !d.browser.guestStartupBlocked() {
		if waiting || d.browser.warming {
			d.browser.engine, err = start(root)
			// A new engine has no routing table yet.
			d.keymap.guestSpec = ""
			d.syncGuestShortcuts()
		}
	}
	// Only an actual engine startup clears a previous failure. Preparation
	// can finish successfully after its last eligible tab has gone away.
	// A retryable failure no page waited for leaves links and Agents enabled,
	// so the first real use makes its own attempt.
	if err != nil && !waiting && !errors.Is(err, b.ErrRestartRequired) {
		d.browser.warmupFailed = true
	} else if err != nil || d.browser.engine != nil {
		d.browser.startupError = err
	}
	if d.quitRequest != nil || d.browser.guestStartupBlocked() {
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
	d.failBrowserPageReplies(page, "")
	d.endBrowserPageDownloads(page)
	page.agentDownload = nil
	d.closeAnnotation(page)
	page.closeFind()
	d.detachBrowserAgent(page)
	page.remoteStarting = false
	page.dialog = nil
	d.browser.generation++
	page.generation = d.browser.generation
	page.rendererFrames = nil
	page.storageProfile = ""
	page.device.resetGuest()
	if page.page != nil {
		page.page.Close()
		page.page = nil
	}
	page.visible = false
	if page.remoteGuest {
		page.remoteGuest = false
		d.releaseRemoteProfile(browserKey{page.tab.WorktreeID, page.tab.ID})
		page.failed, page.loading, page.back, page.forward = false, false, false, false
		page.pendingAddress, page.address, page.blankAddress = "", "", ""
		page.tab.URL, page.tab.Title, page.tab.FaviconURL = blankBrowserPage, "New Browser", nil
		page.icon = nil
	}
}

func privateBrowserProfile(key browserKey) string {
	return fmt.Sprintf("private-%x", sha256.Sum256([]byte(key.worktree+"\x00"+key.tab)))
}

// privateTabProfile is the private profile a Tab uses: its own, or that of the
// page that opened it in a new window.
func (d *desktop) privateTabProfile(key browserKey) string {
	if profile := d.browser.popupProfiles[key]; profile != "" {
		return profile
	}
	return privateBrowserProfile(key)
}

// sharePrivateProfile keeps a new-window Tab signed in where its opener is.
func (d *desktop) sharePrivateProfile(opener *browserPage, popup browserKey) {
	key := browserKey{opener.tab.WorktreeID, opener.tab.ID}
	profile := d.privateTabProfile(key)
	if d.browserProfileBase(key, opener) != profile {
		return
	}
	if d.browser.popupProfiles == nil {
		d.browser.popupProfiles = make(map[browserKey]string)
	}
	d.browser.popupProfiles[popup] = profile
}

// releaseRemoteProfile ends an SSH Agent's session with the last page in it.
// The Tab stays, and starts over under its own profile.
func (d *desktop) releaseRemoteProfile(key browserKey) {
	profile := d.privateTabProfile(key)
	delete(d.browser.popupProfiles, key)
	for other, page := range d.browser.pages {
		if other != key && page.remoteGuest && d.privateTabProfile(other) == profile {
			return
		}
	}
	if d.browser.engine != nil {
		d.browser.engine.ReleasePrivateProfile(profile)
	}
}

// releasePrivateProfile drops a closed Tab's private profile once no other Tab
// shares it.
func (d *desktop) releasePrivateProfile(key browserKey) {
	profile := d.privateTabProfile(key)
	delete(d.browser.popupProfiles, key)
	for other := range d.browser.pages {
		if other != key && d.privateTabProfile(other) == profile {
			return
		}
	}
	for _, shared := range d.browser.popupProfiles {
		if shared == profile {
			return
		}
	}
	if d.browser.engine != nil {
		d.browser.engine.ReleasePrivateProfile(profile)
	}
}

func (d *desktop) closeBrowserTab(tab *c.BrowserTab) {
	key := browserKey{tab.WorktreeID, tab.ID}
	if !d.beginClosingBrowserTab(key) {
		return
	}
	d.worktreeWrites = append(d.worktreeWrites, viewWrite{
		worktreeID: key.worktree,
		transform: func(current *c.ChatView) (*c.ChatView, error) {
			return core.RemoveViewTab(current, key.tab)
		},
		finished: func() { delete(d.browser.closingTabs, key) },
	})
	d.flushWorktreeWrites()
}

// beginClosingBrowserTab suppresses guest startup while the tab still exists
// in the durable session and retires its Agent leases, including one whose
// page does not exist yet, so a pending call cannot create a guest for the
// removed tab. It reports false when the tab is already closing.
func (d *desktop) beginClosingBrowserTab(key browserKey) bool {
	if d.browser.closingTabs[key] {
		return false
	}
	if d.browser.closingTabs == nil {
		d.browser.closingTabs = make(map[browserKey]bool)
	}
	d.browser.closingTabs[key] = true
	if page := d.browser.pages[key]; page != nil {
		d.releaseBrowserAgent(page)
	}
	for _, lease := range d.browser.agents {
		if lease.key == key {
			d.releaseBrowserAgentLease(lease)
		}
	}
	return true
}

func (d *desktop) releaseBrowserPage(key browserKey, page *browserPage) {
	if page.timer != nil {
		page.timer.Stop()
	}
	d.closeBrowserGuest(page)
	// The tab can still own an in-memory context after switching profiles.
	d.releasePrivateProfile(key)
	delete(d.browser.pages, key)
}

func (d *desktop) releaseClosedBrowsers(before, after *c.ChatView) {
	if before == nil || after == nil || before.WorktreeID != after.WorktreeID {
		return
	}
	closed := func(key browserKey) bool {
		return key.worktree == before.WorktreeID && viewHasTab(before, key.tab) && !viewHasTab(after, key.tab)
	}
	for key, page := range d.browser.pages {
		if closed(key) {
			d.releaseBrowserPage(key, page)
		}
	}
	// A link opened in the background may close before its page is shown.
	for key := range d.browser.popupProfiles {
		if closed(key) {
			d.releasePrivateProfile(key)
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
	return d.browser.engine == nil || d.browser.engine.Drain(d.resumeApplicationClose)
}

func (d *desktop) processBrowserEvents() {
	d.browser.redrawPending = false
	for key, page := range d.browser.pages {
		// A hidden page keeps its annotation suspended. It ends with its guest,
		// or when the page is presented in a view other than its own.
		if s := page.annotation; s != nil && (!d.annotationAttached(page, s) || d.browserActive(key) && !d.annotationVisible(page, s)) {
			d.closeAnnotation(page)
		}
		if page.visible && !d.browserActive(key) {
			page.closeFind()
			if page.page != nil {
				page.clearBrowserPointer()
				page.page.Send(b.Visible, "", 0)
				presentAnnotationCanvasPage(page, page.annotation, false)
				if page.agentOwner != "" {
					page.updateBrowserAgentSurface()
				}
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
			page.trackRendererFrame(item.key.worktree, event)
		case b.Loading:
			page.loading, page.back, page.forward = event.A != 0, event.B != 0, event.C != 0
			if !page.loading && !page.failed && !page.remoteStarting {
				page.pendingAddress = ""
			}
		case b.Address:
			if page.remoteStarting && event.Text == blankBrowserPage {
				continue
			}
			page.remoteStarting = false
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
			page.device.ready = true
			if s := page.annotation; s != nil && s.canvas != nil {
				s.navigated = true
				if !s.showCanvas && s.canvasReady {
					d.showAnnotationCanvas(page, s, true)
				}
			} else {
				d.closeAnnotation(page)
			}
			if page.page != nil {
				page.clearBrowserPointer()
			}
			page.failed = false
			page.closeFind()
			if page.visible {
				page.syncPageZoom(true)
			}
			d.syncBrowserDevice(page)
		case b.GuestClosed:
			// The host has already destroyed this ID. Retire the generation so
			// neither queued events nor a new navigation reuse its handle.
			page.page = nil
			d.closeBrowserGuest(page)
			page.failed, page.loading, page.back, page.forward = true, false, false, false
		case b.LoadError, b.Crash:
			if event.Kind == b.Crash {
				d.failBrowserPageReplies(page, "")
				d.releaseBrowserAgent(page)
				page.dialog = nil
				page.device.resetGuest()
			}
			page.failed, page.loading = true, false
			if event.Kind == b.LoadError && validPageURL(event.Text) {
				page.pendingAddress = event.Text
				page.recordRecent = false
			}
		case b.FindResult:
			// Chromium's FindTabHelper drops replies from superseded search sessions.
			if page.page != nil && page.find && page.query != "" && page.query == page.searched {
				if event.A >= 0 {
					page.findCount = event.A
				}
				if event.B >= 0 {
					page.findIndex = event.B
				}
				if event.C != 0 {
					page.findPending = false
					if page.selectFirstMatch && page.findCount > 0 && page.findIndex == 0 {
						page.findPending = true
						page.page.Send(b.Find, page.query, 1)
					}
					page.selectFirstMatch = false
				}
			}
		case b.DialogChanged:
			page.dialog = newBrowserDialog(event.Text)
		case b.Popup:
			if d.browserActive(item.key) {
				d.openBrowserPopup(page, event.Text, event.A != 0)
			}
		case b.Shortcut:
			if d.browserActive(item.key) {
				d.browserGuestShortcut(page, event.A, event.B != 0)
			}
		}
	}
}

func (p *browserPage) trackRendererFrame(worktree string, event b.Event) {
	switch event.Kind {
	case b.RendererFrameAttached:
		if p.rendererFrames == nil {
			p.rendererFrames = make(map[string]c.BrowserRendererUsage)
		}
		p.rendererFrames[event.Text] = c.BrowserRendererUsage{}
	case b.RendererFrameIdentified:
		frame, identity, ok := strings.Cut(event.Text, "\n")
		if _, attached := p.rendererFrames[frame]; !ok || !attached || identity == "" {
			return
		}
		if event.A == 0 {
			p.rendererFrames[frame] = c.BrowserRendererUsage{RendererToken: identity, WorktreeID: worktree}
		} else if value, err := strconv.ParseInt(identity, 10, 64); err == nil && value > 0 && event.A > 0 {
			p.rendererFrames[frame] = c.BrowserRendererUsage{PID: event.A, StartedAtUS: value, WorktreeID: worktree}
		}
	case b.RendererFrameDetached:
		delete(p.rendererFrames, event.Text)
	}
}

// Capture all open guests, including hidden pages from other Worktrees.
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
			if renderer.PID == 0 && renderer.RendererToken == "" {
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
	s := d.presentedChatView()
	if d.settings.open || s == nil || s.WorktreeID != key.worktree {
		return false
	}
	active := mainViewActiveTab(s)
	if containsTool(s.Sidebar.TabIDs, key.tab) {
		if !s.Sidebar.Visible {
			return false
		}
		active = s.Sidebar.ActiveTabID
	}
	return active != nil && *active == key.tab
}

func truncateBrowserText(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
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
			if d.browser.pages[browserKey{page.tab.WorktreeID, page.tab.ID}] == page {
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
	// The remote guest's restrictions exist only for this binding. Restoring
	// even a public URL would load the document without them.
	if page.remoteGuest {
		browser.URL, browser.Title, browser.FaviconURL = blankBrowserPage, "New Browser", nil
		recordRecent = false
	}
	if agent := d.browser.agents[page.agentOwner]; agent != nil && (!agent.existingTab || !d.browserAgentViewPresented(agent)) {
		view := agent.view
		d.worktreeWrites = append(d.worktreeWrites, viewWrite{worktreeID: browser.WorktreeID, browserSave: true, run: func(ctx context.Context) (*c.ChatView, error) {
			request := c.BrowserAgentTabInput{WorktreeID: browser.WorktreeID, ViewID: view, TabID: browser.ID,
				Metadata: &c.BrowserAgentTabMetadata{URL: browser.URL, Title: browser.Title, FaviconURL: browser.FaviconURL, Zoom: &browser.Zoom, Viewport: &browser.Viewport}}
			var saved c.BrowserTab
			err := d.client.Request(ctx, "chatView.browserAgentTab", request, &saved)
			if err != nil {
				return nil, nil
			}
			return d.client.GetChatView(ctx, browser.WorktreeID)
		}})
		d.flushWorktreeWrites()
		return
	}
	d.worktreeWrites = append(d.worktreeWrites, viewWrite{
		worktreeID: browser.WorktreeID, browserSave: true,
		transform: func(previous *c.ChatView) (*c.ChatView, error) {
			next := *previous
			for i, item := range previous.Tabs {
				if current, ok := item.(*c.BrowserTab); ok && current.ID == browser.ID {
					copy := *current
					copy.URL, copy.Title, copy.FaviconURL = browser.URL, browser.Title, browser.FaviconURL
					copy.Zoom, copy.ProfileID = browser.Zoom, browser.ProfileID
					copy.Viewport = browser.Viewport
					next.Tabs = slices.Clone(previous.Tabs)
					next.Tabs[i] = &copy
					if recordRecent && browser.URL != blankBrowserPage && validPageURL(browser.URL) {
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
				d.toastError(d.tr.ErrorTitlesSaveView(), err, "errors.generic")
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
	d.flushWorktreeWrites()
}

func (d *desktop) flushBrowserBeforeClose() bool {
	for _, page := range d.browser.pages {
		d.saveBrowser(page)
	}
	return d.worktreeWriting || len(d.worktreeWrites) > 0
}

func (d *desktop) retryBrowserPage(page *browserPage) {
	address := page.displayedAddress()
	if address == "" {
		address = blankBrowserPage
	}
	d.closeBrowserGuest(page)
	d.navigateBrowser(page, address)
}

func (d *desktop) navigateBrowser(page *browserPage, address string) {
	d.invalidateBrowserAgentDocument(page)
	page.address = address
	page.pendingAddress = address
	if address == blankBrowserPage {
		page.address = ""
	}
	page.failed = false
	if !page.canShow(address) {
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
		d.openBrowserGuest(browserKey{page.tab.WorktreeID, page.tab.ID}, page, address)
	}
}

// canShow reports whether the page may load an address. A page on an SSH host is
// open to that host's Agent, which must not read files on this computer.
func (page *browserPage) canShow(address string) bool {
	return validPageURL(address) && (!page.remoteGuest || localPagePath(address) == "")
}

func (page *browserPage) guestAddress() string {
	if page.page == nil && !page.failed {
		if address := page.displayedAddress(); address != "" && page.canShow(address) {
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
	value = max(browserZoomMin, min(browserZoomMax, math.Round(value*10)/10))
	page.tab.Zoom = value
	page.syncPageZoom(false)
	d.saveBrowserSoon(page)
	d.window.Invalidate()
}

// browserGuestShortcut runs a command the CEF bridge routed from focused web
// content using the current keymap (see syncGuestShortcuts).
func (d *desktop) browserGuestShortcut(page *browserPage, command int, repeat bool) {
	if command < 0 || command >= len(d.keymap.guest) {
		return
	}
	entry := d.keymap.guest[command]
	definition, _ := shortcuts.Lookup(entry.id)
	switch {
	case definition.Scope == shortcuts.Browser:
		d.browserCommand(page, entry.id)
	case repeat && entry.id != shortcuts.TabRecentNext && entry.id != shortcuts.TabRecentPrevious:
	case d.runFileCommand(entry.id):
	default:
		// Window commands need the frame's context; the host takes the
		// keyboard back so a held modifier's release reaches the switcher.
		if page.page != nil {
			page.page.RestoreHostFocus()
		}
		if s := &d.keymap.switcher; !s.open && (entry.id == shortcuts.TabRecentNext || entry.id == shortcuts.TabRecentPrevious) {
			s.page = page
		}
		d.keymap.pendingGuest = append(d.keymap.pendingGuest, entry)
		if d.window != nil {
			d.window.Invalidate()
		}
	}
}

func (d *desktop) browserCommand(page *browserPage, id shortcuts.CommandID) {
	switch id {
	case shortcuts.BrowserAddress:
		if page.page != nil {
			page.page.RestoreHostFocus()
		}
		page.focusAddress = true
	case shortcuts.BrowserAnnotate:
		d.toggleAnnotation(page)
	case shortcuts.BrowserFind:
		if page.page == nil {
			return
		}
		page.page.RestoreHostFocus()
		page.find, page.focusFind = true, true
	case shortcuts.BrowserZoomIn:
		d.browserZoom(page, page.tab.Zoom+.1)
	case shortcuts.BrowserZoomOut:
		d.browserZoom(page, page.tab.Zoom-.1)
	case shortcuts.BrowserZoomReset:
		d.browserZoom(page, 1)
	case shortcuts.BrowserReload, shortcuts.BrowserHardReload, shortcuts.BrowserBack, shortcuts.BrowserForward:
		d.invalidateBrowserAgentDocument(page)
		if page.page == nil {
			if page.failed && (id == shortcuts.BrowserReload || id == shortcuts.BrowserHardReload) && !errors.Is(d.browser.startupError, b.ErrRestartRequired) {
				d.retryBrowserPage(page)
			}
			return
		}
		command := map[shortcuts.CommandID]b.Command{shortcuts.BrowserReload: b.Reload, shortcuts.BrowserHardReload: b.HardReload, shortcuts.BrowserBack: b.Back, shortcuts.BrowserForward: b.Forward}[id]
		page.page.Send(command, "", 0)
	}
}

func (d *desktop) browserContent(ctx *n.Context, tab *c.BrowserTab) {
	t, tr := d.theme, d.tr
	if !d.browser.available || d.browser.closing {
		n.Text(ctx, tr.BrowserNoPreviewDescription()).Padding(16)
		return
	}
	page := d.browserView(tab)
	if session := d.presentedChatView(); session != nil && session.WorktreeID == tab.WorktreeID {
		page.profileScopeID = session.Browser.ProfileScopeID
	}
	key := browserKey{tab.WorktreeID, tab.ID}
	active := d.browserActive(key)
	if address := page.guestAddress(); active && address != "" {
		d.openBrowserGuest(key, page, address)
	}
	if active {
		d.openPendingAnnotation(page)
		d.runPendingAnnotation(page)
		d.syncAnnotationAppearance(page)
		d.syncAnnotationPins(page)
	}
	if active && !page.visible {
		page.visible = true
		if page.page != nil {
			page.page.Send(b.Visible, "", 1)
			page.syncPageZoom(true)
			presentAnnotationCanvasPage(page, page.annotation, true)
		}
	}
	page.syncInterfaceZoom(ctx.Zoom())
	pane := n.Column(ctx).Fill().MinHeight(0).MinWidth(0)
	if pane.FocusWithin() {
		d.keymap.browserFocusSeen = true
	}
	if active && !d.projectAddOpen && !d.quickOpen.open {
		for _, command := range shortcuts.Commands() {
			if command.Scope == shortcuts.Browser && d.elementShortcut(pane, command.ID) {
				d.browserCommand(page, command.ID)
			}
		}
	}
	const (
		toolbarInset       = 8
		toolbarGap         = 4
		toolbarButtonWidth = 28 // icon-sm
		minAddressWidth    = 112
		// Five icon buttons and five gaps when the annotation action is visible.
		minAnnotationToolbarWidth = 2*toolbarInset + 5*(toolbarButtonWidth+toolbarGap) + minAddressWidth
	)
	width := pane.LayoutBounds().W
	lastWidth := n.Local(pane, "browser-toolbar-width", func() float32 { return -1 })
	if width != *lastWidth {
		*lastWidth = width
		ctx.AnimationFrame()
	}
	pane.Children(func() {
		toolbar := n.Row(ctx.Key("browser-toolbar")).FillWidth().Height(39).Shrink(0).PaddingX(toolbarInset).Gap(toolbarGap).AlignItems(n.Center)
		toolbar.Children(func() {
			if d.browserButton(ctx, tr.BrowserBack(), "ArrowLeft02Icon", !page.back || page.page == nil) {
				d.browserCommand(page, shortcuts.BrowserBack)
			}
			if d.browserButton(ctx, tr.BrowserForward(), "ArrowRight02Icon", !page.forward || page.page == nil) {
				d.browserCommand(page, shortcuts.BrowserForward)
			}
			label := tr.BrowserRefresh()
			if page.loading {
				label = tr.BrowserStop()
			}
			if d.browserControl(ctx, label, page.page == nil && (!page.failed || errors.Is(d.browser.startupError, b.ErrRestartRequired)), func() {
				t.RefreshIcon(ctx, page.loading)
			}) {
				if page.loading {
					page.page.Send(b.Stop, "", 0)
				} else {
					d.browserCommand(page, shortcuts.BrowserReload)
				}
			}
			d.browserAddressBar(ctx, page)
			if width >= minAnnotationToolbarWidth {
				d.annotationButton(ctx.Key("browser-annotate"), page)
			}
			d.browserDownloadsButton(ctx.Key("browser-downloads"))
			d.browserMenu(ctx.Key("browser-more"), page)
		})
		n.Box(ctx).FillWidth().Height(1).Shrink(0).Background(t.Tokens.Color("edge"))
		if page.tab.Viewport.Mode == browserDeviceMode {
			d.browserDeviceToolbar(ctx.Key("browser-device-toolbar"), page)
		}
		viewport := n.Box(ctx.Key("browser-viewport")).Grow(1).FillWidth().MinHeight(0).MinWidth(0)
		viewport.Children(func() {
			d.browserDeviceArea(ctx, page, viewport, active, func() {
				focusPage := page.focusPage
				page.focusPage = false
				s := page.annotation
				drawing := s != nil && s.showCanvas
				sharedSurface := page.page != nil && page.page.OpenOverlay != nil
				switch {
				case page.failed && (!drawing || !sharedSurface):
					n.Column(ctx).Fill().Center().Gap(8).Children(func() {
						if errors.Is(d.browser.startupError, b.ErrRestartRequired) {
							n.Text(ctx, tr.BrowserEngineRestartRequired()).Wrap()
							return
						}
						n.Text(ctx, tr.BrowserPageLoadFailed())
						if t.Button(ctx, u.ButtonOptions{Label: tr.EditorRetryFile(), Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
							d.retryBrowserPage(page)
						}
					})
				case page.tab.URL == blankBrowserPage && !page.loading && page.annotation == nil:
					d.browserRecent(ctx, page)
				case page.page != nil && active:
					view := page.page.View(ctx.Key(tab.ID)).Fill().MinHeight(0).MinWidth(0)
					if drawing && !sharedSurface {
						view.IgnoreInput(true).AccessHidden(true)
					}
					if page.dialog != nil {
						// The page waits on its dialog, which the keyboard follows from
						// the page, or from the toolbar whose Reload, Back or address
						// asked to leave. Elsewhere the user may be typing.
						leaving := page.dialog.Type == "beforeunload" && toolbar.FocusWithin()
						page.dialog.takeFocus = page.dialog.takeFocus || view.Focused() || leaving
						view.IgnoreInput(true)
					} else if focusPage {
						view.Focus()
						if drawing {
							s.canvas.guest.page.Send(b.Focus, "", 0)
						} else {
							page.page.Send(b.Focus, "", 0)
						}
					}
				}
				if active && s != nil && s.canvas != nil && !sharedSurface && (drawing || !s.canvasReady) {
					// A retained editor still owns its document, but an invisible
					// native web view must not cover the live page's input region.
					view := s.canvas.guest.page.View(ctx.Key("annotation-drawing")).Absolute().Fill()
					if !s.showCanvas {
						view.Opacity(0).IgnoreInput(true).AccessHidden(true)
					}
					if s.presented != nil && s.showCanvas {
						close(s.presented)
						s.presented = nil
					}
				}
			})
			if page.find && active {
				d.browserFindBar(ctx, page)
			}
			if active && page.page != nil && page.dialog != nil {
				d.browserDialogView(ctx.Key("browser-dialog"), page)
			}
			if active && page.agentStatus != nil && page.agentStatus.shown {
				d.browserAgentStatusBadge(ctx, page)
			}
		})
	})
}

func (d *desktop) browserAddressBar(ctx *n.Context, page *browserPage) {
	t, tr := d.theme, d.tr
	label := tr.BrowserAddress()
	if !page.addressEditing {
		// The page may have moved since the last frame, and no other may follow.
		page.address = page.displayedAddress()
	}
	t.InputGroup(ctx.Key("address"), u.InputGroupOptions{Label: label}, func(group *u.InputGroupContent) {
		address := group.Input(&page.address, u.FieldOptions{Label: label, Placeholder: tr.BrowserAddressPlaceholder()}).Height(28)
		if page.focusAddress {
			address.Focus().SetTextSelection(0, len([]rune(page.address)))
			page.focusAddress = false
			page.addressEditing = address.Focused()
		} else if !address.Focused() {
			page.addressEditing = false
		} else if !page.addressEditing {
			// MyGo updates its text selection on pointer release. Wait for it
			// before selecting the URL, and preserve an explicit drag selection.
			if button, pressed := address.PressedButton(); !pressed || button != 0 {
				start, end := address.TextSelection()
				if start == end || address.FocusVisible() {
					address.SetTextSelection(0, len([]rune(page.address)))
				}
				page.addressEditing = true
			}
		}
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
		if display := page.displayedAddress(); !address.Focused() && validPageURL(display) {
			group.Addon(u.InlineEnd, func() {
				if d.browserButton(ctx, tr.BrowserOpenInSystemBrowser(), "LinkSquare01Icon", false) {
					d.openBrowserExternal(page.tab.WorktreeID, display)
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
	return d.browserHeaderTooltip(ctx, button, label).Clicked()
}

func (d *desktop) browserHeaderTooltip(ctx *n.Context, button n.Element, label string) n.Element {
	return d.theme.TooltipWithOptions(ctx, button, label, u.TooltipOptions{Side: n.AnchorBottom})
}

func (d *desktop) browserMenu(ctx *n.Context, page *browserPage) {
	t, tr := d.theme, d.tr
	trigger := t.Button(ctx, u.ButtonOptions{Label: tr.BrowserMore(), Variant: u.ButtonGhost, Size: "icon-sm", Children: func() {
		n.Icon(ctx, icons.Get("MoreVerticalIcon", false)).Size(16, 16)
	}})
	d.browserHeaderTooltip(ctx, trigger, tr.BrowserMore())
	if trigger.Clicked() && page.page != nil {
		page.page.RestoreHostFocus()
	}
	deviceLabel := tr.BrowserShowDeviceToolbar()
	if page.tab.Viewport.Mode == browserDeviceMode {
		deviceLabel = tr.BrowserHideDeviceToolbar()
	}
	actions := []u.ContextMenuAction{
		{ID: "hard-reload", Label: tr.BrowserHardReload(), Icon: "ReloadIcon", Disabled: page.page == nil},
		{ID: "annotate", Label: tr.BrowserPickElement(), Icon: "CursorMagicSelection04Icon", Disabled: page.page == nil},
		{ID: "find", Label: tr.ShortcutCommand(string(shortcuts.BrowserFind)), Icon: "Search01Icon", Disabled: page.page == nil},
		{ID: "device-toolbar", Label: deviceLabel, Icon: "TabletSmartphoneIcon"},
		{},
		{
			ID: "zoom", Label: tr.BrowserZoom(), Disabled: page.page == nil,
			Inline: []u.ContextMenuAction{
				{ID: "zoom-out", Label: tr.BrowserZoomOut(), Icon: "MinusSignIcon"},
				{Label: fmt.Sprintf("%d%%", int(math.Round(page.tab.Zoom*100)))},
				{ID: "zoom-in", Label: tr.BrowserZoomIn(), Icon: "Add01Icon"},
			},
			InlineTrailing: &u.ContextMenuAction{ID: "zoom-reset", Label: tr.BrowserResetZoom(), Icon: "ReloadIcon", Disabled: page.tab.Zoom == 1},
		},
	}
	actions = append(actions, d.browserCookieActions(page)...)
	if s := page.annotation; s != nil {
		view := d.annotationOwner(s, false)
		blocked := view == nil || composerSubmitBlocked(view)
		if s.terminal != "" {
			blocked = d.terminalAnnotationsSending(s.terminal)
		}
		actions = append(actions, u.ContextMenuAction{}, u.ContextMenuAction{ID: "annotation-send", Label: tr.AnnotationSend(), Icon: "SentIcon", Disabled: s.busy || blocked})
	}
	switch action := t.ContextMenu(ctx, &page.menu, trigger, actions); action {
	case "device-toolbar":
		d.toggleBrowserDeviceToolbar(page)
	case "hard-reload":
		d.browserCommand(page, shortcuts.BrowserHardReload)
	case "annotation-send":
		if page.annotation != nil {
			d.submitAnnotation(page, true)
		}
	case "annotate":
		d.browserCommand(page, shortcuts.BrowserAnnotate)
	case "find":
		d.browserCommand(page, shortcuts.BrowserFind)
	case "zoom-in":
		d.browserZoom(page, page.tab.Zoom+.1)
	case "zoom-out":
		d.browserZoom(page, page.tab.Zoom-.1)
	case "zoom-reset":
		d.browserZoom(page, 1)
	case "shared", "until-exit", "per-chat":
		d.setBrowserCookiePolicy(action)
	case "clear-browsing-data":
		d.openBrowserClearData(page)
	}
}

func (page *browserPage) closeFind() {
	if !page.find {
		return
	}
	page.find, page.focusFind = false, false
	page.searched = ""
	page.selectFirstMatch, page.findPending = false, false
	page.findCount, page.findIndex = 0, 0
	if page.page != nil {
		page.page.Send(b.StopFind, "", 0)
	}
}

// openBrowserExternal hands an address to the system browser. That browser runs
// here, so a page on the Worktree's SSH host gets a port forward first.
func (d *desktop) openBrowserExternal(worktree, address string) {
	report := func(err error) {
		if err != nil {
			d.toastError(d.tr.ErrorTitlesOpenLink(), err, "errors.generic")
			d.window.Invalidate()
		}
	}
	if path := localPagePath(address); path != "" {
		go func() {
			resolved, err := resolveLocalPage(path)
			mygo.RunOnMain(func() {
				if err == nil {
					err = mygo.Shell.OpenPath(resolved)
				}
				report(err)
			})
		}()
	} else if input, target := d.hostPageForward(worktree, address); target != nil {
		release := d.authorizeSSH([]string{input.ConnectionProfileID})
		go func() {
			var forward c.SSHPortForward
			err := d.client.RequestWrite(context.Background(), "sshForward.create", input, &forward)
			mygo.RunOnMain(func() {
				release()
				if err == nil {
					target.Host = net.JoinHostPort("localhost", strconv.Itoa(forward.LocalPort))
					err = mygo.Shell.OpenExternal(target.String())
				}
				report(err)
			})
		}()
	} else if validBrowserURL(address) && address != blankBrowserPage {
		report(mygo.Shell.OpenExternal(address))
	}
}

// hostPageForward describes the forward an address on the Worktree's SSH host
// needs. It returns no address for every other page.
func (d *desktop) hostPageForward(worktree, address string) (c.SSHForwardInput, *url.URL) {
	target, err := url.Parse(address)
	profile := d.worktreeSSHProfile(worktree)
	if err != nil || profile == "" || !validBrowserURL(address) {
		return c.SSHForwardInput{}, nil
	}
	host, ok := b.HostLoopback(target.Hostname())
	if !ok {
		return c.SSHForwardInput{}, nil
	}
	port := 80
	if strings.EqualFold(target.Scheme, "https") {
		port = 443
	}
	if text := target.Port(); text != "" {
		if port, err = strconv.Atoi(text); err != nil {
			return c.SSHForwardInput{}, nil
		}
	}
	return c.SSHForwardInput{ConnectionProfileID: profile, RemoteHost: host, RemotePort: port}, target
}

func (d *desktop) browserRecent(ctx *n.Context, page *browserPage) {
	t, tr := d.theme, d.tr
	entries := d.data.Session.Browser.RecentEntries
	servers := d.webServersFor(page.tab.WorktreeID)
	if len(entries) == 0 {
		n.Column(ctx).Fill().MinWidth(0).Center().Padding(24).Gap(12).Children(func() {
			n.Row(ctx).Size(40, 40).Center().Radius(u.RadiusLG).Background(t.Tokens.Color("well")).Children(func() {
				n.Icon(ctx, icons.Get("Globe02Icon", false)).Size(24, 24)
			})
			n.Text(ctx, tr.BrowserNoPreviewTitle()).FontSize(t.TitleFontSize()).FontWeight(600)
			n.Text(ctx, tr.BrowserNoPreviewDescription()).TextAlign(n.Center).TextColor(t.Tokens.Color("muted-foreground"))
			t.InputGroup(ctx.Key("blank-address"), u.InputGroupOptions{Label: tr.BrowserAddress()}, func(group *u.InputGroupContent) {
				group.Addon(u.InlineStart, func() {
					n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16)
				})
				if group.Input(&page.blankAddress, u.FieldOptions{Label: tr.BrowserAddress(), Placeholder: tr.BrowserAddressEmptyPlaceholder()}).Submitted() {
					d.navigateBrowser(page, resolveBrowserAddress(page.blankAddress))
				}
			}).MaxWidth(576).Height(40)
			if len(servers) > 0 {
				n.Box(ctx).Height(12).Shrink(0)
				d.browserServers(ctx, page, servers)
			}
		})
		return
	}
	n.Scroll(ctx).Fill().MinHeight(0).Children(func() {
		n.Column(ctx).FillWidth().AlignItems(n.Center).Padding(32, 20).Gap(32).Children(func() {
			if len(servers) > 0 {
				d.browserServers(ctx, page, servers)
			}
			n.Column(ctx).FillWidth().MaxWidth(576).Gap(12).Children(func() {
				n.Row(ctx).Gap(8).AlignItems(n.Center).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
					n.Icon(ctx, icons.Get("Globe02Icon", false)).Size(16, 16)
					n.Text(ctx, tr.BrowserRecentlyUsed()).FontWeight(500)
				})
				n.Column(ctx).FillWidth().Radius(u.RadiusXL).Clip().Border(1, t.Tokens.Color("edge")).Children(func() {
					for i, entry := range entries[:min(8, len(entries))] {
						if i > 0 {
							n.Box(ctx).FillWidth().Height(1).Background(t.Tokens.Color("edge"))
						}
						rowCtx := ctx.Key(entry.URL)
						label := entry.URL
						if entry.Title != nil {
							label = *entry.Title
						}
						const rowHeight, actionSize, actionInset = 52, 28, 8
						row := n.Row(rowCtx).FillWidth().Height(rowHeight).Radius(u.RadiusLG)
						if row.Hovered() {
							row.Background(t.Tokens.Color("state-hover"))
						}
						row.Children(func() {
							openCtx := rowCtx.Key("open")
							open := t.Button(openCtx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Grouped: true, Children: func() {
								n.Icon(openCtx, icons.Get("Globe02Icon", false)).Size(20, 20).TextColor(t.Tokens.Color("icon"))
								n.Column(openCtx).Grow(1).MinWidth(0).AlignItems(n.Start).Children(func() {
									n.Text(openCtx, label).SingleLine().FontWeight(500)
									n.Text(openCtx, entry.URL).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
								})
							}}).Fill().MinWidth(0).Padding(0, actionSize+2*actionInset, 0, 20).
								Justify(n.Start).Background(n.Transparent).FocusRingOffset(-2)
							if open.Pressed() {
								row.Background(t.Tokens.Color("state-active"))
							}
							// The trailing action sits above the full-width hit target but remains a separate accessible button.
							removeCtx := rowCtx.Key("remove")
							removeLabel := tr.BrowserRemoveRecent()
							remove := t.Button(removeCtx, u.ButtonOptions{Label: removeLabel, Variant: u.ButtonGhost, Size: "icon-sm", Children: func() {
								n.Icon(removeCtx, icons.Get("Cancel01Icon", false)).Size(16, 16)
							}}).Absolute().Right(actionInset).Top((rowHeight-actionSize)/2).Size(actionSize, actionSize)
							if remove.Clicked() {
								d.reconcileChatView(page.tab.WorktreeID, func(previous *c.ChatView) *c.ChatView {
									next := *previous
									next.Browser.RecentEntries = slices.DeleteFunc(slices.Clone(previous.Browser.RecentEntries), func(e c.BrowserRecentEntry) bool { return e.URL == entry.URL })
									return &next
								}, nil)
							} else if open.Clicked() {
								d.navigateBrowser(page, entry.URL)
							}
						})
					}
				})
			})
		})
	})
}
