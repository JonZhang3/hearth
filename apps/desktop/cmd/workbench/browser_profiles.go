package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"maps"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type browserClearDataState struct {
	open, busy, failed bool
	base               string
	dialog             u.DialogState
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
	if page.remoteProxy != nil {
		return page.remoteProxy.Profile()
	}
	if page.tab.ProfileID == "private" || page.remoteGuest {
		return privateBrowserProfile(key)
	}
	switch d.browserCookiePolicy() {
	case app.BrowserCookiesShared:
		return "default"
	case app.BrowserCookiesUntilExit, app.BrowserCookiesPerChat:
		if page.profileScopeID == "" {
			return privateBrowserProfile(key)
		}
		chat := fmt.Sprintf("chat-%x", sha256.Sum256([]byte(key.worktree+"\x00"+page.profileScopeID)))
		if d.browserCookiePolicy() == app.BrowserCookiesUntilExit {
			return "private-" + chat
		}
		return chat
	}
	return "default"
}

func (d *desktop) browserStorageProfile(key browserKey, page *browserPage) string {
	base := d.browserProfileBase(key, page)
	version := d.browser.profileVersions[base]
	if temporary := d.browser.temporaryVersions[base]; temporary != "" {
		version = temporary
	}
	if version != "" {
		return base + "-reset-" + version
	}
	return base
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
		{ID: "clear-browsing-data", Label: tr.BrowserClearData(), Destructive: true, Disabled: page.page == nil || (!shared && page.profileScopeID == "") || d.browser.clearData.busy},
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
		if page.pendingAddress != "" && !validBrowserURL(page.pendingAddress) {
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
	if page.page == nil || page.remoteGuest || page.tab.ProfileID == "private" ||
		(d.browserCookiePolicy() != app.BrowserCookiesShared && page.profileScopeID == "") || d.browser.clearData.busy {
		return
	}
	key := browserKey{page.tab.WorktreeID, page.tab.ID}
	d.browser.clearData.base = d.browserProfileBase(key, page)
	d.browser.clearData.open, d.browser.clearData.failed = true, false
}

func (d *desktop) browserClearDataDialog(ctx *n.Context) {
	state := &d.browser.clearData
	if !state.open {
		return
	}
	t, tr := d.theme, d.tr
	description := tr.BrowserClearChatDataDescription()
	if state.base == "default" {
		description = tr.BrowserClearSharedDataDescription()
	}
	options := u.AlertDialogOptions{Title: tr.BrowserClearData(), Description: description,
		AllowDismiss: func(u.DialogDismissReason) bool { return !state.busy }}
	t.AlertDialogContent(ctx, &state.dialog, &state.open, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, options.Title)
			t.AlertDialogDescription(ctx, options.Description)
			if d.browserCookiePolicy() != app.BrowserCookiesUntilExit {
				t.AlertDialogDescription(ctx, tr.BrowserClearFilesOnExit())
			}
		})
		if state.failed {
			n.Text(ctx, tr.BrowserClearDataFailed()).Role(n.RoleAlert).TextColor(t.Tokens.Color("destructive"))
		}
		t.AlertDialogFooter(ctx, options).Children(func() {
			if t.AlertDialogCancel(ctx, &state.open, options, u.ButtonOptions{Label: tr.CommonCancel(), Disabled: state.busy}).Clicked() {
				state.open = false
			}
			if t.AlertDialogAction(ctx, &state.open, options, u.ButtonOptions{Label: tr.BrowserClearData(), Variant: u.ButtonDestructive, Disabled: state.busy}, true).Clicked() {
				d.clearBrowserData()
			}
		})
	})
}

func (d *desktop) clearBrowserData() {
	state := &d.browser.clearData
	if state.busy || !state.open {
		return
	}
	state.failed = false
	base := state.base
	id := uuid.New()
	version := hex.EncodeToString(id[:])
	if d.browserCookiePolicy() == app.BrowserCookiesUntilExit {
		old := base
		if previous := d.browser.temporaryVersions[base]; previous != "" {
			old += "-reset-" + previous
		}
		if d.browser.temporaryVersions == nil {
			d.browser.temporaryVersions = make(map[string]string)
		}
		d.browser.temporaryVersions[base] = version
		d.reopenChangedBrowserProfiles()
		if d.browser.engine != nil {
			d.browser.engine.ReleasePrivateProfile(old)
		}
		state.open = false
		return
	}
	state.busy = true
	root := d.browser.profileRoot
	versions := make(map[string]string, len(d.browser.profileVersions)+1)
	maps.Copy(versions, d.browser.profileVersions)
	versions[base] = version
	d.runCloseWork(func() {
		err := b.WriteProfileVersions(root, versions)
		mygo.RunOnMain(func() {
			state.busy = false
			if err != nil {
				log.Printf("Clear browser profile: %v", err)
				state.failed = true
				d.window.Invalidate()
				return
			}
			d.browser.profileVersions = versions
			state.open = false
			d.reopenChangedBrowserProfiles()
		})
	})
}
