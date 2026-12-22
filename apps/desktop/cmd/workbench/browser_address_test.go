package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

// Address bar input must open what the user named: text that is not a
// recognizable address is searched instead of sent to a made-up host.
func TestBrowserAddressBarSearchesTextThatIsNotAnAddress(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	for input, want := range map[string]string{
		// A local path is private, so it never becomes a search.
		"file://localhost/tmp/a.html": "file:///tmp/a.html",
		"file:///tmp/contract.pdf":    "file:///tmp/contract.pdf",
		"FILE:/tmp/contract.pdf":      "file:///tmp/contract.pdf",
		"~/contract.pdf":              fileURL(filepath.Join(home, "contract.pdf")),
		"ftp://example.com/a b":       "ftp://example.com/a b",
		"file:///tmp/a.html":          "file:///tmp/a.html",
		"golang":                      "https://www.google.com/search?q=golang",
		"main.go":                     "https://www.google.com/search?q=main.go",
		"what is go":                  "https://www.google.com/search?q=what%20is%20go",
		"3.14":                        "https://www.google.com/search?q=3.14",
		"1/2":                         "https://www.google.com/search?q=1%2F2",
		"example.com":                 "https://example.com",
		"user.github.io":              "https://user.github.io",
		"foo.vercel.app":              "https://foo.vercel.app",
		"gov.uk/some-page":            "https://gov.uk/some-page",
		"github.io":                   "https://github.io",
		"nas/admin":                   "https://nas/admin",
		"router.lan":                  "https://router.lan",
		"router.home.arpa":            "https://router.home.arpa",
		"localhost?x=1":               "http://localhost?x=1",
		"localhost:3000?x=1":          "http://localhost:3000?x=1",
		"github.com/a/b?x=1":          "https://github.com/a/b?x=1",
		"192.168.1.1:8080":            "https://192.168.1.1:8080",
		"localhost:3000":              "http://localhost:3000",
	} {
		if got := resolveBrowserAddress(input); got != want {
			t.Errorf("resolveBrowserAddress(%q) = %q, want %q", input, got, want)
		}
	}
}

// Only web pages on this computer open in a Browser Tab, and only for the
// person: addresses from websites and Agents must not reach files.
func TestBrowserOpensOnlyWebPagesFromDisk(t *testing.T) {
	page := filepath.Join(t.TempDir(), "size #1 100%?.html")
	address := localPageURL(page)
	if !validPageURL(address) || localPagePath(address) != page {
		t.Fatalf("%q opens %q, want %q", address, localPagePath(address), page)
	}
	if validBrowserURL(address) {
		t.Fatal("an Agent or website could open a local file")
	}
	if got := resolveBrowserAddress(page); got != address {
		t.Errorf("typing a path opened %q, want %q", got, address)
	}
	for _, unsafe := range []string{"file:///tmp/run.command", "file:///tmp/run.command?a.html", "file:///tmp/run.command#a.html", "file://server/a.html", "file:////server/a.html", "file:///tmp/"} {
		if validPageURL(unsafe) {
			t.Errorf("%q opened in the browser", unsafe)
		}
	}
	// A link the browser cannot show opens as a file instead of doing nothing.
	d := &desktop{}
	d.browser.available = true
	for path, want := range map[string]string{page: "openBrowser", "//server/share/a.html": "openLink"} {
		if got := d.linkClickAction(c.TerminalLink{Kind: "file", Path: path}, true); got != want {
			t.Errorf("clicking %q chose %s, want %s", path, got, want)
		}
	}
}

// Handing a page to the system must never run a program: the system follows a
// link named like a page to whatever it points at.
func TestLocalPageForTheSystemIsNeverAScript(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	page, script := filepath.Join(dir, "page.html"), filepath.Join(dir, "run.command")
	for _, file := range []string{page, script} {
		if err := os.WriteFile(file, nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	good, bad := filepath.Join(dir, "good.html"), filepath.Join(dir, "bad.html")
	for link, target := range map[string]string{good: page, bad: script} {
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symbolic links unavailable: %v", err)
		}
	}
	if got, err := resolveLocalPage(good); err != nil || got != page {
		t.Errorf("a link to a page opened %q, %v", got, err)
	}
	if got, err := resolveLocalPage(bad); err == nil {
		t.Errorf("a link to a script opened %q", got)
	}
}

// A local page may name itself as its icon. The Tab must still save, since a
// view that cannot be saved loses its Tabs and keeps the app from quitting.
func TestLocalPageTabStaysSavable(t *testing.T) {
	const address = "file:///tmp/report.html"
	tab := newBrowserTab("w", address, "default")
	page := &browserPage{tab: *tab}
	d := &desktop{}
	key := browserKey{"w", tab.ID}
	d.browser.pages = map[browserKey]*browserPage{key: page}
	d.browser.events = []browserEvent{{key: key, event: b.Event{Kind: b.Favicon, Text: address + "#"}}}
	d.processBrowserEvents()
	if page.timer != nil {
		page.timer.Stop()
	}
	view, err := core.CreateBlankChatView("w")
	if err != nil {
		t.Fatal(err)
	}
	view, err = core.InsertViewSidebarTab(view, &page.tab)
	if err != nil {
		t.Fatal(err)
	}
	view.Browser.RecentEntries = []c.BrowserRecentEntry{{URL: page.tab.URL, FaviconURL: page.tab.FaviconURL}}
	data, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ParseChatView(data); err != nil {
		t.Fatalf("the view with a local page cannot be saved: %v", err)
	}
}

// An SSH host's Agent reads the pages it holds, so none may show a file from
// this computer.
func TestRemotePageNeverShowsLocalFiles(t *testing.T) {
	const address = "file:///tmp/private.html"
	d := &desktop{}
	remote := &browserPage{tab: *newBrowserTab("w", blankBrowserPage, "private"), remoteGuest: true}
	d.navigateBrowser(remote, address)
	if !remote.failed || remote.tab.URL == address {
		t.Fatal("a page on an SSH host opened a local file")
	}
	restored := &browserPage{tab: *newBrowserTab("w", address, "private"), remoteGuest: true}
	if restored.guestAddress() != "" {
		t.Fatal("an SSH Agent would load the Tab's local file")
	}
}
