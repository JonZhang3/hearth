package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"

	"strings"
	"time"

	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type browserAnnotationSession struct {
	toolbar                  annotationToolbar
	appearance               annotationAppearance
	captureID                string
	keepDrawing              bool
	pinGeneration            uint64
	pinSync                  bool
	parent, canvas           *browserAnnotationSession
	guest                    *browserPage
	showCanvas, navigated    bool
	canvasReady              bool
	presented                chan struct{}
	capturedTab              c.BrowserTab
	edit                     *annotationEditRequest
	photo                    string
	imported                 *c.ChatAttachment
	digest                   [32]byte
	retry                    *c.ChatSendInput
	key                      browserKey
	view                     string                   // ViewIdentity of the view it was opened in, whose Chat receives it
	pending                  *pendingAnnotationAction // An action taken as the page hid, run when it shows.
	world                    int
	ctx                      context.Context
	cancel                   context.CancelFunc
	busy                     bool
	number                   int
	id, commandID, messageID string
}

func (s *browserAnnotationSession) next() {
	s.photo, s.imported, s.retry, s.edit = "", nil, nil, nil
	s.id, s.commandID, s.messageID = uuid.NewString(), uuid.NewString(), uuid.NewString()
}

// annotationAttached reports whether the annotation is still the page's own
// and the page is open. Hiding the page, by another Tab or another view, only
// suspends an attached annotation: its selections, drawing and work in flight
// stay until it is closed, sent, or its page navigates, closes or is
// presented in another view.
func (d *desktop) annotationAttached(p *browserPage, s *browserAnnotationSession) bool {
	return p.annotation == s && p.page != nil
}

// annotationVisible reports whether the annotation is attached and on screen
// in the view it was opened in. New annotation work starts only then.
func (d *desktop) annotationVisible(p *browserPage, s *browserAnnotationSession) bool {
	view := d.presentedWorktreeSession()
	return d.annotationAttached(p, s) && view != nil && view.ViewIdentity() == s.view && d.browserActive(s.key)
}

func (d *desktop) closeAnnotation(p *browserPage) {
	s := p.annotation
	if s == nil {
		return
	}
	p.annotation = nil
	s.cancel()
	d.releaseAnnotationCanvas(s)
	if !s.navigated && s.world != 0 && p.page != nil {
		d.browser.agentCall++
		msg, _ := json.Marshal(map[string]any{"id": d.browser.agentCall, "method": "Runtime.evaluate", "params": map[string]any{"contextId": s.world, "expression": "globalThis.hearthAnnotation?.close()"}})
		p.page.Send(b.AutomationCommand, string(msg), 0)
	}
}

func (d *desktop) syncAnnotationPins(p *browserPage) {
	s := p.annotation
	if s == nil || s.world == 0 || s.busy || s.pinSync {
		return
	}
	v := d.annotationOwner(s, false)
	if v == nil {
		return
	}
	draft := v.draft.ViewSnapshot()
	if draft.DocumentGeneration == s.pinGeneration {
		return
	}
	s.pinGeneration = draft.DocumentGeneration
	s.pinSync = true
	items := v.presentedDraft().strip.Contexts
	order := []string{}
	for _, v := range items {
		if v.BrowserAnnotation != nil {
			order = append(order, v.ID)
		}
	}
	raw, _ := json.Marshal(order)
	canvas, live := s.canvas, !s.navigated
	go func() {
		ctx, cancel := context.WithTimeout(s.ctx, 3*time.Second)
		defer cancel()
		expr := "hearthAnnotation.syncPins(" + string(raw) + ")"
		if live {
			_ = d.annotationEval(ctx, s, expr, nil)
		}
		if canvas != nil {
			_ = d.annotationEval(ctx, canvas, expr, nil)
		}
		mygo.RunOnMain(func() {
			s.pinSync = false
			if p.annotation == s {
				d.window.Invalidate()
			}
		})
	}()
}

func (d *desktop) annotationButton(ctx *n.Context, p *browserPage) {
	label := d.tr.BrowserPickElement()
	button := d.theme.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonToggle, Selected: p.annotation != nil, Size: "icon-sm", Disabled: p.page == nil, Children: func() {
		n.Icon(ctx, icons.Get("CursorMagicSelection04Icon", false)).Size(16, 16)
	}})
	if d.browserHeaderTooltip(ctx, button, label).Clicked() {
		d.toggleAnnotation(p)
	}
}

func (d *desktop) annotationConfig() []byte {
	tr := d.tr
	labels := map[string]string{"options": tr.CommonMoreActions(), "close": tr.CommonClose(), "move": tr.AnnotationMoveToolbar(), "objects": tr.AnnotationEditDrawing(), "keep": tr.AnnotationContinueDrawing(), "reselect": tr.AnnotationReselect(), "draft": tr.AnnotationDraft(), "draw": tr.AnnotationDraw(), "comment": tr.AnnotationComment(), "cancel": tr.CommonCancel(), "adjust": tr.AnnotationAdjust(), "original": tr.AnnotationOriginal(), "region": tr.AnnotationRegion(), "select": tr.AnnotationSelect(), "pen": tr.AnnotationPen(), "line": tr.AnnotationLine(), "arrow": tr.AnnotationArrow(), "rect": tr.AnnotationRect(), "ellipse": tr.AnnotationEllipse(), "step": tr.AnnotationStep(), "text": tr.AnnotationText(), "shape": tr.AnnotationShape(), "color": tr.AnnotationColor(), "width": tr.AnnotationWidth(), "undo": tr.AnnotationUndo(), "redo": tr.AnnotationRedo(), "remove": tr.AnnotationRemove(), "typography": tr.AnnotationTypography(), "spacing": tr.AnnotationSpacing(), "size": tr.AnnotationSize(), "layout": tr.AnnotationLayout(), "border": tr.AnnotationBorder()}
	for _, key := range []string{"well", "hueSlider", "red", "green", "blue", "hue", "saturation", "lightness", "hex", "format"} {
		labels["picker-"+key] = tr.ColorPickerLabel(key)
	}
	labels["picker-opacity"] = tr.AnnotationStyleOpacity()
	styles := map[string]string{
		"color":            tr.AnnotationStyleColor(),
		"background-color": tr.AnnotationStyleBackgroundColor(),
		"opacity":          tr.AnnotationStyleOpacity(),
		"font-family":      tr.AnnotationStyleFontFamily(),
		"font-size":        tr.AnnotationStyleFontSize(),
		"font-weight":      tr.AnnotationStyleFontWeight(),
		"line-height":      tr.AnnotationStyleLineHeight(),
		"text-align":       tr.AnnotationStyleTextAlign(),
		"padding":          tr.AnnotationStylePadding(),
		"margin":           tr.AnnotationStyleMargin(),
		"gap":              tr.AnnotationStyleGap(),
		"width":            tr.AnnotationStyleWidth(),
		"height":           tr.AnnotationStyleHeight(),
		"max-width":        tr.AnnotationStyleMaxWidth(),
		"display":          tr.AnnotationStyleDisplay(),
		"align-items":      tr.AnnotationStyleAlignItems(),
		"justify-content":  tr.AnnotationStyleJustifyContent(),
		"flex-direction":   tr.AnnotationStyleFlexDirection(),
		"border-width":     tr.AnnotationStyleBorderWidth(),
		"border-style":     tr.AnnotationStyleBorderStyle(),
		"border-color":     tr.AnnotationStyleBorderColor(),
		"border-radius":    tr.AnnotationStyleBorderRadius(),
	}
	glyphs := map[string]string{"options": icons.Markup("FilterHorizontalIcon"), "confirm": icons.Markup("Tick02Icon"), "color-format": icons.Markup("ArrowUpDownIcon")}
	raw, _ := json.Marshal(map[string]any{"icons": glyphs, "css": b.AnnotationStyles + "\n" + u.WebButtonStyles, "labels": labels, "properties": styles, "theme": d.annotationTheme()})
	return raw
}

func (d *desktop) annotationTheme() map[string]string {
	t := d.theme
	theme := map[string]string{
		"font-size":         fmt.Sprintf("%gpx", t.UIFontSize),
		"radius":            fmt.Sprintf("%gpx", u.RadiusLG),
		"radius-surface":    fmt.Sprintf("%gpx", u.RadiusXL),
		"radius-property":   fmt.Sprintf("%gpx", u.RadiusMD),
		"travel":            "4px",
		"motion":            fmt.Sprintf("%dms", t.Tokens.Duration("motion-fast").Milliseconds()),
		"shadow-floating":   t.Tokens.Value("shadow-floating"),
		"popup-trigger-gap": fmt.Sprintf("%gpx", u.PopupTriggerGap),
	}
	theme["panel-motion"] = t.Tokens.Value("motion-base")
	theme["panel-easing"] = t.Tokens.Value("easing-standard")
	theme["outline-motion"] = "260ms"
	if mygo.Theme.Preferences().ReduceMotion {
		theme["panel-motion"] = "0ms"
		theme["outline-motion"] = "0ms"
		theme["travel"], theme["motion"] = "0px", "0ms"
	}
	for _, token := range []string{"primary", "primary-foreground", "primary-emphasis", "primary-press", "ring"} {
		v := t.Tokens.Color(token)
		theme[token] = fmt.Sprintf("#%02x%02x%02x%02x", v.R, v.G, v.B, v.A)
	}
	for css, token := range map[string]string{"field": "well", "on-accent": "primary-foreground", "error": "destructive", "muted": "muted-foreground", "surface": "popover", "foreground": "popover-foreground", "accent": "primary", "edge": "edge", "selected": "toggle-selected"} {
		v := t.Tokens.Color(token)
		theme[css] = fmt.Sprintf("#%02x%02x%02x%02x", v.R, v.G, v.B, v.A)
	}
	if t.Tokens.Dark {
		theme["scheme"] = "dark"
	} else {
		theme["scheme"] = "light"
	}
	return theme
}

type annotationAppearance struct {
	theme         *u.Theme
	size          float32
	reducedMotion bool
}

// Update mounted editors in place so a theme switch preserves focus and pending edits.
func (d *desktop) syncAnnotationAppearance(p *browserPage) {
	s := p.annotation
	if s == nil || s.busy {
		return
	}
	key := annotationAppearance{d.theme, d.theme.UIFontSize, mygo.Theme.Preferences().ReduceMotion}
	for _, editor := range []*browserAnnotationSession{s, s.canvas} {
		if editor == nil || editor.world == 0 || editor.appearance == key {
			continue
		}
		guest := p.page
		if editor.guest != nil {
			guest = editor.guest.page
		} else if s.navigated {
			continue
		}
		if guest == nil {
			continue
		}
		raw, _ := json.Marshal(d.annotationTheme())
		d.browser.agentCall++
		msg, _ := json.Marshal(map[string]any{"id": d.browser.agentCall, "method": "Runtime.evaluate", "params": map[string]any{"contextId": editor.world, "expression": "globalThis.hearthAnnotation?.applyTheme(" + string(raw) + ")"}})
		guest.Send(b.AutomationCommand, string(msg), 0)
		editor.appearance = key
	}
}

func (d *desktop) toggleAnnotation(p *browserPage) {
	if p.annotation != nil {
		d.closeAnnotation(p)
		d.window.Invalidate()
		return
	}
	d.openAnnotation(p, nil)
}

func (d *desktop) openAnnotation(p *browserPage, edit *annotationEditRequest) {
	v := d.presentedWorktreeSession()
	key := browserKey{p.tab.WorktreeID, p.tab.ID}
	if v == nil || p.page == nil || !d.browserActive(key) {
		return
	}
	if _, terminal := v.TerminalViewTab(); terminal {
		d.toasts.Show(u.ToastWarning, d.tr.AnnotationOwner(), u.ToastOptions{})
		return
	}
	p.closeFind()
	p.clearBrowserPointer()
	ctx, cancel := context.WithCancel(context.Background())
	s := &browserAnnotationSession{key: key, view: v.ViewIdentity(), ctx: ctx, cancel: cancel}
	s.next()
	s.toolbar = annotationToolbar{tool: "select", shape: "rect", shapes: u.ContextMenuState{Above: true, FitContent: true, MinWidth: 108}, color: "#ec7051", width: 4}
	s.toolbar.widths = u.ContextMenuState{Above: true, FitContent: true, MinWidth: 124}
	if edit != nil {
		s.id = edit.item.ID
		s.edit = edit
		if edit.item.BrowserAnnotation.ImageID != "" {
			s.toolbar.tool = "pen"
		}
	}
	p.annotation = s
	d.annotationOwner(s, true)
	config := d.annotationConfig()
	d.runAnnotation(p, func(ctx context.Context) error {
		err := d.initAnnotationWorld(ctx, s, config)
		if err == nil && edit != nil {
			a := edit.item.BrowserAnnotation
			if a.ImageID != "" {
				err = d.restoreAnnotationDrawing(ctx, s, edit)
			} else {
				meta, _ := json.Marshal(a)
				err = d.annotationEval(ctx, s, "hearthAnnotation.restoreSelection("+string(meta)+")", nil)
			}
		}
		if err == nil {
			go d.watchAnnotation(p, s)
		}
		return err
	})
}

func (d *desktop) initAnnotationWorld(ctx context.Context, s *browserAnnotationSession, config []byte) error {
	var tree struct {
		FrameTree struct{ Frame struct{ ID string } }
	}
	if err := d.annotationCDP(ctx, s, "Page.getFrameTree", nil, &tree); err != nil {
		return err
	}
	var world struct{ ExecutionContextID int }
	if err := d.annotationCDP(ctx, s, "Page.createIsolatedWorld", map[string]any{"frameId": tree.FrameTree.Frame.ID, "worldName": "Hearth Annotation " + s.id}, &world); err != nil {
		return err
	}
	if world.ExecutionContextID == 0 {
		return errors.New("annotation world unavailable")
	}
	_, err := browserOnMain(ctx, func() (bool, error) { s.world = world.ExecutionContextID; return true, nil })
	if err != nil {
		return err
	}
	return d.annotationEval(ctx, s, b.AnnotationDrawing+"\n"+b.AnnotationEditor+"\nglobalThis.hearthAnnotation=openAnnotation("+string(config)+");true", nil)
}

func (d *desktop) watchAnnotation(p *browserPage, s *browserAnnotationSession) {
	for s.ctx.Err() == nil {
		var action string
		if d.annotationEval(s.ctx, s, "hearthAnnotation.wait()", &action) != nil {
			return
		}
		_, err := browserOnMain(s.ctx, func() (bool, error) {
			owner := s
			if s.parent != nil {
				owner = s.parent
			}
			if !d.annotationAttached(p, owner) {
				return false, context.Canceled
			}
			if !d.annotationVisible(p, owner) {
				// The page hid as the person acted; act once it shows again.
				owner.pending = &pendingAnnotationAction{from: s, action: action}
				return true, nil
			}
			d.annotationAction(p, owner, s, action)
			return true, nil
		})
		if err != nil {
			return
		}
	}
}

type pendingAnnotationAction struct {
	from   *browserAnnotationSession
	action string
}

// runPendingAnnotation takes an action held while the page was hidden.
func (d *desktop) runPendingAnnotation(p *browserPage) {
	s := p.annotation
	if s == nil || s.pending == nil || !d.annotationVisible(p, s) {
		return
	}
	pending := s.pending
	s.pending = nil
	if pending.from == s || pending.from == s.canvas {
		d.annotationAction(p, s, pending.from, pending.action)
	}
}

// annotationAction runs an action taken in the editor of s, the annotation
// or its drawing canvas, while owner's page shows that editor.
func (d *desktop) annotationAction(p *browserPage, owner, s *browserAnnotationSession, action string) {
	visible := owner
	if owner.showCanvas {
		visible = owner.canvas
	}
	if action == "close" && s == visible {
		d.closeAnnotation(p)
		d.window.Invalidate()
	} else if !owner.busy && s == visible {
		switch action {
		case "keep":
			if owner.canvas != nil {
				owner.keepDrawing = true
				d.submitAnnotation(p, false)
			}
		case "draft":
			owner.keepDrawing = false
			d.submitAnnotation(p, false)
		}
	}
}

func (d *desktop) annotationOwner(s *browserAnnotationSession, load bool) *chatView {
	v := d.presentedWorktreeSession()
	if v == nil || v.ViewIdentity() != s.view || v.WorktreeID != s.key.worktree {
		return nil
	}
	return d.worktreeViewChat(v, load)
}

// annotationReceives reports whether view, the Chat a submission began for,
// still receives the annotation: the Chat its view presents while that view
// is on screen, and while it is not, the same Chat as long as it can take it.
func (d *desktop) annotationReceives(s *browserAnnotationSession, view *chatView) bool {
	if v := d.presentedWorktreeSession(); v != nil && v.ViewIdentity() == s.view {
		return d.annotationOwner(s, false) == view
	}
	// A Chat archived or deleted meanwhile has released its view.
	thread := view.snapshot
	return thread != nil && view.draft != nil && d.chat.views[thread.Thread.ID] == view &&
		thread.Thread.WorktreeID == s.key.worktree && thread.Thread.ArchivedAt == nil
}

// worktreeViewChat is the Chat a Worktree view presents: its own, or the
// one its blank view's new-chat page will start. With load it starts
// loading what is missing and reports nil until it is ready.
func (d *desktop) worktreeViewChat(v *c.WorktreeSession, load bool) *chatView {
	thread := v.ViewID
	if v.IsBlankView() {
		l := d.chat.landing[v.WorktreeID]
		if l == nil && load {
			if d.chat.landing == nil {
				d.chat.landing = map[string]*chatLanding{}
			}
			l = &chatLanding{}
			d.chat.landing[v.WorktreeID] = l
		}
		if l == nil {
			return nil
		}
		if !l.ready() {
			if load && !l.loading {
				d.loadChatLanding(v.WorktreeID, l)
			}
			return nil
		}
		thread = l.tab.ThreadID
	}
	view := d.chat.views[thread]
	if view == nil && load {
		view = &chatView{worktreeID: v.WorktreeID}
		d.chat.views[thread] = view
	}
	if view != nil && view.snapshot == nil && load {
		d.loadChat(thread, view)
	}
	if view == nil || view.snapshot == nil || view.draft == nil || view.snapshot.Thread.WorktreeID != v.WorktreeID || view.snapshot.Thread.ArchivedAt != nil {
		return nil
	}
	return view
}

func (d *desktop) runAnnotation(p *browserPage, work func(context.Context) error) {
	s := p.annotation
	if s == nil || s.busy {
		return
	}
	s.busy = true
	d.window.Invalidate()
	d.runCloseWork(func() {
		ctx, cancel := context.WithTimeout(s.ctx, 40*time.Second)
		err := work(ctx)
		cancel()
		mygo.RunOnMain(func() {
			if p.annotation != s {
				return
			}
			s.busy = false
			if err != nil {
				shown := d.annotationVisible(p, s)
				label := d.tr.UserError(err, "browser.annotationSendFailed")
				if errors.Is(err, errAnnotationTarget) {
					label = d.tr.AnnotationInvalid()
				}
				if errors.Is(err, errAnnotationCapture) {
					label = d.tr.BrowserScreenshotFailed()
				}
				if errors.Is(err, errAnnotationImageLimit) {
					label = d.tr.ChatComposerImageLimit()
				}
				if errors.Is(err, errAnnotationModel) {
					label = d.tr.AnnotationImageUnsupported()
				}
				if s.world == 0 || s.navigated && !s.showCanvas || s.edit != nil && s.edit.item.BrowserAnnotation.ImageID != "" && s.canvas == nil {
					d.closeAnnotation(p)
				}
				// Work that needs the page on screen stops when it is hidden; that
				// is the person's choice, not a failure.
				if !errors.Is(err, context.Canceled) || shown {
					d.toasts.Show(u.ToastError, label, u.ToastOptions{})
				}
			}
			if p.annotation == s {
				if next := s.toolbar.queued; next != "" {
					s.toolbar.queued = ""
					d.chooseAnnotationTool(p, s, next)
				} else if !s.showCanvas {
					s.toolbar.tool = "select"
				} else {
					if s.toolbar.tool == "select" {
						s.toolbar.tool = "pen"
					}
					d.brushCommand(s, s.toolbar.tool)
				}
			}
			d.window.Invalidate()
		})
	})
}

var errAnnotationTarget = errors.New("annotation target unavailable")
var errAnnotationModel = errors.New("model cannot receive images")
var errAnnotationImageLimit = errors.New("annotation exceeds image limit")
var errAnnotationCapture = errors.New("annotation capture unavailable")

func (d *desktop) annotationCDP(ctx context.Context, s *browserAnnotationSession, method string, params, result any) error {
	return d.annotationCDPWhen(ctx, s, false, method, params, result)
}

// annotationCDPWhen sends a DevTools command to an attached annotation's
// page; shown also requires the page on screen, for a call that reads its
// rendered frame, which a hidden page does not keep current.
func (d *desktop) annotationCDPWhen(ctx context.Context, s *browserAnnotationSession, shown bool, method string, params, result any) error {
	if s.parent != nil {
		// A destroyed renderer cannot answer outstanding DevTools commands.
		request, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(s.ctx, cancel)
		defer func() { stop(); cancel() }()
		ctx = request
	}
	return d.pageCDP(ctx, 0, method, params, result, func() (*browserPage, error) {
		p := d.browser.pages[s.key]
		if s.parent != nil {
			if p == nil || !d.annotationAttached(p, s.parent) || s.parent.canvas != s || shown && !d.annotationVisible(p, s.parent) {
				return nil, context.Canceled
			}
			return s.guest, nil
		}
		if p == nil || !d.annotationAttached(p, s) || s.navigated || shown && !d.annotationVisible(p, s) {
			return nil, context.Canceled
		}
		return p, nil
	})
}

func (d *desktop) annotationEval(ctx context.Context, s *browserAnnotationSession, expr string, out any) error {
	var r struct {
		Result           struct{ Value json.RawMessage }
		ExceptionDetails json.RawMessage
	}
	if err := d.annotationCDP(ctx, s, "Runtime.evaluate", map[string]any{"contextId": s.world, "expression": expr, "returnByValue": true, "awaitPromise": true}, &r); err != nil {
		return err
	}
	if len(r.ExceptionDetails) > 0 {
		return errors.New("annotation editor is unavailable")
	}
	if out != nil {
		return json.Unmarshal(r.Result.Value, out)
	}
	return nil
}

func (d *desktop) annotationViewport(ctx context.Context, s *browserAnnotationSession) (string, error) {
	var shot struct{ Data string }
	// The control channel bounds individual replies. Retain viewport geometry
	// while progressively compressing high-detail pages to fit the channel.
	for _, quality := range []int{88, 65, 40, 22} {
		err := d.annotationCDPWhen(ctx, s, true, "Hearth.captureViewport", map[string]any{"format": "jpeg", "quality": quality, "captureBeyondViewport": false}, &shot)
		if err == nil && shot.Data != "" && len(shot.Data) <= base64.StdEncoding.EncodedLen(c.ChatImageAttachmentLimit) {
			return shot.Data, nil
		}
		if errors.Is(err, context.Canceled) {
			return "", err
		}
	}
	return "", errAnnotationCapture
}

func (d *desktop) captureAnnotation(ctx context.Context, s *browserAnnotationSession, tool string) (err error) {
	restoring := false
	defer func() {
		if err != nil && restoring {
			recoverCtx, cancel := context.WithTimeout(s.ctx, 2*time.Second)
			defer cancel()
			_ = d.annotationEval(recoverCtx, s, "hearthAnnotation.recover()", nil)
			err = errors.Join(errAnnotationCapture, err)
		}
	}()
	return d.createAnnotationCanvas(ctx, s, func(canvas *browserAnnotationSession) error {
		// Present the exact annotated frame before hiding anything for the clean capture.
		preview, err := d.annotationViewport(ctx, s)
		if err != nil {
			return err
		}
		if err = d.annotationUpload(ctx, canvas, "appendImage", preview); err != nil {
			return err
		}
		if err = d.annotationEval(ctx, canvas, "hearthAnnotation.showPreview()", nil); err != nil {
			return err
		}
		if err = d.presentAnnotationCanvas(ctx, canvas); err != nil {
			return err
		}
		var capture json.RawMessage
		restoring = true
		if err = d.annotationEval(ctx, s, "hearthAnnotation.prepareCapture()", &capture); err != nil {
			return err
		}
		photo, err := d.annotationViewport(ctx, s)
		if err != nil {
			return err
		}
		if err = d.annotationEval(ctx, s, "hearthAnnotation.captureComplete()", nil); err != nil {
			return err
		}
		canvas.photo = photo
		if err = d.annotationUpload(ctx, canvas, "appendImage", photo); err != nil {
			return err
		}
		return d.annotationEval(ctx, canvas, fmt.Sprintf("hearthAnnotation.openCapture(%s,%q)", capture, tool), nil)
	})
}

// Merge the live selection with the retained drawing before showing or submitting it.
func (d *desktop) syncAnnotationSelection(ctx context.Context, live, canvas *browserAnnotationSession, tool string) error {
	var record json.RawMessage
	if err := d.annotationEval(ctx, live, "hearthAnnotation.captureSelection()", &record); err != nil {
		return err
	}
	return d.annotationEval(ctx, canvas, fmt.Sprintf("hearthAnnotation.updateSelection(%s,%q)", record, tool), nil)
}

type annotationRead struct {
	Comment                      string
	Targets                      []c.BrowserAnnotationTarget
	Changes                      []c.BrowserAnnotationChange
	Hints                        []annotationSourceHint
	Sources                      []c.BrowserAnnotationSource
	Notes                        []string
	HasImage, NeedsImage, Marked bool
	Width, Height                int
}

// Drafts retain the page location without credentials, query parameters or fragments.
func annotationPageURL(raw string) string {
	address, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	address.User = nil
	address.ForceQuery = false
	address.RawQuery = ""
	address.Fragment = ""
	return address.String()
}

func (r *annotationRead) entry(id string, p c.BrowserTab, fallback string) c.ChatFileContext {
	label := fallback
	if len(r.Targets) > 0 {
		t := r.Targets[0]
		label = strings.TrimSpace(t.Role + " " + t.Name)
		if label == "" {
			label = fallback
		}
	}
	a := &c.ChatBrowserAnnotation{Changes: r.Changes, Sources: r.Sources, Version: 2, DrawingLabels: r.Notes, Comment: r.Comment, TargetLabel: label, SourceTabID: p.ID, PageTitle: truncateBrowserText(p.Title, 512)}
	a.PageURL = annotationPageURL(p.URL)
	a.Viewport = &struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	}{r.Width, r.Height}
	a.Selection, _ = json.Marshal(r.Targets)
	var lines []string
	for i, t := range r.Targets {
		line := fmt.Sprintf("Target %d: %s", i+1, strings.Join(append(append([]string{}, t.Path...), t.Selector), " > "))
		if t.Kind == "region" || r.HasImage {
			line += fmt.Sprintf(" [%d,%d %dx%d]", t.Bounds.X, t.Bounds.Y, t.Bounds.Width, t.Bounds.Height)
		}
		if t.Name != "" {
			line += " " + fmt.Sprintf("%q", t.Name)
		}
		if t.FrameURL != "" {
			line += fmt.Sprintf(" (frame %q)", truncateBrowserText(t.FrameURL, 512))
		}
		if t.Nearby != "" && t.Nearby != t.Name {
			line += fmt.Sprintf(" (section %q)", t.Nearby)
		}
		if t.Quote != "" {
			line += "; selected text " + fmt.Sprintf("%q", t.Quote)
		}
		lines = append(lines, line)
	}
	for _, v := range r.Changes {
		lines = append(lines, fmt.Sprintf("Preview on target %d: %s %q → %q", v.Target, v.Property, v.Before, v.After))
	}
	for _, src := range r.Sources {
		lines = append(lines, fmt.Sprintf("Worktree %s location for target %d: %s:%d", src.Kind, src.Target, src.Path, src.Line))
	}
	for _, note := range r.Notes {
		lines = append(lines, fmt.Sprintf("Drawing label: %q", note))
	}
	a.BaseText = strings.Join(lines, "\n")
	return c.ChatFileContext{ID: id, Kind: "browser", Label: label, Text: "Feedback: " + r.Comment + "\n" + a.BaseText, BrowserAnnotation: a}
}

func (d *desktop) annotationImage(ctx context.Context, s *browserAnnotationSession) ([]byte, error) {
	var size int
	if err := d.annotationEval(ctx, s, "hearthAnnotation.encode()", &size); err != nil {
		return nil, err
	}
	if size <= 0 || size > base64.StdEncoding.EncodedLen(c.ChatImageAttachmentLimit) {
		return nil, errAnnotationImageLimit
	}
	raw, err := d.annotationChunks(ctx, s, size)
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(raw)
}

func (d *desktop) annotationChunks(ctx context.Context, s *browserAnnotationSession, size int) (string, error) {
	var buf strings.Builder
	for buf.Len() < size {
		var chunk string
		if err := d.annotationEval(ctx, s, fmt.Sprintf("hearthAnnotation.chunk(%d)", buf.Len()), &chunk); err != nil {
			return "", err
		}
		if chunk == "" || len(chunk) > size-buf.Len() {
			return "", errAnnotationCapture
		}
		buf.WriteString(chunk)
	}
	return buf.String(), nil
}

func (d *desktop) submitAnnotation(p *browserPage, direct bool) {
	s := p.annotation
	view := d.annotationOwner(s, true)
	if s.busy || view == nil || view.sending || view.queueBusy || view.movingWorktree || direct && composerSubmitBlocked(view) {
		d.toasts.Show(u.ToastWarning, d.tr.ChatComposerDraftBusy(), u.ToastOptions{})
		return
	}
	tab, thread, fallback := p.tab, view.snapshot.Thread.ID, d.tr.BrowserPickElement()
	drawingLabel := d.tr.AnnotationDrawingLabel()
	root := ""
	if project := d.projectForWorktree(s.key.worktree); project != nil {
		for _, w := range project.Worktrees {
			if w.ID == s.key.worktree {
				root = w.Path
				break
			}
		}
	}
	id := s.id
	replacement := ""
	if s.edit != nil {
		replacement = s.edit.item.BrowserAnnotation.ImageID
	}
	keepDrawing := s.keepDrawing
	s.keepDrawing = false
	owner := view.draft
	editor := s
	if s.canvas != nil {
		editor = s.canvas
		tab = s.capturedTab
	}
	syncSelection := editor != s && !s.showCanvas
	configurationSaved := view.configuration.saved
	if direct {
		view.sending = true
	}
	d.runAnnotation(p, func(ctx context.Context) error {
		if direct {
			defer mygo.RunOnMain(func() {
				view.sending = false
				d.flushChatConfiguration(view)
				if view.snapshot != nil {
					d.acceptChat(view, view.snapshot)
				}
				d.window.Invalidate()
			})
		}
		if direct && configurationSaved != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case err := <-configurationSaved:
				if err != nil {
					return err
				}
			}
		}
		if !direct && s.retry != nil {
			return errors.New("previous send acknowledgement pending")
		}
		if direct && s.retry != nil {
			return d.sendSingleAnnotation(ctx, p, s, view, *s.retry)
		}
		if syncSelection {
			if err := d.syncAnnotationSelection(ctx, s, editor, ""); err != nil {
				return err
			}
		}
		var r annotationRead
		if err := d.annotationEval(ctx, editor, "hearthAnnotation.read()", &r); err != nil {
			return err
		}
		if len(r.Targets) == 0 && (!r.HasImage || !r.Marked && strings.TrimSpace(r.Comment) == "") {
			return errAnnotationTarget
		}
		if direct && (r.NeedsImage || r.HasImage) {
			_, err := browserOnMain(ctx, func() (bool, error) {
				if !d.annotationImagesSupported(view) {
					return false, errAnnotationModel
				}
				return true, nil
			})
			if err != nil {
				return err
			}
		}
		if !direct && replacement == "" && (r.HasImage || r.NeedsImage) {
			var attachments struct{ Images []c.ChatAttachment }
			_ = json.Unmarshal(owner.Snapshot().Document, &attachments)
			if len(attachments.Images) >= c.ChatDraftImageLimit {
				return errAnnotationImageLimit
			}
		}
		if r.NeedsImage {
			if err := d.captureAnnotation(ctx, s, "pen"); err != nil {
				return err
			}
			r.HasImage = true
			child, err := browserOnMain(ctx, func() (*browserAnnotationSession, error) {
				if p.annotation != s || s.canvas == nil {
					return nil, context.Canceled
				}
				return s.canvas, nil
			})
			if err != nil {
				return err
			}
			editor = child
		}
		r.Sources = d.annotationSources(ctx, s.key.worktree, root, r.Hints)
		if s.edit != nil && s.edit.item.BrowserAnnotation.ImageID != "" {
			previous := s.edit.item.BrowserAnnotation
			tab.ID, tab.URL, tab.Title = previous.SourceTabID, previous.PageURL, previous.PageTitle
			if len(r.Sources) == 0 {
				r.Sources = previous.Sources
			}
		}
		label := fallback
		if len(r.Targets) == 0 && r.HasImage {
			label = drawingLabel
		}
		item := r.entry(s.id, tab, label)
		var image *c.ChatAttachment
		if r.HasImage {
			data, err := d.annotationImage(ctx, editor)
			if err != nil {
				return err
			}
			hash := sha256.Sum256(data)
			if s.imported == nil || hash != s.digest {
				batch := c.ChatAttachmentBatch{ThreadID: thread, BatchID: uuid.NewString()}
				image = &c.ChatAttachment{}
				imported := d.client.Request(ctx, "chat.attachments.importLocal", c.ChatLocalAttachmentImport{ThreadID: thread, BatchID: batch.BatchID, Replacement: replacement, SeparateMessage: direct, Name: "annotation.jpg", Data: data}, image)
				batch.Commit = imported == nil && ctx.Err() == nil
				finished := d.client.Request(context.Background(), "chat.attachments.finishBatch", batch, nil)
				if err = errors.Join(imported, finished, ctx.Err()); err != nil {
					return err
				}
				s.imported, s.digest = image, hash
			}
			image = s.imported
			if err = d.saveAnnotationDrawing(ctx, editor, thread, id, image.ID); err != nil {
				return err
			}
			item.BrowserAnnotation.ImageID = image.ID
			item.BrowserAnnotation.CaptureID = editor.captureID
		}
		doc, err := browserOnMain(ctx, func() (json.RawMessage, error) {
			if !d.annotationAttached(p, s) || !d.annotationReceives(s, view) || !direct && view.sending {
				return nil, context.Canceled
			}
			var raw json.RawMessage
			text := ""
			if !direct {
				draft := view.draft.Snapshot()
				raw = draft.Document
				text = draft.Text
			}
			doc := core.ReadChatDocument(text, raw)
			prior := doc.Context(item.ID)
			if !direct && s.edit != nil && (prior == nil || !reflect.DeepEqual(prior.BrowserAnnotation, s.edit.item.BrowserAnnotation)) {
				return nil, errAnnotationTarget
			}
			if prior != nil && s.edit != nil {
				var items []c.ChatFileContext
				for _, v := range doc.Contexts {
					if v.ID == item.ID {
						v = item
					}
					items = append(items, v)
				}
				doc.Contexts = items
				// Replace this entry in the opaque field as well as its typed view.
				var refs []json.RawMessage
				_ = json.Unmarshal(doc.Fields["contexts"], &refs)
				for i, v := range refs {
					var key struct{ ID string }
					if json.Unmarshal(v, &key) == nil && key.ID == item.ID {
						refs[i], _ = json.Marshal(item)
					}
				}
				doc.Fields["contexts"], _ = json.Marshal(refs)
				var images []c.ChatAttachment
				_ = json.Unmarshal(doc.Fields["images"], &images)
				if image != nil {
					oldID := s.edit.item.BrowserAnnotation.ImageID
					shared := slices.ContainsFunc(doc.Contexts, func(v c.ChatFileContext) bool {
						return v.ID != item.ID && v.BrowserAnnotation != nil && v.BrowserAnnotation.ImageID == oldID
					})
					if oldID != "" && !shared {
						images = slices.DeleteFunc(images, func(v c.ChatAttachment) bool { return v.ID == oldID })
					}
					if !slices.ContainsFunc(images, func(v c.ChatAttachment) bool { return v.ID == image.ID }) {
						if len(images) >= c.ChatDraftImageLimit {
							return nil, errAnnotationImageLimit
						}
						images = append(images, *image)
					}
				}
				doc.Fields["images"], _ = json.Marshal(images)
			} else if prior == nil {
				if len(doc.Contexts) >= 100 {
					return nil, errAnnotationTarget
				}
				if image != nil {
					var images []c.ChatAttachment
					_ = json.Unmarshal(doc.Fields["images"], &images)
					if len(images) >= c.ChatDraftImageLimit {
						return nil, errAnnotationImageLimit
					}
					doc.Fields["images"], _ = json.Marshal(append(images, *image))
				}
				doc.Contexts = append(doc.Contexts, item)
			}
			raw = doc.Encode()
			if !direct {
				d.saveComposerDocument(view, text, raw)
			}
			return raw, nil
		})
		if err != nil {
			return err
		}
		if direct {
			input := c.ChatSendInput{CommandID: s.commandID, MessageID: s.messageID, ThreadID: thread, Document: doc, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Mode: c.ChatSendQueue}
			return d.sendSingleAnnotation(ctx, p, s, view, input)
		}
		if err = owner.Flush(ctx); err != nil {
			return err
		}
		retired, err := browserOnMain(ctx, func() (bool, error) {
			s.number = 0
			for _, v := range core.ReadChatDocument(view.input, view.draft.ViewSnapshot().Document).Contexts {
				if v.BrowserAnnotation != nil {
					s.number++
				}
				if v.ID == s.id {
					break
				}
			}
			keep := keepDrawing && s.canvas != nil && !s.navigated
			if !keep {
				d.releaseAnnotationCanvas(s)
			}

			s.next()
			if s.navigated {
				d.closeAnnotationIfCurrent(p, s)
				d.window.Invalidate()
				return true, nil
			}
			return false, nil
		})
		if err != nil {
			return err
		}
		if retired {
			return nil
		}
		if keepDrawing && editor != s {
			if err := d.annotationEval(ctx, editor, fmt.Sprintf("hearthAnnotation.continueDrawing(%d,%q)", s.number, id), nil); err != nil {
				return err
			}
		}
		return d.annotationEval(ctx, s, fmt.Sprintf("hearthAnnotation.accepted(%d,%q,%t)", s.number, id, len(r.Targets) > 0), nil)
	})
}

func (d *desktop) sendSingleAnnotation(ctx context.Context, p *browserPage, s *browserAnnotationSession, view *chatView, input c.ChatSendInput) error {
	s.retry = &input
	result, err := d.client.StartChatTurn(ctx, input)
	if err != nil {
		var failure *c.RuntimeError
		if errors.As(err, &failure) {
			s.retry = nil
		}
		return err
	}
	if result.Disposition == "rejected" {
		s.retry = nil
		return errors.New("annotation submission rejected")
	}
	mygo.RunOnMain(func() {
		if req := s.edit; req != nil && view.snapshot != nil && view.snapshot.Thread.ID == input.ThreadID {
			draft := view.draft.Snapshot()
			original := core.ReadChatDocument(draft.Text, draft.Document).Context(req.item.ID)
			if original != nil && reflect.DeepEqual(original.BrowserAnnotation, req.item.BrowserAnnotation) {
				if raw := withoutComposerAttachment(draft.Document, "contexts", req.item.ID); raw != nil {
					d.saveComposerDocument(view, draft.Text, raw)
					d.flushChat(view)
				}
			}
		}
		d.closeAnnotationIfCurrent(p, s)
		d.promoteChatLanding(input.ThreadID)
		d.window.Invalidate()
	})
	return nil
}

func (d *desktop) annotationImagesSupported(view *chatView) bool {
	_, model := selectedChatModel(d.chatCatalogEntries(view), chatConfigurationInput(view))
	return model == nil || model.SupportsImages == nil || *model.SupportsImages
}

func (d *desktop) closeAnnotationIfCurrent(p *browserPage, s *browserAnnotationSession) {
	if p.annotation == s {
		d.closeAnnotation(p)
	}
}
