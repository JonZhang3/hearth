package main

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

const webServerPollInterval = 3 * time.Second

// webServerWatch holds the presented Worktree's local web pages while a view
// that offers them is on screen: the empty right Sidebar or a blank Browser.
type webServerWatch struct {
	// worktree owns servers; target is the Worktree being watched.
	worktree, target string
	servers          []c.WorktreeWebServer
	fetching         bool
	timer            *time.Timer
	// generation retires a timer stopped after its callback was queued.
	generation uint64
}

// webServersFor returns the pages known for the Worktree, and watches it
// when it is not already watched.
func (d *desktop) webServersFor(worktree string) []c.WorktreeWebServer {
	if host, ok := d.chatWorktreeHost(worktree); !ok || host.Kind != "local" || d.client == nil || d.window == nil {
		return nil
	}
	w := &d.webServers
	if w.target != worktree || !w.fetching && w.timer == nil {
		d.watchWebServers(worktree)
	}
	if w.worktree != worktree {
		return nil
	}
	return w.servers
}

// watchWebServers sweeps for the Worktree now, ahead of any scheduled sweep.
func (d *desktop) watchWebServers(worktree string) {
	w := &d.webServers
	w.target = worktree
	w.generation++
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	// A sweep in flight for another Worktree sweeps this one when it ends.
	if !w.fetching {
		d.fetchWebServers(worktree)
	}
}

func (d *desktop) fetchWebServers(worktree string) {
	w := &d.webServers
	w.fetching = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var result c.WorktreeWebServers
		err := d.client.Request(ctx, "worktree.webServers", c.WorktreeWebServersRequest{WorktreeID: worktree}, &result)
		mygo.RunOnMain(func() {
			w.fetching = false
			if worktree != w.target {
				if w.target != "" {
					d.fetchWebServers(w.target)
				}
				return
			}
			if err == nil && (w.worktree != worktree || !slices.Equal(w.servers, result.Servers)) {
				w.worktree, w.servers = worktree, result.Servers
				d.window.Invalidate()
			}
			generation := w.generation
			w.timer = time.AfterFunc(webServerPollInterval, func() {
				mygo.RunOnMain(func() {
					if generation != w.generation {
						return
					}
					w.timer = nil
					next := d.webServerDemand()
					if next == "" {
						// Servers may stop while nothing shows them, so a
						// view shown later waits for a fresh sweep.
						w.worktree, w.target, w.servers = "", "", nil
						return
					}
					w.target = next
					d.fetchWebServers(next)
				})
			})
		})
	}()
}

// webServerDemand names the local Worktree whose pages are on screen now.
func (d *desktop) webServerDemand() string {
	if d.window == nil || !d.window.IsVisible() || d.window.IsMinimized() || d.data == nil {
		return ""
	}
	session := d.presentedWorktreeSession()
	if session == nil {
		return ""
	}
	if host, ok := d.chatWorktreeHost(session.WorktreeID); !ok || host.Kind != "local" {
		return ""
	}
	sidebar := session.Sidebar
	if sidebar.Visible && len(sidebar.OpenTools)+len(sidebar.TabIDs) == 0 {
		return session.WorktreeID
	}
	shown := map[string]bool{}
	for _, group := range session.TabGroups {
		if group.ActiveTabID != nil {
			shown[*group.ActiveTabID] = true
		}
	}
	if sidebar.Visible && sidebar.ActiveTabID != nil {
		shown[*sidebar.ActiveTabID] = true
	}
	for _, tab := range session.Tabs {
		if browser, ok := tab.(*c.BrowserTab); ok && shown[browser.ID] && d.browserBlank(browser) {
			return session.WorktreeID
		}
	}
	return ""
}

func (d *desktop) browserBlank(tab *c.BrowserTab) bool {
	if page := d.browser.pages[browserKey{tab.WorktreeID, tab.ID}]; page != nil {
		return page.tab.URL == blankBrowserPage && !page.loading
	}
	return tab.URL == blankBrowserPage
}

// openWebServer shows the page in the Browser already open on its origin,
// or in a new Browser.
func (d *desktop) openWebServer(server c.WorktreeWebServer) {
	session := d.presentedWorktreeSession()
	if session == nil {
		return
	}
	target, err := url.Parse(server.URL)
	if err != nil {
		return
	}
	for _, tab := range session.Tabs {
		browser, ok := tab.(*c.BrowserTab)
		if !ok {
			continue
		}
		address := browser.URL
		if page := d.browser.pages[browserKey{browser.WorktreeID, browser.ID}]; page != nil {
			address = page.tab.URL
		}
		if open, err := url.Parse(address); err == nil && open.Scheme == target.Scheme && open.Host == target.Host {
			d.activateChatTab(browser.ID)
			return
		}
	}
	d.createBrowserAt(server.URL)
}

// webServerAddress shows the address without the default scheme.
func webServerAddress(server c.WorktreeWebServer) string {
	return strings.TrimPrefix(server.URL, "http://")
}

// sidebarLauncherServers lists the Worktree's running pages under the
// launcher, in a card matching it.
func (d *desktop) sidebarLauncherServers(ctx *n.Context, servers []c.WorktreeWebServer) {
	t := d.theme
	// The title lines up with the rows' leading marks.
	n.Text(ctx.Key("sidebar-servers-title"), d.tr.BrowserLocalServers()).SingleLine().FillWidth().MinWidth(0).PaddingX(16).Margin(4, 0, -6, 0).
		FontSize(t.SmallFontSize()).FontWeight(500).TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
	list := n.Column(ctx.Key("sidebar-servers")).FillWidth().MaxWidth(320).MinWidth(0).Padding(6).Gap(2).
		Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Label(d.tr.BrowserLocalServers())
	list.Children(func() {
		for _, server := range servers[:min(5, len(servers))] {
			key := ctx.Key(server.URL)
			address := webServerAddress(server)
			row := t.ButtonBase(key, false).Label(server.Name + ", " + address).FillWidth().MinWidth(0).Height(36).PaddingX(10).Gap(10).
				Radius(u.RadiusLG).Row().AlignItems(n.Center).Justify(n.Start).
				FocusRing(true).FocusRingColor(t.Tokens.Color("ring"))
			if row.Hovered() || row.Pressed() {
				row.Background(t.Tokens.Color("state-hover"))
			}
			row.Children(func() {
				// The dot marks a server that is running now.
				n.Row(key).Size(16, 16).Shrink(0).Center().AccessHidden(true).Children(func() {
					n.Box(key).Size(6, 6).Radius(3).Background(t.Tokens.Color("git-added"))
				})
				n.Text(key, server.Name).SingleLine().Grow(1).MinWidth(0).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("foreground")).AccessHidden(true)
				n.Text(key, address).SingleLine().Shrink(0).FontSize(t.SmallFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
			})
			if row.Clicked() {
				d.openWebServer(server)
			}
		}
	})
}

// browserServers offers the Worktree's running pages on a blank Browser,
// opening the chosen one in place.
func (d *desktop) browserServers(ctx *n.Context, page *browserPage, servers []c.WorktreeWebServer) {
	t := d.theme
	n.Column(ctx.Key("browser-servers")).FillWidth().MaxWidth(576).Gap(12).Children(func() {
		n.Row(ctx).Gap(8).AlignItems(n.Center).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
			n.Icon(ctx, icons.Get("ComputerTerminal01Icon", false)).Size(16, 16)
			n.Text(ctx, d.tr.BrowserLocalServers()).FontWeight(500)
		})
		n.Column(ctx).FillWidth().Radius(u.RadiusXL).Clip().Border(1, t.Tokens.Color("edge")).Children(func() {
			for i, server := range servers {
				if i > 0 {
					n.Box(ctx).FillWidth().Height(1).Background(t.Tokens.Color("edge"))
				}
				key := ctx.Key(server.URL)
				address := webServerAddress(server)
				open := t.Button(key, u.ButtonOptions{Label: server.Name + ", " + address, Variant: u.ButtonGhost, Size: "sm", Grouped: true, Children: func() {
					n.Row(key).Size(20, 20).Shrink(0).Center().Children(func() {
						n.Box(key).Size(8, 8).Radius(4).Background(t.Tokens.Color("git-added"))
					})
					n.Column(key).Grow(1).MinWidth(0).AlignItems(n.Start).Children(func() {
						n.Text(key, server.Name).SingleLine().FontWeight(500)
						n.Text(key, address).SingleLine().FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
					})
				}}).FillWidth().Height(52).MinWidth(0).Padding(0, 20).Justify(n.Start).Radius(u.RadiusLG).FocusRingOffset(-2)
				if open.Pressed() {
					open.Background(t.Tokens.Color("state-active"))
				}
				if open.Clicked() {
					d.navigateBrowser(page, server.URL)
				}
			}
		})
	})
}
