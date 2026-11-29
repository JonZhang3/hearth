//go:build hearth_cef_smoke

// Package main exercises the packaged CEF runtime in a real MyGo window.
// Build beside the packaged executable so it uses the same helper lookup.
package main

import (
	"bytes"
	"fmt"
	"image/png"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/browser"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func main() {
	if os.Getenv("HEARTH_RUN_WINDOW_TESTS") != "1" {
		log.Fatal("set HEARTH_RUN_WINDOW_TESTS=1 to open the CEF smoke window")
	}
	root, err := os.MkdirTemp("", "hearth-cef-smoke-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(root)
	root, err = browser.PrepareDataRoot(root)
	if err != nil {
		log.Fatal(err)
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/private" {
			fmt.Fprint(w, `<script>document.title=localStorage.getItem("hearth-cef")?"leaked":"isolated"</script>`)
			return
		}
		fmt.Fprint(w, `<!doctype html><body style="background:#238a58">Hearth verification needle<input style="position:absolute;left:20px;top:40px;width:200px;height:90px" oninput="if(this.value==='Hearth')document.title='Hearth CEF typed'"><script>localStorage.setItem("hearth-cef","default");function size(){if(innerWidth>100&&innerHeight>100)document.title="Hearth CEF rendered"};onresize=size;size()</script>`)
	}))
	defer site.Close()
	var engine browser.Engine
	var page *browser.Page
	typed := make(chan struct{}, 1)
	found, passed := false, false
	timer := time.AfterFunc(90*time.Second, func() { log.Fatal("timed out waiting for page layout, find result or guest shutdown") })
	defer timer.Stop()
	mygo.App.WhenReady(func() {
		w := mygo.NewWindow(mygo.WindowOptions{Title: "Hearth CEF verification", Width: 640, Height: 480, Content: n.View(func(ctx *n.Context) {
			if page != nil {
				page.View(ctx).Fill()
			}
		})})
		engine, err = browser.Start(root)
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
						if runtime.GOOS != "darwin" {
							verifyPixels(w)
						}
						if os.Getenv("HEARTH_CEF_VERIFY_X11_INPUT") == "1" {
							verifyInput(typed)
						}
						mygo.RunOnMain(func() {
							regular := page
							regular.Send(browser.Visible, "", 0)
							page, err = engine.Open(w, "private-smoke", site.URL+"/private", func(ev browser.Event) {
								if ev.Kind == browser.Title {
									fmt.Printf("Private title: %s\n", ev.Text)
								}
								switch ev.Kind {
								case browser.LoadError, browser.Crash:
									log.Fatalf("private CEF guest failed: %+v", ev)
								case browser.Title:
									if ev.Text == "leaked" {
										log.Fatal("private page read default profile storage")
									}
									if ev.Text != "isolated" || passed {
										return
									}
									passed = true
									go mygo.RunOnMain(func() {
										page.Close()
										regular.Close()
										page = nil
										engine.ReleasePrivateProfile("private-smoke")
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
	fmt.Println("PASS: embedded page sized, JavaScript executed, text found, private storage isolated, guests drained")
}

// On the off-screen-rendered platforms, read the final composited MyGo image.
// Chromium may deliver the title and find result before its first paint.
func verifyPixels(w *mygo.Window) {
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := w.CapturePage(); err == nil {
			if img, err := png.Decode(bytes.NewReader(data)); err == nil {
				r, g, b, _ := img.At(img.Bounds().Dx()/2, img.Bounds().Dy()/2).RGBA()
				if r>>8 == 0x23 && g>>8 == 0x8a && b>>8 == 0x58 {
					return
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	log.Fatal("CEF page background missing from the MyGo window")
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
