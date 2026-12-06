//go:build hearth_cef_smoke

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtimeclient"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func TestMain(m *testing.M) {
	if os.Getenv("HEARTH_RUN_WINDOW_TESTS") == "1" && os.Getenv("HEARTH_VERIFY_BROWSER_AGENT") == "1" {
		if err := verifyBrowserAgentWindow(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("PASS: packaged Browser agent window")
		return
	}
	os.Exit(m.Run())
}

// Exercise production admission, session persistence and CEF against disposable pages.
func verifyBrowserAgentWindow() error {
	root, err := os.MkdirTemp(os.Getenv("HEARTH_VERIFY_BROWSER_AGENT_ROOT"), "hearth-agent-window-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	browsers, err := b.PrepareDataRoot(filepath.Join(root, "browser"))
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		if err := os.Setenv("HEARTH_CEF_TEST_PROFILE_ROOT", browsers); err != nil {
			return err
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/target", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Target page</title><body style="background:#238a58">
<label>Query <input value="old" onkeydown="if(event.key==='Enter') document.querySelector('output').textContent=this.value"></label>
<output></output><label>Remember <input type="checkbox" onclick="document.querySelector('#remember-count').textContent='Remember clicks: '+(Number(this.dataset.clicks||0)+1);this.dataset.clicks=Number(this.dataset.clicks||0)+1"></label><p id="remember-count"></p>
<label>Choice <select aria-label="Choice" oninput="document.querySelector('#choice').textContent=this.value"><option value="a">First</option><option value="b">Second</option></select></label><p id="choice"></p>
<iframe title="Embedded form" srcdoc='<input placeholder="Frame field" oninput="document.querySelector(&apos;output&apos;).textContent=this.value"><output></output>'></iframe>
<iframe title="Clipped frame" style="position:fixed;top:calc(100vh - 100px);right:0;border:0;width:100px;height:200px" srcdoc='<style>body{margin:0;overflow:hidden}button,div{position:absolute;top:0;left:0;width:100px}button{height:200px}div{height:75px;background:red}</style><button>Clipped target</button><div></div>'></iframe>
<button onclick="document.querySelector('#dialog').textContent=prompt('Browser prompt')">Open prompt</button><p id="dialog"></p>
<select aria-label="Confirm choice" onchange="if(confirm('Apply selection?')) document.querySelector('#confirmed').textContent='selection confirmed'"><option value="">No selection</option><option value="yes">Confirm</option></select><p id="confirmed"></p>
<select id="large-choice" aria-label="Large choice" style="width:12em"></select>
<p>After large choice</p>
<script>for(let i=0;i<50;i++)document.querySelector('#large-choice').append(new Option("Option "+i+" "+"L".repeat(169),i+"V".repeat(498)));</script>
<label>Upload <input type="file" onchange="document.querySelector('#file').textContent=this.files[0].name"></label><p id="file"></p>
<a href="/attachment" download>Download fixture</a>
<div role="region" aria-label="Scrollable fixture" style="height:40px;overflow:auto" onscroll="document.querySelector('#scroll').textContent='fixture scrolled'"><p style="height:200px">Scroll content</p></div><p id="scroll"></p>
<button onclick="console.info('hearth fixture console');setTimeout(()=>{throw new Error('hearth fixture error')},10);fetch('/missing')">Log diagnostics</button>
<p><a href="/front">Leave target page</a></p>`)
	})
	mux.HandleFunc("/front", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Front page</title><h1>Keep this tab in front</h1><button id="guarded" onclick="document.querySelector('#guarded-count').textContent='Unexpected click'">Guarded target</button><label><input id="guarded-check" type="checkbox" onclick="document.querySelector('#guarded-count').textContent='Unexpected click'">Guarded checkbox</label><p id="guarded-count"></p>`)
	})
	mux.HandleFunc("/storage", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Profile verification</title>`)
	})
	mux.HandleFunc("/attachment", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="fixture.txt"`)
		fmt.Fprint(w, "Hearth download")
	})
	site := httptest.NewServer(mux)
	defer site.Close()
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	runtimeBinary := "hearth-runtime"
	if runtime.GOOS == "windows" {
		runtimeBinary += ".exe"
	}
	client, err := runtimeclient.Start(filepath.Join(filepath.Dir(executable), runtimeBinary),
		"--data-root", filepath.Join(root, "data"), "--work-root", filepath.Join(root, "work"))
	if err != nil {
		return err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	defer cancel()
	project := filepath.Join(root, "project")
	if err := os.Mkdir(project, 0700); err != nil {
		return err
	}
	_, model, err := app.NewProjectActivation(client).Add(ctx, c.ProjectAddInput{Path: project, Mode: "folder"})
	if err != nil {
		return err
	}
	for _, id := range []string{"target", "front"} {
		tab := &c.BrowserTab{
			WorktreeTabBase: c.WorktreeTabBase{ID: id, Kind: "browser", Title: id, Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
			WorktreeID:      model.Session.WorktreeID, URL: site.URL + "/" + id, ProfileID: "default", Zoom: 1,
			Viewport: c.BrowserViewport{Mode: "fill"}, ColorScheme: "system",
		}
		model.Session, err = core.InsertWorktreeSidebarTab(model.Session, tab)
		if err != nil {
			return err
		}
	}
	model.Session, err = client.UpdateWorktreeSession(ctx, model.Session)
	if err != nil {
		return err
	}
	d := &desktop{client: client, data: model, theme: u.NewTheme(false, nil)}
	d.preferences = app.OpenPreferences(filepath.Join(root, "preferences.json"), nil)
	var engine b.Engine
	outcome := make(chan error, 1)
	finished := false
	mygo.App.OnBeforeQuit(func(event *mygo.QuitEvent) {
		if !finished {
			event.PreventDefault()
		}
	})
	mygo.App.WhenReady(func() {
		engine, err = b.StartWithLanguage(browsers, b.LanguageFor("en"))
		if err != nil {
			finished = true
			outcome <- err
			mygo.App.Quit()
			return
		}
		d.mountBrowser(browsers)
		d.browser.profileRoot = browsers
		d.browser.engine = engine
		d.window = mygo.NewWindow(mygo.WindowOptions{Title: "Hearth Browser Agent verification", Width: 900, Height: 740,
			Content: n.View(func(ctx *n.Context) {
				d.processBrowserEvents()
				session := d.data.Session
				for _, item := range session.Tabs {
					tab, ok := item.(*c.BrowserTab)
					if !ok || !d.browserActive(browserKey{tab.WorktreeID, tab.ID}) {
						continue
					}
					page := d.browserView(tab)
					if page.page == nil {
						d.openBrowserGuest(browserKey{tab.WorktreeID, tab.ID}, page, tab.URL)
					}
					if page.page != nil {
						if !page.visible {
							page.visible = true
							page.page.Send(b.Visible, "", 1)
						}
						page.page.View(ctx).Fill()
					}
				}
			}),
		})
		d.window.Show()
		go func() {
			result := checkBrowserClearDataBeforeStartup(ctx, d.window, filepath.Join(root, "cold-browser"))
			if result != nil {
				result = fmt.Errorf("clear data before startup: %w", result)
			} else if result = checkBrowserAgentWindow(ctx, d, model.Session.WorktreeID, model.Session.ViewID, root, site.URL); result != nil {
				result = fmt.Errorf("Browser Agent window: %w", result)
			} else if result = checkBrowserCookiePolicies(ctx, d, model.Session, site.URL+"/storage"); result != nil {
				result = fmt.Errorf("cookie policies: %w", result)
			}
			mygo.RunOnMain(func() {
				finished = true
				if result == nil {
					fmt.Println("PASS: all Browser Agent fixture assertions")
				} else {
					fmt.Fprintln(os.Stderr, result)
				}
				outcome <- result
				d.browser.closing = true
				for _, page := range d.browser.pages {
					d.closeBrowserGuest(page)
				}
				if engine.Drain(mygo.App.Quit) {
					mygo.App.Quit()
				}
			})
		}()
	})
	if err := mygo.App.Run(); err != nil {
		return err
	}
	if engine != nil {
		engine.Shutdown()
	}
	select {
	case err := <-outcome:
		return err
	default:
		return errors.New("Browser window closed before the checks completed")
	}
}

// The confirmed scope must control which saved profile is reset, even before CEF starts.
func checkBrowserClearDataBeforeStartup(ctx context.Context, window *mygo.Window, root string) error {
	root, err := b.PrepareDataRoot(root)
	if err != nil {
		return err
	}
	page := &browserPage{tab: c.BrowserTab{ProfileID: "default", URL: blankBrowserPage, WorktreeID: "worktree"}, profileScopeID: "current-chat"}
	chat := chatBrowserProfile(page.tab.WorktreeID, page.profileScopeID)
	other := chatBrowserProfile(page.tab.WorktreeID, "other-chat")
	previous := strings.Repeat("1", 32)
	if err := b.WriteProfileVersions(root, map[string]string{sharedBrowserProfile: previous, chat: previous, other: previous}); err != nil {
		return err
	}
	d := &desktop{window: window, preferences: app.OpenPreferences(filepath.Join(root, "preferences.json"), nil)}
	if _, err := browserOnMain(ctx, func() (bool, error) {
		d.mountBrowser(root)
		return true, nil
	}); err != nil {
		return err
	}
	reset := func(policy app.BrowserCookiePolicy, global n.CheckState) (map[string]string, error) {
		var navigationStartedEarly bool
		if _, err := browserOnMain(ctx, func() (bool, error) {
			d.setBrowserCookiePolicy(string(policy))
			page.pendingAddress = ""
			d.openBrowserClearData(page)
			d.browser.clearData.global = global
			d.clearBrowserData()
			if prepared := d.browser.clearData.afterPreparation; prepared != nil {
				d.browser.clearData.afterPreparation = func(err error) {
					prepared(err)
					if err == nil {
						// A navigation arriving before the reset commits must not reload the old version map.
						address := "https://example.test"
						d.openBrowserGuest(browserKey{"worktree", "pending"}, page, address)
						navigationStartedEarly = d.browser.preparing || page.page != nil || page.pendingAddress != address
					}
				}
			}
			return true, nil
		}); err != nil {
			return nil, err
		}
		if err := browserPoll(ctx, func() bool {
			done, _ := browserOnMain(ctx, func() (bool, error) { return !d.browser.clearData.busy, nil })
			return done
		}); err != nil {
			return nil, err
		}
		if _, err := browserOnMain(ctx, func() (bool, error) {
			if navigationStartedEarly {
				return false, errors.New("first navigation did not wait for the profile reset")
			}
			if d.browser.clearData.open || d.browser.engine != nil {
				return false, errors.New("the reset did not finish without starting CEF")
			}
			return true, nil
		}); err != nil {
			return nil, err
		}
		return b.ReadProfileVersions(root)
	}
	versions, err := reset(app.BrowserCookiesShared, n.CheckOff)
	if err != nil {
		return err
	}
	sharedVersion := versions[sharedBrowserProfile]
	if sharedVersion == "" || sharedVersion == previous || versions[chat] != previous || versions[other] != previous {
		return fmt.Errorf("clearing shared data changed the wrong profile versions: %v", versions)
	}
	versions, err = reset(app.BrowserCookiesUntilExit, n.CheckOff)
	if err != nil {
		return err
	}
	if versions[sharedBrowserProfile] != sharedVersion || versions[chat] != previous || versions[other] != previous {
		return fmt.Errorf("clearing temporary data changed persisted profile versions: %v", versions)
	}
	versions, err = reset(app.BrowserCookiesPerChat, n.CheckOff)
	if err != nil {
		return err
	}
	chatVersion := versions[chat]
	if chatVersion == "" || chatVersion == previous || versions[sharedBrowserProfile] != sharedVersion || versions[other] != previous {
		return fmt.Errorf("clearing current Chat changed the wrong profile versions: %v", versions)
	}
	versions, err = reset(app.BrowserCookiesUntilExit, n.CheckOn)
	if err != nil {
		return err
	}
	for _, base := range []string{sharedBrowserProfile, chat, other} {
		if version := b.ProfileVersion(versions, base); version == "" || version == previous || version == chatVersion || version == sharedVersion {
			return fmt.Errorf("clearing global data left the old browser profile %q: %v", base, versions)
		}
	}
	return nil
}

func checkBrowserAgentWindow(ctx context.Context, d *desktop, worktree, view, root, site string) error {
	call := func(tool string, input map[string]any) (c.BrowserAgentResult, error) {
		timeout, cancel := context.WithTimeout(ctx, 9*time.Second)
		defer cancel()
		data, _ := json.Marshal(input)
		req := c.BrowserAgentRequest{Tool: tool, Arguments: data, WorktreeID: worktree, ViewID: view,
			Owner: "test-chat", LocalChat: true, SelectedTabID: "front"}
		reply := d.callBrowserAgent(timeout, req)
		if reply.Error != "" {
			return reply, fmt.Errorf("%s %v: %s", tool, input, reply.Error)
		}
		return reply, nil
	}
	snapshot := func() (map[string]string, error) {
		reply, err := call("browser_snapshot", map[string]any{"tab_id": "target"})
		if err != nil {
			return nil, err
		}
		var output struct {
			Items []struct{ Text, Ref string }
		}
		if err := json.Unmarshal([]byte(reply.Text), &output); err != nil {
			return nil, err
		}
		refs := make(map[string]string)
		for _, item := range output.Items {
			refs[item.Text] = item.Ref
		}
		return refs, nil
	}
	refs, err := snapshot()
	if err != nil {
		return err
	}
	// An already loaded tab can be observed before asynchronous subframes finish.
	if refs["Frame field"] == "" {
		err = browserPoll(ctx, func() bool {
			refs, _ = snapshot()
			return refs["Frame field"] != ""
		})
		if err != nil {
			return errors.New("same-origin iframe was missing from the tab snapshot")
		}
	}
	if err := checkBrowserClickRevalidation(ctx, d, worktree, call); err != nil {
		return err
	}
	commands := []struct {
		tool string
		args map[string]any
	}{
		{"browser_fill", map[string]any{"ref": refs["Query"], "text": "local query"}},
		{"browser_press", map[string]any{"ref": refs["Query"], "key": "Enter"}},
		{"browser_check", map[string]any{"ref": refs["Remember"]}},
		{"browser_check", map[string]any{"ref": refs["Remember"]}},
		{"browser_select", map[string]any{"ref": refs["Choice"], "value": "b"}},
		{"browser_fill", map[string]any{"ref": refs["Frame field"], "text": "framed"}},
		{"browser_scroll", map[string]any{"ref": refs["Scrollable fixture"], "delta_y": 35}},
		{"browser_inspect", map[string]any{"tab_id": "target", "action": "set_viewport", "width": 480, "height": 700}},
	}
	for _, command := range commands {
		if _, err := call(command.tool, command.args); err != nil {
			return err
		}
	}
	waited, err := call("browser_snapshot", map[string]any{"tab_id": "target", "mode": "full",
		"wait": map[string]any{"condition": "text_appears", "text": "fixture scrolled"}})
	if err != nil {
		return err
	}
	for _, expected := range []string{"local query", "framed", "fixture scrolled", "Remember clicks: 1", `"checked":"true"`, `"value":"b"`} {
		if !strings.Contains(waited.Text, expected) {
			return fmt.Errorf("missing page state %q in %s", expected, waited.Text)
		}
	}
	if _, err := call("browser_snapshot", map[string]any{"tab_id": "target",
		"wait": map[string]any{"condition": "text_appears", "text": "missing fixture text", "timeout_ms": 150}}); err == nil {
		return errors.New("a timed-out page condition reported success")
	}
	shot, err := call("browser_screenshot", map[string]any{"tab_id": "target"})
	if err != nil || len(shot.Image) == 0 {
		return fmt.Errorf("background screenshot unavailable: %v", err)
	}
	image, err := jpeg.Decode(bytes.NewReader(shot.Image))
	if err != nil {
		return err
	}
	bounds := image.Bounds()
	red, green, blue, _ := image.At(bounds.Min.X+bounds.Dx()/2, bounds.Max.Y-10).RGBA()
	if green <= red || green <= blue {
		return errors.New("the screenshot did not capture the background tab's content")
	}
	refs, err = snapshot()
	if err != nil {
		return err
	}
	for _, label := range []string{"Clipped target", "Confirm choice", "Large choice", "After large choice"} {
		if refs[label] == "" {
			return fmt.Errorf("the page snapshot did not preserve the reference for %q", label)
		}
	}
	scoped, err := call("browser_snapshot", map[string]any{"tab_id": "target", "scope_ref": refs["Large choice"]})
	if err != nil || !strings.Contains(scoped.Text, `"options_truncated":true`) || !strings.Contains(scoped.Text, "Option 0") {
		return fmt.Errorf("the scoped dropdown did not expose bounded options and its truncation flag: %v", err)
	}
	refs, err = snapshot()
	if err != nil {
		return err
	}
	if _, err := call("browser_click", map[string]any{"ref": refs["Clipped target"]}); err == nil {
		return errors.New("an iframe click was dispatched to the covered, clipped point")
	}
	dialog, err := call("browser_select", map[string]any{"ref": refs["Confirm choice"], "value": "yes"})
	if err != nil || !strings.Contains(dialog.Text, `"outcome":"dialog_opened"`) {
		return fmt.Errorf("select did not return while its confirmation dialog was open: %v %s", err, dialog.Text)
	}
	if _, err := call("browser_accept_dialog", map[string]any{"tab_id": "target"}); err != nil {
		return err
	}
	if _, err := call("browser_snapshot", map[string]any{"tab_id": "target",
		"wait": map[string]any{"condition": "text_appears", "text": "selection confirmed"}}); err != nil {
		return err
	}
	refs, err = snapshot()
	if err != nil {
		return err
	}
	if _, err := call("browser_click", map[string]any{"tab_id": "front", "ref": refs["Open prompt"]}); err == nil {
		return errors.New("an element reference was accepted in the wrong tab")
	}
	file := filepath.Join(root, "upload-fixture.txt")
	if err := os.WriteFile(file, []byte("upload"), 0600); err != nil {
		return err
	}
	for _, command := range []struct {
		tool string
		args map[string]any
	}{
		{"browser_click", map[string]any{"ref": refs["Open prompt"]}},
		{"browser_fill_dialog", map[string]any{"tab_id": "target", "text": "prompt response"}},
	} {
		if _, err := call(command.tool, command.args); err != nil {
			return err
		}
	}
	if _, err := call("browser_files", map[string]any{
		"tab_id": "target", "action": "upload", "ref": refs["Upload"], "path": file,
	}); err == nil {
		return errors.New("Browser upload accepted an Agent-supplied pathname")
	}
	type uploadLease struct {
		lease *browserAgentLease
		epoch int
	}
	upload, err := browserOnMain(ctx, func() (uploadLease, error) {
		page := d.browser.pages[browserKey{worktree, "target"}]
		lease := d.browser.agents[page.agentOwner]
		if lease == nil {
			return uploadLease{}, errors.New("Upload tab has no browser lease")
		}
		return uploadLease{lease, lease.epoch}, nil
	})
	if err != nil {
		return err
	}
	// Substitute the selection result for the native picker in this automated
	// fixture while exercising the same destination checks and CEF upload.
	chooseFixture := func(_ context.Context, _ *browserAgentLease, destination string) (string, error) {
		if destination != site {
			return "", fmt.Errorf("file chooser was targeted at %q, expected %q", destination, site)
		}
		return file, nil
	}
	changedDestination := func(ctx context.Context, lease *browserAgentLease, _ string) (string, error) {
		err := d.browserCDP(ctx, lease, upload.epoch, "Runtime.evaluate", map[string]any{
			"expression": `history.replaceState(null, "", "/changed-upload-destination")`,
		}, nil)
		return file, err
	}
	if _, err := d.browserAgentUpload(ctx, upload.lease, upload.epoch, refs["Upload"], changedDestination); err == nil {
		return errors.New("a file selection could reach a different upload destination")
	}
	if err := d.browserCDP(ctx, upload.lease, upload.epoch, "Runtime.evaluate", map[string]any{
		"expression": `history.replaceState(null, "", "/target")`,
	}, nil); err != nil {
		return err
	}
	if _, err := d.browserAgentUpload(ctx, upload.lease, upload.epoch, refs["Upload"], chooseFixture); err != nil {
		return err
	}
	download, err := call("browser_files", map[string]any{"tab_id": "target", "action": "download", "ref": refs["Download fixture"]})
	if err != nil {
		return err
	}
	var downloaded struct{ Path string }
	if err := json.Unmarshal([]byte(download.Text), &downloaded); err != nil {
		return err
	}
	if data, err := os.ReadFile(downloaded.Path); err != nil || string(data) != "Hearth download" {
		return fmt.Errorf("downloaded content is incorrect: %v", err)
	}
	verified, err := call("browser_snapshot", map[string]any{"tab_id": "target", "mode": "full",
		"wait": map[string]any{"condition": "text_appears", "text": "upload-fixture.txt"}})
	if err != nil {
		return err
	}
	if !strings.Contains(verified.Text, "prompt response") {
		return errors.New("the prompt response did not reach the page")
	}
	if _, err := call("browser_click", map[string]any{"ref": refs["Log diagnostics"]}); err != nil {
		return fmt.Errorf("click diagnostics fixture: %w", err)
	}
	diagnosticWait, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	var diagnostics string
	if err := browserPoll(diagnosticWait, func() bool {
		report, err := call("browser_inspect", map[string]any{"tab_id": "target"})
		diagnostics = report.Text
		return err == nil && strings.Contains(report.Text, "hearth fixture console") &&
			strings.Contains(report.Text, "hearth fixture error") && strings.Contains(report.Text, `"status":404`)
	}); err != nil {
		return fmt.Errorf("the target tab did not report its console, page error and failed request: %s", diagnostics)
	}
	var layout struct {
		Width  int `json:"layout_width"`
		Height int `json:"layout_height"`
	}
	// CEF can round the emulated size by one CSS pixel at fractional scale.
	if err := json.Unmarshal([]byte(diagnostics), &layout); err != nil ||
		layout.Width < 479 || layout.Width > 481 || layout.Height < 699 || layout.Height > 701 {
		return fmt.Errorf("the target tab did not use its requested 480×700 viewport: %s", diagnostics)
	}
	if _, err := call("browser_inspect", map[string]any{"tab_id": "target", "action": "reset_viewport"}); err != nil {
		return err
	}
	focused, err := browserOnMain(ctx, func() (bool, error) {
		return d.browserActive(browserKey{worktree, "front"}) && !d.browserActive(browserKey{worktree, "target"}), nil
	})
	if err != nil || !focused {
		return errors.New("background automation changed the displayed tab")
	}
	next, err := call("browser_open", map[string]any{"action": "new", "url": site + "/front"})
	if err != nil {
		return err
	}
	var opened struct {
		ID string `json:"tab_id"`
	}
	if err := json.Unmarshal([]byte(next.Text), &opened); err != nil || opened.ID == "" || opened.ID == "front" {
		return errors.New("browser_open new did not create a tab")
	}
	usesShared, err := browserOnMain(ctx, func() (bool, error) {
		page := d.browser.pages[browserKey{worktree, opened.ID}]
		return page != nil && page.storageProfile == "default", nil
	})
	if err != nil || !usesShared {
		return errors.New("a new local Chat Agent tab did not use the shared profile")
	}
	for _, action := range []string{"navigate", "back", "forward", "reload"} {
		args := map[string]any{"action": action, "tab_id": opened.ID}
		if action == "navigate" {
			args["url"] = site + "/target"
		}
		if _, err := call("browser_open", args); err != nil {
			return err
		}
	}
	navRefs, err := snapshot()
	if err != nil {
		return err
	}
	oldRef := navRefs["Leave target page"]
	if _, err := call("browser_click", map[string]any{"ref": oldRef}); err != nil {
		return err
	}
	// Confirm the new document has committed without refreshing the Agent's refs.
	if err := browserPoll(ctx, func() bool {
		var tree struct {
			FrameTree struct{ Frame struct{ URL string } }
		}
		return d.browserCDP(ctx, upload.lease, 0, "Page.getFrameTree", nil, &tree) == nil &&
			tree.FrameTree.Frame.URL == site+"/front"
	}); err != nil {
		return fmt.Errorf("page did not navigate after the click: %w", err)
	}
	waitForGone := map[string]any{"condition": "element_gone", "ref": oldRef}
	if _, err := call("browser_snapshot", map[string]any{"tab_id": "front", "wait": waitForGone}); err == nil || !strings.Contains(err.Error(), "stale_ref") {
		return fmt.Errorf("another tab accepted the old ref: %v", err)
	}
	observed, err := call("browser_snapshot", map[string]any{"tab_id": "target", "wait": waitForGone})
	if err != nil || !strings.Contains(observed.Text, "Keep this tab in front") {
		return fmt.Errorf("waiting for the old element after navigation did not return the new page: %v", err)
	}
	if _, err := call("browser_click", map[string]any{"ref": oldRef}); err == nil {
		return errors.New("a ref survived replacement of its document")
	}
	reloaded, err := snapshot()
	if err != nil {
		return err
	}
	if reloaded["Keep this tab in front"] == "" {
		return errors.New("navigation did not replace the original page")
	}
	if _, err := browserOnMain(ctx, func() (bool, error) {
		page := d.browser.pages[browserKey{worktree, "target"}]
		d.closeBrowserTab(&page.tab)
		return true, nil
	}); err != nil {
		return err
	}
	if _, err := call("browser_click", map[string]any{"ref": reloaded["Keep this tab in front"]}); err == nil {
		return errors.New("a ref survived closing its tab")
	}
	return nil
}

// A page change after preparing a click must not activate the wrong control.
func checkBrowserClickRevalidation(ctx context.Context, d *desktop, worktree string,
	call func(string, map[string]any) (c.BrowserAgentResult, error)) error {
	key := browserKey{worktree, "front"}
	observed, err := call("browser_snapshot", map[string]any{"tab_id": key.tab})
	if err != nil {
		return err
	}
	var snapshot struct {
		Items []struct{ Text, Ref string }
	}
	if err := json.Unmarshal([]byte(observed.Text), &snapshot); err != nil {
		return err
	}
	refs := make(map[string]string)
	for _, item := range snapshot.Items {
		refs[item.Text] = item.Ref
	}
	if refs["Guarded target"] == "" || refs["Guarded checkbox"] == "" {
		return errors.New("the guarded controls were missing from the snapshot")
	}
	if _, err := browserOnMain(ctx, func() (bool, error) {
		page := d.browser.pages[key]
		if page == nil || !page.visible || !d.browserActive(key) {
			return false, errors.New("the guarded controls' tab was not presented")
		}
		return true, nil
	}); err != nil {
		return err
	}

	mutate := func(expression string) {
		d.browser.beforeAgentClickRecheck = func(ctx context.Context, lease *browserAgentLease) error {
			var result struct {
				Result struct{ Value bool }
			}
			if err := d.browserCDP(ctx, lease, 0, "Runtime.evaluate", map[string]any{
				"expression": expression, "returnByValue": true,
			}, &result); err != nil {
				return err
			}
			if !result.Result.Value {
				return errors.New("the page mutation did not run before click revalidation")
			}
			return nil
		}
	}
	defer func() { d.browser.beforeAgentClickRecheck = nil }()
	mutate(`
(() => {
  const target = document.querySelector('#guarded');
  const box = target.getBoundingClientRect();
  const cover = document.createElement('button');
  cover.textContent = 'Covering control';
  Object.assign(cover.style, {position:'fixed', zIndex:100, top:box.top+'px', left:box.left+'px', width:box.width+'px', height:box.height+'px'});
  cover.onclick = target.onclick;
  document.body.append(cover);
  return true;
})()`)
	if _, err := call("browser_click", map[string]any{"tab_id": key.tab, "ref": refs["Guarded target"]}); err == nil ||
		!strings.Contains(err.Error(), "The browser element or document changed") {
		return fmt.Errorf("click did not reject the newly covered target: %v", err)
	}
	for _, action := range []struct {
		tool    string
		checked bool
	}{{"browser_check", true}, {"browser_uncheck", false}} {
		mutate(fmt.Sprintf("(document.querySelector('#guarded-check').checked = %t, true)", action.checked))
		reply, err := call(action.tool, map[string]any{"tab_id": key.tab, "ref": refs["Guarded checkbox"]})
		if err != nil || !strings.Contains(reply.Text, `"dispatched":false`) {
			return fmt.Errorf("%s did not skip the click after the checkbox reached the requested state: %s %v", action.tool, reply.Text, err)
		}
	}
	after, err := call("browser_snapshot", map[string]any{"tab_id": key.tab})
	if err != nil {
		return err
	}
	if strings.Contains(after.Text, "Unexpected click") {
		return errors.New("a guarded operation dispatched a click after the page changed")
	}
	return nil
}

// Cookies and site storage must follow the selected Chat scope on real guests.
func checkBrowserCookiePolicies(ctx context.Context, d *desktop, blank *c.WorktreeSession, address string) error {
	worktree := blank.WorktreeID
	keys := []browserKey{{worktree, "cookie-first"}, {worktree, "cookie-sibling"}, {worktree, "cookie-other-chat"}}
	_, err := browserOnMain(ctx, func() (bool, error) {
		for i, key := range keys {
			owner := blank.Browser.ProfileScopeID
			if i == 2 {
				owner += "-other"
			}
			tab := &c.BrowserTab{WorktreeTabBase: c.WorktreeTabBase{ID: key.tab}, WorktreeID: worktree, ProfileID: "default", URL: address, Zoom: 1}
			page := d.browserView(tab)
			page.profileScopeID = owner
			d.openBrowserGuest(key, page, address)
		}
		return true, nil
	})
	if err != nil {
		return err
	}
	evaluate := func(key browserKey, expression string) (string, error) {
		step, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		var response struct {
			Result struct{ Value string }
		}
		err := browserPoll(step, func() bool {
			response.Result.Value = ""
			return d.pageCDP(step, 0, "Runtime.evaluate", map[string]any{
				"expression":    "location.href === " + fmt.Sprintf("%q", address) + " && (" + expression + ")",
				"returnByValue": true,
			}, &response, func() (*browserPage, error) {
				page := d.browser.pages[key]
				if d.browser.clearData.busy || page == nil || page.page == nil {
					return nil, errors.New("browser profile is switching")
				}
				return page, nil
			}) == nil && response.Result.Value != ""
		})
		return response.Result.Value, err
	}
	read := "document.cookie + '|' + (localStorage.getItem('fixture') || '')"
	set := "(document.cookie = 'fixture=present; Max-Age=600', localStorage.setItem('fixture', 'present'), 'done')"
	for _, policy := range []app.BrowserCookiePolicy{app.BrowserCookiesShared, app.BrowserCookiesPerChat, app.BrowserCookiesUntilExit} {
		_, err := browserOnMain(ctx, func() (bool, error) {
			d.setBrowserCookiePolicy(string(policy))
			return true, nil
		})
		if err != nil {
			return err
		}
		if _, err := evaluate(keys[0], set); err != nil {
			return fmt.Errorf("set storage under %s: %w", policy, err)
		}
		if policy == app.BrowserCookiesPerChat {
			landing, err := d.client.CreateChatTab(ctx, c.ChatTabCreateInput{WorktreeID: worktree, Landing: true})
			if err != nil {
				return err
			}
			thread := landing.Snapshot.Thread.ID
			promoted, err := d.client.OpenChatTab(ctx, c.ChatTabOpenInput{
				WorktreeID: worktree, ThreadID: thread, TabID: "promoted-chat", TargetGroupID: blank.FocusedGroupID, OpenMode: "pinned",
			})
			if err != nil {
				return err
			}
			view := promoted.WorktreeSession
			arguments, _ := json.Marshal(map[string]string{"action": "new", "url": address})
			reply := d.callBrowserAgent(ctx, c.BrowserAgentRequest{
				Tool: "browser_open", Arguments: arguments, WorktreeID: worktree, Owner: thread,
				ViewID: view.ViewID, ProfileScopeID: view.Browser.ProfileScopeID, LocalChat: true,
			})
			var opened struct {
				TabID string `json:"tab_id"`
			}
			if err := json.Unmarshal([]byte(reply.Text), &opened); reply.Error != "" || err != nil || opened.TabID == "" {
				return fmt.Errorf("the promoted Chat could not open a Browser Tab: %s %v", reply.Error, err)
			}
			if value, err := evaluate(browserKey{worktree, opened.TabID}, read); err != nil || value != "fixture=present|present" {
				return fmt.Errorf("the new Browser Tab did not use the pre-Chat Cookie and site storage: %q %v", value, err)
			}
		}
		for i, key := range keys {
			want := "fixture=present|present"
			if i == 2 && policy != app.BrowserCookiesShared {
				want = "|"
			}
			if value, err := evaluate(key, read); err != nil || value != want {
				return fmt.Errorf("profile %s, tab %s: got %q, want %q, error %v", policy, key.tab, value, want, err)
			}
		}
		if policy != app.BrowserCookiesShared {
			if _, err := evaluate(keys[2], set); err != nil {
				return fmt.Errorf("set storage in the other Chat under %s: %w", policy, err)
			}
		}
		_, err = browserOnMain(ctx, func() (bool, error) {
			d.openBrowserClearData(d.browser.pages[keys[0]])
			d.clearBrowserData()
			return true, nil
		})
		if err != nil {
			return err
		}
		for _, key := range keys[:2] {
			if value, err := evaluate(key, read); err != nil || value != "|" {
				return fmt.Errorf("cleared profile %s had storage %q: %v", policy, value, err)
			}
		}
		other := "|"
		if policy != app.BrowserCookiesShared {
			other = "fixture=present|present"
		}
		if value, err := evaluate(keys[2], read); err != nil || value != other {
			return fmt.Errorf("clearing %s changed the other Chat to %q, want %q: %v", policy, value, other, err)
		}
	}
	_, err = browserOnMain(ctx, func() (bool, error) {
		d.setBrowserCookiePolicy(string(app.BrowserCookiesShared))
		d.openBrowserClearData(d.browser.pages[keys[0]])
		d.browser.clearData.global = n.CheckOn
		d.clearBrowserData()
		return true, nil
	})
	if err != nil {
		return err
	}
	if _, err := evaluate(keys[0], read); err != nil {
		return err
	}
	_, err = browserOnMain(ctx, func() (bool, error) {
		d.setBrowserCookiePolicy(string(app.BrowserCookiesUntilExit))
		return true, nil
	})
	if err != nil {
		return err
	}
	if value, err := evaluate(keys[2], read); err != nil || value != "|" {
		return fmt.Errorf("global clearing left the other Chat's temporary storage %q: %v", value, err)
	}
	return nil
}
