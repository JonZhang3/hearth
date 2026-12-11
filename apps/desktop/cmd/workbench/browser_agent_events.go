package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

type browserAgentDialogState struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type browserAgentDiagnostic struct {
	Kind    string `json:"kind"`
	Level   string `json:"level,omitempty"`
	Message string `json:"message,omitempty"`
	URL     string `json:"url,omitempty"`
	Status  int    `json:"status,omitempty"`
}

type browserAgentDownload struct {
	Complete bool   `json:"complete"`
	Path     string `json:"path"`
	Bytes    int64  `json:"bytes,string"`
}

type browserAgentEvents struct {
	enabled                  bool
	dialog                   *browserAgentDialogState
	dialogWaiters            map[int]chan struct{}
	download                 *browserAgentDownload
	downloadTask             *downloadTask
	requests                 map[string]string
	diagnostics              []browserAgentDiagnostic
	queued, applied, dropped uint64
}

type browserAgentEvent struct {
	Method string
	Params json.RawMessage
}

func (s *browserAgentEvents) receiveControl(raw string) {
	var event browserAgentEvent
	if json.Unmarshal([]byte(raw), &event) != nil {
		return
	}
	switch event.Method {
	case "Page.javascriptDialogOpening":
		var dialog browserAgentDialogState
		if json.Unmarshal(event.Params, &dialog) == nil {
			dialog.Message = truncateBrowserText(dialog.Message, 2048)
			s.dialog = &dialog
			for id, waiter := range s.dialogWaiters {
				close(waiter)
				delete(s.dialogWaiters, id)
			}
		}
	case "Page.javascriptDialogClosed":
		s.dialog = nil
	}
}

func (s *browserAgentEvents) watchDialog(id int, waiter chan struct{}) {
	if s.dialogWaiters == nil {
		s.dialogWaiters = make(map[int]chan struct{})
	}
	s.dialogWaiters[id] = waiter
}

type browserAgentDiagnosticEnvelope struct {
	lease *browserAgentLease
	raw   string
}

type browserAgentDiagnosticQueue struct {
	pending []browserAgentDiagnosticEnvelope
	bytes   int
	running bool
}

func (d *desktop) receiveBrowserAgentEvent(lease *browserAgentLease, raw string) {
	// The bridge emits a fixed envelope. Keep the low-frequency control
	// replies ordered with input replies and decode diagnostics off-thread.
	if strings.HasPrefix(raw, `{"method":"Page.javascriptDialog`) {
		lease.events.receiveControl(raw)
		return
	}
	queue := &d.browser.diagnostics
	if len(queue.pending) >= 256 || queue.bytes+len(raw) > 2<<20 {
		lease.events.dropped++
		return
	}
	queue.pending = append(queue.pending, browserAgentDiagnosticEnvelope{lease: lease, raw: raw})
	queue.bytes += len(raw)
	lease.events.queued++
	d.flushBrowserAgentDiagnostics()
}

func (d *desktop) flushBrowserAgentDiagnostics() {
	queue := &d.browser.diagnostics
	if queue.running || len(queue.pending) == 0 {
		return
	}
	batch := queue.pending
	queue.pending, queue.bytes, queue.running = nil, 0, true
	go func() {
		events := make([]browserAgentDiagnosticUpdate, len(batch))
		for i, item := range batch {
			events[i] = decodeBrowserAgentDiagnostic(item.raw)
			batch[i].raw = ""
		}
		mygo.RunOnMain(func() {
			for i, item := range batch {
				if d.browser.agents[item.lease.id] == item.lease {
					item.lease.events.applyDiagnostic(events[i])
					item.lease.events.applied++
				}
			}
			queue.running = false
			d.flushBrowserAgentDiagnostics()
		})
	}()
}

type browserAgentDiagnosticUpdate struct {
	method     string
	requestID  string
	diagnostic browserAgentDiagnostic
}

func decodeBrowserAgentDiagnostic(raw string) browserAgentDiagnosticUpdate {
	var event browserAgentEvent
	if json.Unmarshal([]byte(raw), &event) != nil {
		return browserAgentDiagnosticUpdate{}
	}
	update := browserAgentDiagnosticUpdate{method: event.Method}
	switch event.Method {
	case "Runtime.consoleAPICalled":
		var data struct {
			Type string
			Args []struct {
				Value       json.RawMessage
				Description string
			}
		}
		if json.Unmarshal(event.Params, &data) == nil {
			var parts []string
			for _, arg := range data.Args {
				var value string
				if len(arg.Value) == 0 {
					value = arg.Description
				} else if json.Unmarshal(arg.Value, &value) != nil {
					value = string(arg.Value)
				}
				parts = append(parts, truncateBrowserText(value, 512))
				if len(parts) == 8 {
					break
				}
			}
			update.diagnostic = browserAgentDiagnostic{Kind: "console", Level: data.Type, Message: truncateBrowserText(strings.Join(parts, " "), 512)}
		}
	case "Runtime.exceptionThrown":
		var data struct {
			ExceptionDetails struct {
				Text, URL string
				Exception struct{ Description string }
			}
		}
		if json.Unmarshal(event.Params, &data) == nil {
			exception := data.ExceptionDetails
			message := exception.Exception.Description
			if message == "" {
				message = exception.Text
			}
			update.diagnostic = browserAgentDiagnostic{Kind: "page_error", Message: truncateBrowserText(message, 512), URL: browserDiagnosticURL(exception.URL)}
		}
	case "Network.requestWillBeSent", "Network.loadingFailed", "Network.loadingFinished", "Network.responseReceived":
		var data struct {
			RequestID string
			ErrorText string
			Canceled  bool
			Request   struct{ URL string }
			Response  struct {
				URL    string
				Status int
			}
		}
		if json.Unmarshal(event.Params, &data) != nil || data.RequestID == "" {
			return browserAgentDiagnosticUpdate{}
		}
		update.requestID = data.RequestID
		switch event.Method {
		case "Network.requestWillBeSent":
			update.diagnostic.URL = browserDiagnosticURL(data.Request.URL)
		case "Network.responseReceived":
			if data.Response.Status >= 400 {
				update.diagnostic = browserAgentDiagnostic{Kind: "failed_request", URL: browserDiagnosticURL(data.Response.URL), Status: data.Response.Status}
			}
		case "Network.loadingFailed":
			if !data.Canceled {
				update.diagnostic = browserAgentDiagnostic{Kind: "failed_request", Message: truncateBrowserText(data.ErrorText, 512)}
			}
		}
	}
	return update
}

func (s *browserAgentEvents) applyDiagnostic(update browserAgentDiagnosticUpdate) {
	event := update.diagnostic
	switch update.method {
	case "Network.requestWillBeSent":
		if s.requests == nil || len(s.requests) >= 512 {
			s.requests = make(map[string]string)
		}
		s.requests[update.requestID] = event.URL
	case "Network.loadingFailed":
		event.URL = s.requests[update.requestID]
		delete(s.requests, update.requestID)
	case "Network.loadingFinished":
		delete(s.requests, update.requestID)
	}
	if event.Kind != "" {
		s.add(event)
	}
}

func browserDiagnosticURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	u.User, u.RawQuery, u.Fragment, u.RawFragment, u.ForceQuery = nil, "", "", "", false
	return truncateBrowserText(u.String(), 1024)
}

func (s *browserAgentEvents) add(event browserAgentDiagnostic) {
	const limit = 40
	if len(s.diagnostics) == limit {
		copy(s.diagnostics, s.diagnostics[1:])
		s.diagnostics = s.diagnostics[:limit-1]
	}
	s.diagnostics = append(s.diagnostics, event)
}

func (d *desktop) enableBrowserAgentEvents(ctx context.Context, lease *browserAgentLease, navigating bool) error {
	enabled, err := browserOnMain(ctx, func() (bool, error) { return lease.events.enabled, nil })
	if err != nil || enabled {
		return err
	}
	if err := browserPollAgent(ctx, func() (bool, error) {
		var tree struct {
			FrameTree struct{ Frame struct{ ID, URL string } }
		}
		if err := d.browserCDP(ctx, lease, 0, "Page.getFrameTree", nil, &tree); err != nil {
			return false, err
		}
		frame := tree.FrameTree.Frame
		return frame.ID != "" && (navigating || frame.URL != "" && frame.URL != blankBrowserPage), nil
	}); err != nil {
		return err
	}
	for _, method := range []string{"Page.enable", "Runtime.enable", "Network.enable"} {
		if err := d.browserCDP(ctx, lease, 0, method, nil, nil); err != nil {
			return err
		}
	}
	_, err = browserOnMain(ctx, func() (bool, error) {
		lease.events.enabled = true
		if page := d.browser.pages[lease.key]; page != nil && d.browser.agents[lease.id] == lease {
			page.device.ready = true
			d.syncBrowserDevice(page)
		}
		return true, nil
	})
	return err
}

func (d *desktop) browserAgentDialog(ctx context.Context, lease *browserAgentLease, epoch int, tool string, args browserAgentArguments) (c.BrowserAgentResult, error) {
	dialog, err := browserOnMain(ctx, func() (*browserAgentDialogState, error) { return lease.events.dialog, nil })
	if err != nil {
		return c.BrowserAgentResult{}, err
	}
	if tool == "browser_dialog" {
		return browserJSONResult(map[string]any{"tab_id": lease.key.tab, "dialog": dialog}), nil
	}
	if dialog == nil {
		return c.BrowserAgentResult{}, errors.New("No JavaScript dialog is open")
	}
	if tool == "browser_fill_dialog" && dialog.Type != "prompt" {
		return c.BrowserAgentResult{}, errors.New("Only a prompt accepts text")
	}
	params := map[string]any{"accept": tool != "browser_cancel_dialog"}
	if tool == "browser_fill_dialog" {
		params["promptText"] = args.Text
	}
	if err := d.browserCDPDuringDialog(ctx, lease, epoch, "Page.handleJavaScriptDialog", params); err != nil {
		return c.BrowserAgentResult{}, err
	}
	return browserJSONResult(map[string]any{"tab_id": lease.key.tab, "dispatched": true}), nil
}

func (d *desktop) browserAgentInspect(ctx context.Context, lease *browserAgentLease, args browserAgentArguments) (c.BrowserAgentResult, error) {
	switch args.Action {
	case "", "read":
		var layout struct {
			CSSLayoutViewport struct{ ClientWidth, ClientHeight int }
		}
		if err := d.browserCDP(ctx, lease, 0, "Page.getLayoutMetrics", nil, &layout); err != nil {
			return c.BrowserAgentResult{}, err
		}
		queued, err := browserOnMain(ctx, func() (uint64, error) { return lease.events.queued, nil })
		if err != nil {
			return c.BrowserAgentResult{}, err
		}
		if err := browserPoll(ctx, func() bool {
			ready, _ := browserOnMain(ctx, func() (bool, error) {
				return lease.events.applied >= queued || d.browser.agents[lease.id] != lease, nil
			})
			return ready
		}); err != nil {
			return c.BrowserAgentResult{}, err
		}
		return browserOnMain(ctx, func() (c.BrowserAgentResult, error) {
			page := d.browser.pages[lease.key]
			if d.browser.agents[lease.id] != lease || page == nil {
				return c.BrowserAgentResult{}, errBrowserPageUnavailable
			}
			return browserJSONResult(map[string]any{
				"tab_id": lease.key.tab, "diagnostics": append([]browserAgentDiagnostic{}, lease.events.diagnostics...),
				"diagnostics_dropped": lease.events.dropped,
				"viewport":            page.tab.Viewport, "layout_width": layout.CSSLayoutViewport.ClientWidth,
				"layout_height": layout.CSSLayoutViewport.ClientHeight, "zoom": page.tab.Zoom,
			}), nil
		})
	case "set_viewport", "reset_viewport":
		if args.Action == "set_viewport" && (!validBrowserDeviceSize(args.Width) || !validBrowserDeviceSize(args.Height)) {
			return c.BrowserAgentResult{}, errors.New("Invalid browser viewport dimensions")
		}
		desired, err := browserOnMain(ctx, func() (c.BrowserViewport, error) {
			page := d.browser.pages[lease.key]
			if d.browser.agents[lease.id] != lease || page == nil {
				return c.BrowserViewport{}, errBrowserPageUnavailable
			}
			v := page.tab.Viewport
			if args.Action == "set_viewport" {
				v.Mode, v.Width, v.Height, v.PresetID = browserDeviceMode, args.Width, args.Height, ""
			} else {
				v.Mode = "fill"
			}
			d.setBrowserViewport(page, v, true)
			d.syncBrowserDevice(page)
			return v, nil
		})
		if err != nil {
			return c.BrowserAgentResult{}, err
		}
		// Device alignment is shared with the UI and is applied when CEF acknowledges it.
		err = browserPollAgent(ctx, func() (bool, error) {
			return browserOnMain(ctx, func() (bool, error) {
				page := d.browser.pages[lease.key]
				if page == nil || d.browser.agents[lease.id] != lease || page.page == nil {
					return false, errBrowserPageUnavailable
				}
				if page.tab.Viewport != desired {
					return false, nil
				}
				metrics := b.ViewportMetrics{}
				if desired.Mode == browserDeviceMode {
					metrics.Width, metrics.Height = desired.Width, desired.Height
				}
				return page.device.call == 0 && page.device.applied.Width == metrics.Width && page.device.applied.Height == metrics.Height, nil
			})
		})
		return browserJSONResult(map[string]any{"tab_id": lease.key.tab, "viewport": desired}), err
	default:
		return c.BrowserAgentResult{}, errors.New("Unknown browser inspection action")
	}
}
