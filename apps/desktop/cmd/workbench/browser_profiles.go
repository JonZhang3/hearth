package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"maps"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const (
	sharedBrowserProfile = "default"
	hostBrowserProfile   = "ssh-"
)

type browserClearDataState struct {
	open, busy, failed bool
	profile            string
	global             n.CheckState
	dialog             u.DialogState
	afterPreparation   func(error)
}

func chatBrowserProfile(worktree, scope string) string {
	return fmt.Sprintf("chat-%x", sha256.Sum256([]byte(worktree+"\x00"+scope)))
}

func (d *desktop) browserCookiePolicy() app.BrowserCookiePolicy {
	if d.preferences == nil {
		return app.BrowserCookiesShared
	}
	return d.preferences.Current.BrowserCookiePolicy.Normalize()
}

// browserProfileBase derives storage ownership independently of a guest's URL.
// Terminal, SSH, and existing private tabs retain their per-tab isolation.
func (d *desktop) browserProfileBase(key browserKey, page *browserPage) string {
	if page.tab.ProfileID == "private" || page.remoteGuest {
		return d.privateTabProfile(key)
	}
	switch d.browserCookiePolicy() {
	case app.BrowserCookiesShared:
		// Every host answers to localhost, so their cookies stay apart.
		if host := d.browserHost(key.worktree); host != "" {
			return fmt.Sprintf("%s%x", hostBrowserProfile, sha256.Sum256([]byte(host)))
		}
		return sharedBrowserProfile
	case app.BrowserCookiesUntilExit, app.BrowserCookiesPerChat:
		if page.profileScopeID == "" {
			return d.privateTabProfile(key)
		}
		// A Chat without a Project moves into its folder with its first
		// message, and its sign-ins stay under the page it began on.
		worktree := key.worktree
		if d.isStandaloneWorktree(worktree) {
			worktree = c.HomeWorktreeID
		}
		chat := chatBrowserProfile(worktree, page.profileScopeID)
		if d.browserCookiePolicy() == app.BrowserCookiesUntilExit {
			return "private-" + chat
		}
		return chat
	}
	return sharedBrowserProfile
}

func browserProfileName(base, version string) string {
	if version == "" {
		return base
	}
	return base + "-reset-" + version
}

func (d *desktop) browserStorageProfile(key browserKey, page *browserPage) string {
	base := d.browserProfileBase(key, page)
	if temporary, ok := d.browser.temporaryVersions[base]; ok {
		return browserProfileName(base, temporary)
	}
	return browserProfileName(base, b.ProfileVersion(d.browser.profileVersions, base))
}

// browserHost names the SSH host a Worktree's pages browse from, or is empty.
func (d *desktop) browserHost(worktree string) string {
	if host, ok := d.chatWorktreeHost(worktree); ok && host.Kind == "ssh" && host.ConnectionProfileID != nil {
		return *host.ConnectionProfileID
	}
	return ""
}

// browserGuestProfile is the profile a guest opens with: its storage, and for a
// page in an SSH host's Worktree the network where localhost is that host.
func (d *desktop) browserGuestProfile(key browserKey, page *browserPage) (string, error) {
	storage := d.browserStorageProfile(key, page)
	host := d.browserHost(key.worktree)
	if host == "" {
		_, worktree := d.worktreeByID(key.worktree)
		known, ok := d.chatWorktreeHost(key.worktree)
		if page.remoteGuest || ok && known.Kind != "local" || !ok && worktree != nil {
			return "", errors.New("the Worktree's host is unknown")
		}
		return storage, nil
	}
	network := d.browser.networks[host]
	if network == nil {
		var err error
		network, err = b.NewRemoteProxy(func(ctx context.Context) (b.HostGateway, error) {
			var gateway c.SSHGateway
			err := d.client.Request(ctx, "sshForward.gateway", map[string]string{"id": host}, &gateway)
			return b.HostGateway{Port: gateway.Port, User: c.SSHGatewayUser, Secret: gateway.Secret}, err
		})
		if err != nil {
			return "", err
		}
		if d.browser.networks == nil {
			d.browser.networks = make(map[string]*b.RemoteProxy)
		}
		d.browser.networks[host] = network
	}
	return network.Profile(storage), nil
}

func (d *desktop) browserCookieActions(page *browserPage) []u.ContextMenuAction {
	if page.remoteGuest || page.tab.ProfileID == "private" {
		return nil
	}
	tr := d.tr
	policy := d.browserCookiePolicy()
	shared, temporary, perChat := policy == app.BrowserCookiesShared, policy == app.BrowserCookiesUntilExit, policy == app.BrowserCookiesPerChat
	options := []u.ContextMenuAction{
		{ID: string(app.BrowserCookiesUntilExit), Label: tr.BrowserCookieUntilExit(), Description: tr.BrowserCookieUntilExitDescription(), Checked: &temporary},
		{ID: string(app.BrowserCookiesShared), Label: tr.BrowserCookieShared(), Description: tr.BrowserCookieSharedDescription(), Checked: &shared},
		{ID: string(app.BrowserCookiesPerChat), Label: tr.BrowserCookiePerChat(), Description: tr.BrowserCookiePerChatDescription(), Checked: &perChat},
	}
	current := tr.BrowserCookieShared()
	for i := range options {
		options[i].Disabled = d.browser.clearData.busy
		if *options[i].Checked {
			current = options[i].Label
		}
	}
	return []u.ContextMenuAction{
		{},
		{ID: "keep-cookies", Label: tr.BrowserKeepCookies(), Icon: "CookieIcon", Value: current, Children: options},
		{ID: "clear-browsing-data", Label: tr.BrowserClearData(), Icon: "EraserIcon", Destructive: true, Disabled: d.browser.clearData.busy},
	}
}

func (d *desktop) setBrowserCookiePolicy(value string) {
	policy := app.BrowserCookiePolicy(value).Normalize()
	if d.preferences == nil || d.browser.clearData.busy || d.browserCookiePolicy() == policy {
		return
	}
	d.preferences.Update(func(p *app.Preferences) { p.BrowserCookiePolicy = policy })
	d.reopenChangedBrowserProfiles()
}

func (d *desktop) reopenChangedBrowserProfiles() {
	for key, page := range d.browser.pages {
		if d.browser.closingTabs[key] || page.remoteGuest || page.storageProfile == "" || page.storageProfile == d.browserStorageProfile(key, page) {
			continue
		}
		if page.pendingAddress != "" && !page.canShow(page.pendingAddress) {
			page.pendingAddress = ""
		}
		address := page.displayedAddress()
		d.closeBrowserGuest(page)
		page.back, page.forward, page.loading, page.failed = false, false, false, false
		if page.pendingAddress == blankBrowserPage {
			page.pendingAddress = ""
			d.saveBrowserAddressWithoutGuest(page, blankBrowserPage)
		}
		if address != "" {
			d.openBrowserGuest(key, page, address)
		}
	}
	if d.window != nil {
		d.window.Invalidate()
	}
}

func (d *desktop) openBrowserClearData(page *browserPage) {
	state := &d.browser.clearData
	if page.remoteGuest || page.tab.ProfileID == "private" || state.busy {
		return
	}
	state.profile = ""
	if d.browserCookiePolicy() == app.BrowserCookiesShared || page.profileScopeID != "" {
		state.profile = d.browserProfileBase(browserKey{page.tab.WorktreeID, page.tab.ID}, page)
	}
	state.global = n.CheckOff
	state.open, state.failed = true, false
}

func (d *desktop) browserClearDataDialog(ctx *n.Context) {
	state := &d.browser.clearData
	if !state.open {
		return
	}
	t, tr := d.theme, d.tr
	description := tr.BrowserClearChatDataDescription()
	temporary := strings.HasPrefix(state.profile, "private-chat-")
	persistent := state.global == n.CheckOn || (state.profile != "" && !temporary)
	switch {
	case state.global == n.CheckOn:
		description = tr.BrowserClearGlobalDataDescription()
	case state.profile == sharedBrowserProfile || strings.HasPrefix(state.profile, hostBrowserProfile):
		description = tr.BrowserClearSharedDataDescription()
	case temporary:
		description = tr.BrowserClearTemporaryDataDescription()
	}
	options := u.AlertDialogOptions{Title: tr.BrowserClearData(), Description: description, AnimateHeight: true,
		AllowDismiss: func(u.DialogDismissReason) bool { return !state.busy }}
	options.Footer = func() {
		if t.AlertDialogCancel(ctx, &state.open, options, u.ButtonOptions{Label: tr.CommonCancel(), Disabled: state.busy}).Clicked() {
			state.open = false
		}
		if t.AlertDialogAction(ctx, &state.open, options, u.ButtonOptions{Label: tr.BrowserClearData(), Variant: u.ButtonDestructive, Disabled: state.busy || (state.global != n.CheckOn && state.profile == "")}, true).Clicked() {
			d.clearBrowserData()
		}
	}
	t.AlertDialogContent(ctx, &state.dialog, &state.open, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, options.Title)
			t.AlertDialogDescription(ctx, options.Description)
			if persistent {
				t.AlertDialogDescription(ctx, tr.BrowserClearPersistedDataOnExit())
			}
		})
		label := tr.BrowserClearGlobalData()
		disabled := state.busy
		n.Row(ctx).Gap(8).AlignItems(n.Center).Children(func() {
			t.Checkbox(ctx, &state.global, u.CheckboxOptions{Label: label, Disabled: disabled}).
				LabelledBy(n.Text(ctx, label).Unselectable().Cursor(t.ActionCursor(disabled)))
		})
		if state.failed {
			d.failureNotice(ctx, "", i18n.UserMessage{Text: tr.BrowserClearDataFailed()})
		}
	})
}

func (d *desktop) clearBrowserData() {
	state := &d.browser.clearData
	if state.busy || !state.open {
		return
	}
	base := state.profile
	if state.global == n.CheckOn {
		base = b.GlobalProfileVersion
	}
	if base == "" {
		return
	}
	state.failed = false
	id := uuid.New()
	version := hex.EncodeToString(id[:])
	state.busy = true
	if strings.HasPrefix(base, "private-chat-") {
		// The current context can be cleared even if no guest has been opened.
		if d.browser.temporaryVersions == nil {
			d.browser.temporaryVersions = make(map[string]string)
		}
		if _, known := d.browser.temporaryVersions[base]; !known {
			d.browser.temporaryVersions[base] = ""
		}
		d.finishBrowserDataReset(base, version, nil, nil)
		return
	}
	if d.browser.profileRoot != "" {
		d.persistBrowserDataReset(base, version)
		return
	}

	// Clearing from a blank tab may be the first use of browser storage.
	// Share preparation with navigation so the reset keeps other saved profiles.
	settled := d.beginCloseWork()
	state.afterPreparation = func(err error) {
		defer settled()
		if err != nil {
			d.finishBrowserDataReset(base, version, nil, err)
			return
		}
		d.persistBrowserDataReset(base, version)
	}
	d.prepareBrowserEngine()
}

func (d *desktop) persistBrowserDataReset(base, version string) {
	root := d.browser.profileRoot
	versions := make(map[string]string)
	if base != b.GlobalProfileVersion {
		maps.Copy(versions, d.browser.profileVersions)
	}
	versions[base] = version
	d.runCloseWork(func() {
		err := b.WriteProfileVersions(root, versions)
		mygo.RunOnMain(func() {
			d.finishBrowserDataReset(base, version, versions, err)
		})
	})
}

func (d *desktop) finishBrowserDataReset(base, version string, versions map[string]string, err error) {
	state := &d.browser.clearData
	state.busy = false
	// Agent navigation may have queued a guest while the first reset was committed.
	if d.browser.engine == nil && d.browser.profileRoot != "" {
		defer d.prepareBrowserEngine()
	}
	if err != nil {
		log.Printf("Clear browser profile: %v", err)
		state.failed = true
		d.window.Invalidate()
		return
	}
	if versions != nil {
		d.browser.profileVersions = versions
	}
	state.open = false
	// Remember every used temporary context, including those whose tabs are closed.
	var retired []string
	for temporaryBase, previous := range d.browser.temporaryVersions {
		if base == b.GlobalProfileVersion || temporaryBase == base {
			retired = append(retired, browserProfileName(temporaryBase, previous))
			d.browser.temporaryVersions[temporaryBase] = version
		}
	}
	d.reopenChangedBrowserProfiles()
	if d.browser.engine != nil {
		for _, profile := range retired {
			d.browser.engine.ReleasePrivateProfile(profile)
		}
	}
}
