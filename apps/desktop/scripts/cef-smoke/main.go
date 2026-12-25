//go:build hearth_cef_smoke

// Package main exercises the packaged CEF runtime in a real MyGo window.
// Build beside the packaged executable so it uses the same helper lookup.
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	socks "github.com/things-go/go-socks5"
)

func main() {
	if os.Getenv("HEARTH_RUN_WINDOW_TESTS") != "1" {
		log.Fatal("set HEARTH_RUN_WINDOW_TESTS=1 to open the CEF smoke window")
	}
	keyboardPopupOnly := os.Getenv("HEARTH_CEF_VERIFY_KEYBOARD_POPUP") == "1"
	root, err := os.MkdirTemp("", "hearth-cef-smoke-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(root)
	root, err = browser.PrepareDataRoot(root)
	if err != nil {
		log.Fatal(err)
	}
	if runtime.GOOS == "darwin" {
		if err := os.Setenv("HEARTH_CEF_TEST_PROFILE_ROOT", root); err != nil {
			log.Fatal(err)
		}
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/language" {
			fmt.Fprint(w, r.Header.Get("Accept-Language"))
			return
		}
		if r.URL.Path == "/private" {
			fmt.Fprint(w, `<script>document.title=localStorage.getItem("hearth-cef")?"leaked":"isolated:"+navigator.language</script>`)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "hearth_probe", Value: "isolated-cookie", MaxAge: 3600, Path: "/"})
		fmt.Fprint(w, `<!doctype html><body style="background:#238a58">Hearth verification needle<input style="position:absolute;left:20px;top:40px;width:200px;height:90px" onclick="this.dataset.clicked='once'" oninput="if(this.value==='Hearth')document.title='Hearth CEF typed'"><script>localStorage.setItem("hearth-cef","default");function size(){if(innerWidth>100&&innerHeight>100)document.title="Hearth CEF rendered"};onresize=size;size()</script>`)
	}))
	defer site.Close()
	// The gateway stands in for an SSH host whose localhost serves the site.
	gateway, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = gateway.Close() }()
	go func() {
		_ = socks.NewServer(socks.WithCredential(socks.StaticCredentials{"smoke": "smoke"})).Serve(gateway)
	}()
	var retried atomic.Bool
	proxy, err := browser.NewRemoteProxy(func(context.Context) (browser.HostGateway, error) {
		if !retried.Load() {
			return browser.HostGateway{}, errors.New("the SSH host is away")
		}
		return browser.HostGateway{Port: gateway.Addr().(*net.TCPAddr).Port, User: "smoke", Secret: "smoke"}, nil
	})
	if err != nil {
		log.Fatal(err)
	}
	defer proxy.Close()
	var engine browser.Engine
	var page *browser.Page
	typed := make(chan struct{}, 1)
	automation := make(chan browser.Event, 8)
	dialogs := make(chan string, 8)
	found, passed := false, false
	timer := time.AfterFunc(90*time.Second, func() { log.Fatal("timed out waiting for page layout, find result or guest shutdown") })
	defer timer.Stop()
	mygo.App.WhenReady(func() {
		w := mygo.NewWindow(mygo.WindowOptions{Title: "Hearth CEF verification", Width: 640, Height: 480, Content: n.View(func(ctx *n.Context) {
			if page != nil {
				// Dark, so that a page without a canvas of its own shows.
				page.View(ctx).Fill().Background(n.RGB(0x14, 0x14, 0x14))
			}
		})})
		engine, err = browser.StartWithLanguage(root, browser.LanguageFor("ja"))
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println("CEF initialized")
		page, err = engine.Open(w, "default", site.URL, func(ev browser.Event) {
			if ev.Kind == browser.Address || ev.Kind == browser.Title || ev.Kind == browser.FindResult {
				fmt.Printf("Default guest: %+v\n", ev)
			}
			if ev.Kind == browser.Loading || ev.Kind == browser.LoadStart {
				go w.Invalidate()
			}
			switch ev.Kind {
			case browser.AutomationReply:
				automation <- ev
			case browser.DialogChanged:
				dialogs <- ev.Text
			case browser.Popup:
				if keyboardPopupOnly {
					log.Fatal("automated keyboard input handed a page to the system browser")
				}
			case browser.Title:
				if ev.Text == "Hearth CEF typed" {
					select {
					case typed <- struct{}{}:
					default:
					}
				}
				if ev.Text == "Hearth CEF rendered" {
					page.Send(browser.Find, "verification needle", 0)
				}
			case browser.FindResult:
				if ev.C != 0 && ev.A > 0 && !found {
					found = true
					// Let the CEF callback return before closing its page.
					go func() {
						if keyboardPopupOnly {
							verifyKeyboardPopup(page, automation)
							mygo.RunOnMain(func() {
								passed = true
								page.Close()
								page = nil
								w.Invalidate()
								if engine.Drain(mygo.App.Quit) {
									mygo.App.Quit()
								}
							})
							return
						}
						if runtime.GOOS != "darwin" {
							verifyPixels(w, 0x238a58)
							verifyDisplayScale(w, page, automation)
							verifyCanvas(w, page, automation)
							verifyDialogs(page, automation, dialogs)
						}
						verifyAutomation(engine, page, automation, typed)
						verifyDeviceViewport(page, automation)
						mygo.RunOnMain(func() {
							regular := page
							regular.Send(browser.Visible, "", 0)
							page, err = engine.Open(w, proxy.Profile("private-smoke"), "about:blank", func(ev browser.Event) {
								if ev.Kind == browser.Title {
									fmt.Printf("Private title: %s\n", ev.Text)
								}
								switch ev.Kind {
								case browser.LoadError:
									if !retried.Load() && ev.Text == site.URL+"/private" {
										retried.Store(true)
										go mygo.RunOnMain(func() { page.Send(browser.Navigate, site.URL+"/private", 0) })
										return
									}
									fallthrough
								case browser.Crash:
									log.Fatalf("private CEF guest failed: %+v", ev)
								case browser.Title:
									if ev.Text == "leaked" {
										log.Fatal("private page read default profile storage")
									}
									if ev.Text != "isolated:zh-HK" || passed {
										return
									}
									if !retried.Load() {
										log.Fatal("the guest reached this computer instead of its SSH host")
									}
									fmt.Println("PASS: a page on an SSH host never reached this computer, and recovered on the same guest once the host was back")
									passed = true
									go mygo.RunOnMain(func() {
										page.Close()
										regular.Close()
										page = nil
										engine.ReleasePrivateProfile(proxy.Profile("private-smoke"))
										w.Invalidate()
										if engine.Drain(mygo.App.Quit) {
											mygo.App.Quit()
										}
									})
								}
							})
							if err != nil {
								log.Fatal(err)
							}
							page.Send(browser.RestrictToHost, "", 0)
							page.Send(browser.Navigate, site.URL+"/private", 0)
							w.Invalidate()
						})
					}()
				}
			case browser.LoadError, browser.Crash:
				log.Fatalf("CEF guest failed: %+v", ev)
			}
		})
		if err != nil {
			log.Fatal(err)
		}
		w.Show()
		w.Invalidate()
	})
	if err = mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
	if engine != nil {
		engine.Shutdown()
	}
	if !passed {
		log.Fatal("window closed before the find result")
	}
	if !keyboardPopupOnly {
		fmt.Println("PASS: embedded page sized, JavaScript executed, text found, private storage isolated, guests drained")
	}
}

// On the off-screen-rendered platforms, read the final composited MyGo image.
// Chromium may deliver the title and find result before its first paint.
func verifyPixels(w *mygo.Window, want uint32) {
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := w.CapturePage(); err == nil {
			if img, err := png.Decode(bytes.NewReader(data)); err == nil {
				r, g, b, _ := img.At(img.Bounds().Dx()/2, img.Bounds().Dy()/2).RGBA()
				if r>>8<<16|g>>8<<8|b>>8 == want {
					return
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	log.Fatalf("CEF page background #%06x missing from the MyGo window", want)
}

// verifyCanvas checks that a page which sets no background stays readable: it is
// white like in every browser, whatever Hearth's own theme is.
func verifyCanvas(w *mygo.Window, page *browser.Page, events <-chan browser.Event) {
	setBackground := func(id int, value string) {
		browserAutomationRequest(page, events, id, 0, "Runtime.evaluate", map[string]any{"expression": "document.body.style.background='" + value + "'"})
	}
	setBackground(904, "")
	verifyPixels(w, 0xffffff)
	setBackground(905, "#238a58")
	verifyPixels(w, 0x238a58)
	fmt.Println("PASS: a page without a background is white")
}

// verifyDialogs checks that a page waits on its dialogs and gets the answer that
// was given, from Hearth's own dialog or from an Agent, instead of a refusal
// nobody made.
func verifyDialogs(page *browser.Page, events <-chan browser.Event, dialogs <-chan string) {
	next := func() string {
		select {
		case raw := <-dialogs:
			return raw
		case <-time.After(8 * time.Second):
			log.Fatal("CEF did not report a JavaScript dialog")
			return ""
		}
	}
	// The page runs its dialog after this returns, as the dialog blocks replies.
	open := func(id int, expression string) browser.Dialog {
		browserAutomationRequest(page, events, id, 0, "Runtime.evaluate", map[string]any{"expression": "setTimeout(()=>{globalThis.answer=" + expression + "}, 0); 0"})
		var dialog browser.Dialog
		if err := json.Unmarshal([]byte(next()), &dialog); err != nil {
			log.Fatal(err)
		}
		return dialog
	}
	expect := func(id int, want string) {
		reply := browserAutomationRequest(page, events, id, 0, "Runtime.evaluate", map[string]any{"expression": "JSON.stringify(answer)", "returnByValue": true})
		var result struct{ Result struct{ Value string } }
		if json.Unmarshal([]byte(reply.Text), &result) != nil || result.Result.Value != want {
			log.Fatalf("the page got a wrong answer to its dialog, want %s: %s", want, reply.Text)
		}
	}
	answer := func(id int, accept bool, text string) {
		mygo.RunOnMain(func() { page.AnswerDialog(id, accept, text) })
	}

	confirm := open(906, "confirm('Delete it?')")
	if confirm.Type != "confirm" || confirm.Message != "Delete it?" || !strings.HasPrefix(confirm.Origin, "http://127.0.0.1:") {
		log.Fatalf("CEF described the dialog wrongly: %+v", confirm)
	}
	answer(confirm.ID, true, "")
	expect(907, "true")

	prompt := open(908, "prompt('Name', 'old')")
	if prompt.Type != "prompt" || prompt.Value != "old" {
		log.Fatalf("CEF described the prompt wrongly: %+v", prompt)
	}
	// An answer to the dialog before this one must not reach it.
	answer(confirm.ID, false, "")
	answer(prompt.ID, true, "新名字")
	expect(909, `"新名字"`)

	browserAutomationRequest(page, events, 910, 0, "Page.enable", nil)
	open(911, "confirm('For the Agent')")
	browserAutomationRequest(page, events, 912, 0, "Page.handleJavaScriptDialog", map[string]any{"accept": true})
	if raw := next(); raw != "" {
		log.Fatalf("the dialog an Agent answered stayed open: %s", raw)
	}
	expect(913, "true")
	browserAutomationRequest(page, events, 914, 0, "Page.disable", nil)
	fmt.Println("PASS: JavaScript dialogs waited for and returned their answers")
}

// Exercise the actual MyGo pointer and keyboard paths on an X11 test display.
func verifyInput(typed <-chan struct{}) {
	id, err := exec.Command("xdotool", "search", "--onlyvisible", "--pid", strconv.Itoa(os.Getpid()), "--name", "Hearth CEF verification").Output()
	if err != nil {
		log.Fatal(err)
	}
	window := strings.Fields(string(id))
	if len(window) != 1 {
		log.Fatalf("unexpected test windows: %q", id)
	}
	if output, err := exec.Command("xdotool", "windowfocus", "--sync", window[0], "mousemove", "--window", window[0], "75", "80", "click", "1", "type", "Hearth").CombinedOutput(); err != nil {
		log.Fatalf("xdotool: %v %s", err, output)
	}
	select {
	case <-typed:
		fmt.Println("PASS: clicked the DOM input and typed through MyGo")
	case <-time.After(8 * time.Second):
		log.Fatal("CEF page did not receive the pointer and keyboard input")
	}
}

// A preview must use the selected CSS breakpoint and capture the entire page
// viewport, even when the window can only display a scaled-down version.
func verifyDeviceViewport(page *browser.Page, events <-chan browser.Event) {
	wait := func(id int) browser.Event {
		select {
		case event := <-events:
			if event.A != id || event.B == 0 {
				log.Fatalf("CEF device preview request %d failed: %+v", id, event)
			}
			return event
		case <-time.After(8 * time.Second):
			log.Fatalf("CEF device preview request %d timed out", id)
			return browser.Event{}
		}
	}
	setSize := func(id int, metrics browser.ViewportMetrics) {
		mygo.RunOnMain(func() { page.SetViewport(id, metrics) })
		wait(id)
	}
	call := func(id int, method string, params map[string]any) browser.Event {
		wire, _ := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
		mygo.RunOnMain(func() { page.Send(browser.AutomationCommand, string(wire), 0) })
		return wait(id)
	}
	readSize := func(id int) string {
		event := call(id, "Runtime.evaluate", map[string]any{
			"expression":    "new Promise(resolve=>requestAnimationFrame(()=>resolve(innerWidth+'x'+innerHeight+':'+matchMedia('(max-width: 600px)').matches)))",
			"awaitPromise":  true,
			"returnByValue": true,
		})
		var result struct{ Result struct{ Value string } }
		if err := json.Unmarshal([]byte(event.Text), &result); err != nil || result.Result.Value == "" {
			log.Fatalf("CEF viewport could not be read: %s", event.Text)
		}
		return result.Result.Value
	}
	original := readSize(950)
	setSize(951, browser.ViewportMetrics{Width: 390, Height: 844, Scale: 0.5})
	if got := readSize(952); got != "390x844:true" {
		log.Fatalf("scaled phone preview used the wrong CSS viewport: %s", got)
	}
	setSize(953, browser.ViewportMetrics{Width: 390, Height: 844, Scale: 2})
	if got := readSize(954); got != "390x844:true" {
		log.Fatalf("magnifying the phone preview changed its CSS viewport: %s", got)
	}
	setSize(955, browser.ViewportMetrics{Width: 3840, Height: 2160, Scale: 0.125})
	if got := readSize(956); got != "3840x2160:false" {
		log.Fatalf("scaled 4K preview used the wrong CSS viewport: %s", got)
	}
	capture := call(957, "Hearth.captureViewport", map[string]any{
		"format": "png", "fromSurface": true, "captureBeyondViewport": true,
		"clip": map[string]int{"x": 0, "y": 0, "width": 3840, "height": 2160, "scale": 1},
	})
	var imageReply struct{ Data string }
	if err := json.Unmarshal([]byte(capture.Text), &imageReply); err != nil {
		log.Fatal(err)
	}
	size, _, err := image.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(imageReply.Data)))
	if err != nil || size.Width != 3840 || size.Height != 2160 {
		log.Fatalf("CEF captured the wrong preview area: %dx%d (%v)", size.Width, size.Height, err)
	}
	setSize(958, browser.ViewportMetrics{})
	if got := readSize(959); got != original {
		log.Fatalf("closing the device preview did not restore %s: %s", original, got)
	}
	fmt.Println("PASS: device preview switched CSS breakpoints, captured the 4K viewport, and restored the window size")
}

func browserAutomationRequest(page *browser.Page, events <-chan browser.Event, id, epoch int, method string, params map[string]any) browser.Event {
	wire, _ := json.Marshal(map[string]any{"id": id, "epoch": epoch, "method": method, "params": params})
	mygo.RunOnMain(func() { page.Send(browser.AutomationCommand, string(wire), 0) })
	select {
	case event := <-events:
		if event.A != id {
			log.Fatalf("CEF replied to %d while waiting for %d %s", event.A, id, method)
		}
		return event
	case <-time.After(8 * time.Second):
		log.Fatalf("CEF automation did not reply to %d %s", id, method)
		return browser.Event{}
	}
}

// verifyDisplayScale checks that a page Hearth draws itself has the pixels of
// the display, not one per DIP stretched to fit.
func verifyDisplayScale(w *mygo.Window, page *browser.Page, events <-chan browser.Event) {
	shot, err := w.CapturePage()
	if err != nil {
		log.Fatal(err)
	}
	pixels, err := png.DecodeConfig(bytes.NewReader(shot))
	if err != nil {
		log.Fatal(err)
	}
	reply := browserAutomationRequest(page, events, 903, 0, "Runtime.evaluate", map[string]any{"expression": "Math.round(innerWidth*devicePixelRatio)", "returnByValue": true})
	var result struct{ Result struct{ Value int } }
	if err := json.Unmarshal([]byte(reply.Text), &result); err != nil {
		log.Fatal(err)
	}
	// A fractional scale may round the two widths differently.
	if drift := result.Result.Value - pixels.Width; drift < -2 || drift > 2 {
		log.Fatalf("the page is %d pixels wide in a window of %d", result.Result.Value, pixels.Width)
	}
	fmt.Printf("PASS: the page draws all %d pixels of the window's width\n", pixels.Width)
}

func verifyAutomation(engine browser.Engine, page *browser.Page, events <-chan browser.Event, typed <-chan struct{}) {
	call := func(id, epoch int, method string, params map[string]any) browser.Event {
		return browserAutomationRequest(page, events, id, epoch, method, params)
	}
	if runtime.GOOS == "darwin" {
		// Only the simulated keychain records this access when CEF opens the cookie store.
		result := call(900, 0, "Browser.getHistogram", map[string]any{"name": "OSX.Keychain.Access"})
		var report struct{ Histogram struct{ Count int } }
		if result.B == 0 || json.Unmarshal([]byte(result.Text), &report) != nil || report.Histogram.Count == 0 {
			log.Fatal("CEF did not use the test keychain")
		}
		fmt.Println("PASS: browser cookie storage used the simulated keychain")
	}
	// A canceled control epoch must not dispatch a mutation to the page.
	const changeTitle = "document.title = 'Browser automation dispatched'"
	mygo.RunOnMain(func() { page.Send(browser.AutomationEpoch, "", 1) })
	if result := call(1, 1, "Runtime.evaluate", map[string]any{"expression": changeTitle}); result.B == 0 {
		log.Fatalf("CEF browser operation was rejected: %s", result.Text)
	}
	mygo.RunOnMain(func() { page.Send(browser.AutomationEpoch, "", 2) })
	if result := call(2, 1, "Runtime.evaluate", map[string]any{"expression": "document.title = 'Wrong epoch'"}); result.B != 0 {
		log.Fatal("CEF dispatched a browser operation from the previous document epoch")
	}
	result := call(3, 0, "Runtime.evaluate", map[string]any{"expression": "document.title", "returnByValue": true})
	if result.B == 0 || !strings.Contains(result.Text, "Browser automation dispatched") {
		log.Fatal("CEF did not preserve the page after rejecting a stale operation")
	}
	mygo.RunOnMain(func() { page.Send(browser.AutomationEpoch, "", 3) })
	// A click reaches only what has been drawn. Without a usable GPU, Chromium
	// restarts its GPU process a few times before it draws the first frame.
	if frame := call(890, 0, "Runtime.evaluate", map[string]any{"expression": "new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))", "awaitPromise": true}); frame.B == 0 {
		log.Fatalf("CEF did not draw the page: %s", frame.Text)
	}
	if click := call(4, 3, "Hearth.click", map[string]any{"x": 80, "y": 70}); click.B == 0 {
		log.Fatal("CEF did not dispatch a click")
	}
	if typed := call(5, 3, "Input.insertText", map[string]any{"text": "Agent input"}); typed.B == 0 {
		log.Fatal("CEF did not dispatch text")
	}
	result = call(6, 0, "Runtime.evaluate", map[string]any{"expression": "document.querySelector('input').dataset.clicked + ':' + document.querySelector('input').value", "returnByValue": true})
	if result.B == 0 || !strings.Contains(result.Text, "once:Agent input") {
		log.Fatalf("CEF did not type into the clicked target: %s", result.Text)
	}
	// Clear the fixture field before the separate native-input check.
	call(7, 0, "Runtime.evaluate", map[string]any{"expression": "document.querySelector('input').value = ''"})
	// A dense page must survive the native reply boundary at the agent's capture size.
	// The quality keeps the reply above 1 MiB with every encoder; the one without
	// a GPU packs tighter.
	call(901, 0, "Runtime.evaluate", map[string]any{"expression": `(() => {const c=document.createElement("canvas"); c.id="noise-fixture"; c.width=c.height=1280; c.style.cssText="position:absolute;top:0;left:0;z-index:999"; document.body.append(c); const g=c.getContext("2d"), image=g.createImageData(1280,1280); let s=1; for(let i=0;i<image.data.length;i+=4){s=(Math.imul(s,1664525)+1013904223)>>>0; image.data[i]=s>>>24; image.data[i+1]=(s>>>16)&255; image.data[i+2]=(s>>>8)&255; image.data[i+3]=255;} g.putImageData(image,0,0);})()`})
	sh := call(8, 0, "Hearth.captureViewport", map[string]any{"format": "jpeg", "quality": 75, "fromSurface": true, "captureBeyondViewport": true, "clip": map[string]int{"x": 0, "y": 0, "width": 1280, "height": 1280, "scale": 1}})
	call(902, 0, "Runtime.evaluate", map[string]any{"expression": "document.getElementById('noise-fixture').remove()"})
	if len(sh.Text) <= 1<<20 {
		log.Fatalf("large screenshot missing: %d bytes, success=%d", len(sh.Text), sh.B)
	}
	fmt.Printf("PASS: received %d-byte screenshot response\n", len(sh.Text))
	if sh.B == 0 || !strings.Contains(sh.Text, "/9j/") {
		log.Fatal("CEF did not return a JPEG screenshot")
	}
	tree := call(9, 0, "Page.getFrameTree", nil)
	var frames struct {
		FrameTree struct{ Frame struct{ ID string } }
	}
	if tree.B == 0 || json.Unmarshal([]byte(tree.Text), &frames) != nil || frames.FrameTree.Frame.ID == "" {
		log.Fatal("CEF did not return its main frame")
	}
	created := call(10, 0, "Page.createIsolatedWorld", map[string]any{
		"frameId": frames.FrameTree.Frame.ID, "worldName": "Hearth Browser",
	})
	var world struct{ ExecutionContextID int }
	if created.B == 0 || json.Unmarshal([]byte(created.Text), &world) != nil || world.ExecutionContextID == 0 {
		log.Fatal("CEF did not create an isolated browser world")
	}
	call(11, 0, "Runtime.evaluate", map[string]any{
		"expression": browser.AutomationBootstrap, "contextId": world.ExecutionContextID,
	})
	snapshot := call(12, 0, "Runtime.evaluate", map[string]any{
		"expression": "hearthBrowser.snapshot({full:false})", "contextId": world.ExecutionContextID, "returnByValue": true,
	})
	if snapshot.B == 0 || !strings.Contains(snapshot.Text, `"role":"text"`) {
		log.Fatalf("the Browser snapshot did not expose the fixture input: %s", snapshot.Text)
	}
	// A mark belongs to the selected page object, and must survive screenshot
	// composition without changing the underlying form or exposing the editor.
	options, _ := json.Marshal(map[string]any{"css": browser.AnnotationStyles, "theme": map[string]string{"font-size": "14px", "surface": "white", "foreground": "black", "edge": "gray", "accent": "blue"}, "labels": map[string]string{"select": "Select", "comment": "Comment"}})
	ev := func(id int, expr string) browser.Event {
		res := call(id, 0, "Runtime.evaluate", map[string]any{"contextId": world.ExecutionContextID, "expression": expr, "awaitPromise": true, "returnByValue": true})
		if res.B == 0 || strings.Contains(res.Text, `"exceptionDetails"`) {
			log.Fatalf("annotation operation %d failed: %s", id, res.Text)
		}
		return res
	}
	// Keep a test handle to the closed overlay inside this isolated world.
	ev(16, `const attach = Element.prototype.attachShadow;
Element.prototype.attachShadow = function(init) { const root = attach.call(this, init); globalThis.testEditorRoot = root; return root };
document.querySelector("input").style.setProperty("margin-left","3px","important"); true`)
	ev(17, browser.AnnotationDrawing+"\n"+browser.AnnotationEditor+"\nglobalThis.hearthAnnotation=openAnnotation("+string(options)+");true")
	if exp := call(18, 0, "Runtime.evaluate", map[string]any{"expression": "typeof hearthAnnotation"}); !strings.Contains(exp.Text, "undefined") {
		log.Fatal("page can access annotation editor")
	}
	// A drag that ends over a form field must not create a target for the next comment.
	call(110, 0, "Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": 36, "y": 32, "button": "left", "clickCount": 1})
	call(111, 0, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": 80, "y": 70, "buttons": 1})
	call(112, 0, "Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": 80, "y": 70, "button": "left"})
	if result := ev(113, "hearthAnnotation.read().targets.length===0"); !strings.Contains(result.Text, `"value":true`) {
		log.Fatal("a drag created an unintended annotation target")
	}
	call(19, 0, "Hearth.click", map[string]any{"x": 80, "y": 70})
	call(20, 0, "Input.insertText", map[string]any{"text": "修改输入框"})
	read := ev(21, "hearthAnnotation.read()")
	var selection struct {
		Result struct {
			Value struct {
				Comment string
				Targets []struct{ Role, Tag, Type string }
			}
		}
	}
	if json.Unmarshal([]byte(read.Text), &selection) != nil || selection.Result.Value.Comment != "修改输入框" || len(selection.Result.Value.Targets) != 1 || selection.Result.Value.Targets[0].Tag != "input" || selection.Result.Value.Targets[0].Type != "text" || strings.Contains(read.Text, `"text":"Hearth"`) {
		log.Fatalf("annotation missed its target or comment: %s", read.Text)
	}
	ev(22, "hearthAnnotation.prepare()")
	capture := call(23, 0, "Page.captureScreenshot", map[string]any{"format": "jpeg", "quality": 70})
	var photo struct{ Data string }
	if json.Unmarshal([]byte(capture.Text), &photo) != nil || photo.Data == "" {
		log.Fatal("annotation capture unavailable")
	}
	ev(24, "hearthAnnotation.appendImage('"+photo.Data+"');hearthAnnotation.finish()")
	if read := ev(118, "hearthAnnotation.read().hasImage === false"); !strings.Contains(read.Text, `"value":true`) {
		log.Fatal("opening a drawing surface added an image before a visual mark existed")
	}
	call(25, 0, "Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": 310, "y": 180, "button": "left", "clickCount": 1})
	call(26, 0, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": 400, "y": 210, "buttons": 1})
	call(27, 0, "Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": 400, "y": 210, "button": "left"})
	if read := ev(119, "hearthAnnotation.read().hasImage === true"); !strings.Contains(read.Text, `"value":true`) {
		log.Fatal("the drawn mark did not retain its image")
	}
	ev(28, "hearthAnnotation.encode()")
	if chunk := ev(29, "hearthAnnotation.chunk(0).slice(0,4)"); !strings.Contains(chunk.Text, "/9j/") {
		log.Fatal("marked image was not exported")
	}
	ev(30, "hearthAnnotation.close()")
	ev(90, "globalThis.hearthAnnotation=openAnnotation("+string(options)+");true")
	call(91, 0, "Hearth.click", map[string]any{"x": 80, "y": 70})
	openInspector := func(id int) {
		result := ev(id, `(()=>{const r=testEditorRoot.querySelector(".inspector-toggle").getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2}})()`)
		var pos struct {
			Result struct{ Value map[string]float64 }
		}
		if err := json.Unmarshal([]byte(result.Text), &pos); err != nil {
			log.Fatal(err)
		}
		call(id+1, 0, "Hearth.click", map[string]any{"x": pos.Result.Value["x"], "y": pos.Result.Value["y"]})
	}
	openInspector(92)
	preview := ev(94, `(() => {
const field = testEditorRoot.querySelector("#property-margin");
field.value = "11px"; field.oninput();
return document.querySelector("input").style.marginLeft === "11px" && hearthAnnotation.read().changes.some(v=>v.property==="margin" && v.after==="11px");
})()`)
	if !strings.Contains(preview.Text, `"value":true`) {
		log.Fatal("style preview diverged from its annotation")
	}
	// Canceling a color preview restores that property without discarding earlier edits.
	ev(180, `document.querySelector("input").style.color = "rgba(48, 66, 84, 0.4)"; true`)
	clickSwatch := func(id, clickID int, property string) {
		swatch := ev(id, fmt.Sprintf(`(() => {
const r = testEditorRoot.querySelector(".property:has(#property-" + %s + ") .color-swatch").getBoundingClientRect();
return {x:r.x+r.width/2,y:r.y+r.height/2};
})()`, strconv.Quote(property)))
		var position struct {
			Result struct{ Value map[string]float64 }
		}
		if err := json.Unmarshal([]byte(swatch.Text), &position); err != nil {
			log.Fatal(err)
		}
		call(clickID, 0, "Hearth.click", map[string]any{"x": position.Result.Value["x"], "y": position.Result.Value["y"]})
	}
	clickSwatch(181, 96, "color")
	if colorPreview := ev(183, `(() => {
const red = testEditorRoot.querySelector(".annotation-color-picker:popover-open .picker-fields input");
red.value = "120"; red.dispatchEvent(new Event("input"));
return document.querySelector("input").style.color === "rgba(120, 66, 84, 0.4)"
  && hearthAnnotation.read().changes.some(v => v.property === "color");
})()`); !strings.Contains(colorPreview.Text, `"value":true`) {
		log.Fatalf("color preview failed to preserve alpha: %s", colorPreview.Text)
	}
	call(184, 0, "Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": "Escape", "code": "Escape", "windowsVirtualKeyCode": 27})
	call(185, 0, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": "Escape", "code": "Escape", "windowsVirtualKeyCode": 27})
	if colorCanceled := ev(186, `document.querySelector("input").style.color === "rgba(48, 66, 84, 0.4)"
  && document.querySelector("input").style.marginLeft === "11px"
  && hearthAnnotation.read().targets.length === 1
  && !hearthAnnotation.read().changes.some(v => v.property === "color")`); !strings.Contains(colorCanceled.Text, `"value":true`) {
		log.Fatalf("canceling the color picker lost its original color or another edit: %s", colorCanceled.Text)
	}
	fmt.Println("PASS: the annotation color picker preserved alpha and canceled only its preview")
	// A transparent background must be colorable, and deliberate transparency
	// must affect only the selected color and survive later channel edits.
	ev(190, `document.querySelector("input").style.backgroundColor = "transparent"; true`)
	clickSwatch(191, 97, "background-color")
	if preview := ev(193, `(() => {
const picker = testEditorRoot.querySelector(".annotation-color-picker:popover-open");
const red = picker.querySelector(".picker-fields input");
const alpha = picker.querySelector(".picker-alpha");
const target = document.querySelector("input");
const edit = (field, value) => {
  field.value = value;
  field.dispatchEvent(new Event("input"));
};
if (alpha.value !== "0") return false;
edit(red, "255");
if (target.style.backgroundColor !== "rgb(255, 0, 0)" || alpha.value !== "100") return false;
edit(alpha, "25");
if (target.style.backgroundColor !== "rgba(255, 0, 0, 0.25)") return false;
edit(alpha, "0");
edit(red, "120");
return target.style.backgroundColor === "rgba(120, 0, 0, 0)"
  && target.style.opacity === ""
  && hearthAnnotation.read().changes.some(v => v.property === "background-color");
})()`); !strings.Contains(preview.Text, `"value":true`) {
		log.Fatalf("a transparent background could not be painted or did not retain explicit color alpha: %s", preview.Text)
	}
	fmt.Println("PASS: the annotation color picker painted a transparent background and kept explicit color alpha")
	ev(95, "hearthAnnotation.close()")
	reverted := ev(188, `document.querySelector("input").style.marginLeft==="3px" && document.querySelector("input").style.getPropertyPriority("margin-left")==="important" && document.querySelector("input").style.marginTop===""`)
	if !strings.Contains(reverted.Text, `"value":true`) {
		log.Fatal("closing the editor changed previously authored inline styles")
	}
	fmt.Println("PASS: closing the annotation restored authored inline styles and priorities")
	// A repeated label in a nested document must retain its frame and shadow
	// path, and editing its text must never discard child elements.
	ev(194, `(async () => {
const frame=document.createElement("iframe");frame.id="annotation-frame";
frame.style.cssText="position:fixed;left:12px;top:12px;width:210px;height:80px;border:0;z-index:100";
const loaded=new Promise(r=>frame.onload=r);frame.srcdoc='<body style="margin:0"><div id="card"></div></body>';document.body.append(frame);await loaded;
const root=frame.contentDocument.getElementById("card").attachShadow({mode:"open"});
root.innerHTML='<button style="width:130px;height:44px" aria-label="Save item"><span style="pointer-events:none">Save</span></button>';
return true;
})()`)
	ev(98, "globalThis.hearthAnnotation=openAnnotation("+string(options)+");true")
	call(99, 0, "Hearth.click", map[string]any{"x": 32, "y": 32})
	openInspector(100)
	nested := ev(102, `(()=>{const t=hearthAnnotation.read().targets[0];return t.name==="Save item" && t.path.length===2 && t.path[0].includes("frame") && t.path[1].includes("shadow") && testEditorRoot.querySelector("#property-color") && !testEditorRoot.querySelector("#property-text")})()`)
	if !strings.Contains(nested.Text, `"value":true`) {
		log.Fatal("nested control lost its identity or allowed a destructive text replacement")
	}
	// Canceling an unconfirmed target restores the page and leaves the picker available.
	ev(114, `const opacity = testEditorRoot.querySelector("#property-opacity"); opacity.focus(); opacity.value = "0.5"; opacity.oninput(); true`)
	call(115, 0, "Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": "Escape", "code": "Escape", "windowsVirtualKeyCode": 27})
	call(116, 0, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": "Escape", "code": "Escape", "windowsVirtualKeyCode": 27})
	canceled := ev(117, `hearthAnnotation.read().targets.length===0 && document.querySelector("iframe").contentDocument.getElementById("card").shadowRoot.querySelector("button").style.opacity===""`)
	if !strings.Contains(canceled.Text, `"value":true`) {
		log.Fatal("canceling the target retained a selection or a temporary page change")
	}
	ev(103, `hearthAnnotation.close();document.getElementById("annotation-frame").remove();true`)
	fmt.Println("PASS: the selected nested control retained its frame, shadow path and child elements")
	fmt.Println("PASS: isolated annotation selected a form field, kept its comment and exported the marked viewport")
	verifyLanguage := func(id int, language string) {
		result := call(id, 0, "Runtime.evaluate", map[string]any{
			"expression":   "(async () => ({header: await (await fetch('/language', {cache: 'no-store'})).text(), language: navigator.language, value: document.querySelector('input').value}))()",
			"awaitPromise": true, "returnByValue": true,
		})
		var decoded struct {
			Result struct {
				Value struct{ Header, Language, Value string }
			}
		}
		err := json.Unmarshal([]byte(result.Text), &decoded)
		got := decoded.Result.Value
		if result.B == 0 || err != nil || got.Language != language || !strings.HasPrefix(got.Header, language) || got.Value != "keep this draft" {
			log.Fatalf("browser language or form state mismatch for %s: %s", language, result.Text)
		}
	}
	call(13, 0, "Runtime.evaluate", map[string]any{"expression": "document.querySelector('input').value = 'keep this draft'"})
	verifyLanguage(14, "ja")
	mygo.RunOnMain(func() {
		engine.(browser.LanguageUpdater).SetLanguage(browser.LanguageFor("zh-HK"))
	})
	verifyLanguage(15, "zh-HK")
	call(16, 0, "Runtime.evaluate", map[string]any{"expression": "document.querySelector('input').value = ''"})
	fmt.Println("PASS: live browser language changed without losing form state")

	if os.Getenv("HEARTH_CEF_VERIFY_X11_INPUT") == "1" {
		verifyInput(typed)
		result := call(17, 3, "Input.insertText", map[string]any{"text": " Agent"})
		value := call(18, 0, "Runtime.evaluate", map[string]any{"expression": "document.querySelector('input').value", "returnByValue": true})
		if result.B == 0 || value.B == 0 || !strings.Contains(value.Text, "Hearth Agent") {
			log.Fatalf("Agent could not operate after manual input: %s %s", result.Text, value.Text)
		}
		fmt.Println("PASS: the Agent continued typing after manual page input")
	}
	fmt.Println("PASS: CEF automation, snapshot, input, screenshot and stale operation handling")
}

func verifyKeyboardPopup(page *browser.Page, events <-chan browser.Event) {
	mygo.RunOnMain(func() { page.Send(browser.AutomationEpoch, "", 3) })
	call := func(id, epoch int, method string, params map[string]any) browser.Event {
		return browserAutomationRequest(page, events, id, epoch, method, params)
	}
	call(910, 0, "Runtime.evaluate", map[string]any{"expression": `(() => {
		const link = document.createElement("a");
		link.href = "/popup-fixture";
		link.target = "_blank";
		link.textContent = "Popup fixture";
		link.onclick = () => { document.body.dataset.popupKey = "activated"; };
		document.body.append(link);
		link.focus();
	})()`})
	if pressed := call(911, 3, "Hearth.press", map[string]any{"key": "Enter", "code": "Enter", "windowsVirtualKeyCode": 13, "text": "\r"}); pressed.B == 0 {
		log.Fatal("CEF did not dispatch Enter to the focused link")
	}
	result := call(912, 0, "Runtime.evaluate", map[string]any{"expression": "document.body.dataset.popupKey", "returnByValue": true})
	if result.B == 0 || !strings.Contains(result.Text, "activated") {
		log.Fatal("automated Enter did not activate the popup fixture link")
	}
	fmt.Println("PASS: automated Enter activated a link without opening the system browser")
}
