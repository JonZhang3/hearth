package main

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
)

type browserAgentWait struct {
	Condition string `json:"condition"`
	Text      string `json:"text"`
	Ref       string `json:"ref"`
	TimeoutMS int    `json:"timeout_ms"`
}

func (d *desktop) waitForBrowserAgentCondition(ctx context.Context, lease *browserAgentLease, condition browserAgentWait) error {
	timeout := condition.TimeoutMS
	if timeout == 0 {
		timeout = 8000
	}
	if timeout < 1 || timeout > 20000 || len(condition.Text) > 2048 {
		return errors.New("Invalid browser wait condition or timeout")
	}
	var ref int
	switch condition.Condition {
	case "url", "text_appears", "text_disappears":
		if condition.Text == "" || condition.Ref != "" {
			return errors.New("This browser wait condition requires text")
		}
	case "element_visible", "element_gone":
		if condition.Condition == "element_visible" {
			if _, err := d.browserAgentWorld(ctx, lease); err != nil {
				return err
			}
		}
		var err error
		ref, err = d.browserAgentRef(ctx, lease, condition.Ref)
		if err != nil {
			return err
		}
	default:
		return errors.New("Unknown browser wait condition")
	}
	wait, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
	defer cancel()
	err := browserPollAgent(wait, func() (bool, error) {
		var matched bool
		world, err := d.browserAgentWorld(wait, lease)
		if err != nil {
			return false, err
		}
		if ref != 0 {
			if _, err := d.browserAgentRef(wait, lease, condition.Ref); err != nil {
				return condition.Condition == "element_gone", nil
			}
		}
		params := map[string]any{"condition": condition.Condition, "ref": ref, "text": condition.Text}
		err = d.browserEvaluate(wait, lease, world, 0, "condition", params, &matched)
		return matched, err
	})
	if err != nil && !browserAgentStopsPolling(err) {
		return errors.New("Timed out waiting for browser condition")
	}
	return err
}

// browserAgentStopsPolling reports errors that waiting cannot resolve: a
// JavaScript dialog blocks the page, or the page is gone.
func browserAgentStopsPolling(err error) bool {
	return browserDialogBlocks(err) || errors.Is(err, errBrowserPageUnavailable)
}

// browserDialogBlocks reports a JavaScript dialog holding the page.
func browserDialogBlocks(err error) bool {
	return errors.Is(err, errBrowserDialogOpen) || errors.Is(err, errBrowserActionDialogOpened)
}

func (d *desktop) browserAgentInteract(ctx context.Context, lease *browserAgentLease, world, epoch int, tool string, args browserAgentArguments, ref int) (bool, error) {
	var done bool
	evaluate := func(action string, params map[string]any) error {
		params["action"], params["ref"] = action, ref
		return d.browserEvaluate(ctx, lease, world, epoch, "interact", params, &done)
	}
	feedback := func(point *b.PointerPoint, label browserPointerAction, run func() error) (bool, error) {
		pointer, err := d.moveBrowserAgentPointer(ctx, lease, epoch, point, label)
		if err == nil && (pointer.sequence != 0 || point == nil) {
			shown, showErr := d.showBrowserAgentPointer(ctx, lease, epoch, pointer, point, label, pointerAct)
			if showErr == nil {
				pointer = shown
			}
			err = showErr
		}
		if err == nil {
			err = run()
		}
		if err != nil && !errors.Is(err, errBrowserActionDialogOpened) {
			d.cancelBrowserAgentPointer(lease, pointer)
		}
		return err == nil, err
	}

	switch tool {
	case "browser_click":
		return d.browserAgentClickRef(ctx, lease, world, epoch, ref, nil)
	case "browser_scroll", "browser_select":
		if tool == "browser_scroll" && (args.DeltaX == 0 && args.DeltaY == 0 || args.DeltaX > 10000 || args.DeltaX < -10000 ||
			args.DeltaY > 10000 || args.DeltaY < -10000) {
			return false, errors.New("Specify a signed scroll delta within 10000 pixels")
		}
		// Feedback must not scroll the page into view or impose a new
		// hit-testing requirement on an existing DOM action.
		var point *b.PointerPoint
		var rect browserAgentRect
		if ref != 0 && d.browserEvaluate(ctx, lease, world, epoch, "target", map[string]any{"ref": ref}, &rect) == nil {
			point = rect.center()
		}
		if tool == "browser_select" {
			return feedback(point, i18n.Translator.BrowserPointerSelecting, func() error {
				return evaluate("select", map[string]any{"value": args.Value})
			})
		}
		return feedback(point, i18n.Translator.BrowserPointerScrolling, func() error {
			return evaluate("scroll", map[string]any{"x": args.DeltaX, "y": args.DeltaY})
		})
	case "browser_hover":
		point, err := d.browserAgentPosition(ctx, lease, world, epoch, ref, false)
		if err != nil {
			return false, err
		}
		return feedback(point, i18n.Translator.BrowserPointerHovering, func() error {
			return d.browserCDP(ctx, lease, epoch, "Input.dispatchMouseEvent",
				map[string]any{"type": "mouseMoved", "x": point.X, "y": point.Y}, nil)
		})
	case "browser_press":
		if ref == 0 {
			return feedback(nil, i18n.Translator.BrowserPointerPressing, func() error {
				return d.browserAgentKey(ctx, lease, epoch, args.Key)
			})
		}
		fallthrough
	case "browser_type", "browser_fill":
		editable := tool != "browser_press"
		point, err := d.browserAgentPosition(ctx, lease, world, epoch, ref, editable)
		if err != nil {
			return false, err
		}
		label := i18n.Translator.BrowserPointerTyping
		if !editable {
			label = i18n.Translator.BrowserPointerPressing
		}
		return feedback(point, label, func() error {
			if tool == "browser_fill" {
				var set bool
				if err := d.browserEvaluate(ctx, lease, world, epoch, "fillPicker", map[string]any{"ref": ref, "text": args.Text}, &set); err != nil || set {
					return err
				}
			}
			focusErr := d.browserEvaluate(ctx, lease, world, epoch, "focusInput", map[string]any{"ref": ref, "replace": tool == "browser_fill"}, &done)
			if focusErr != nil || !done {
				return errors.New("The target does not have page input focus")
			}
			if tool == "browser_type" || tool == "browser_fill" && args.Text != "" {
				return d.browserCDP(ctx, lease, epoch, "Input.insertText", map[string]any{"text": args.Text}, nil)
			}
			key := args.Key
			if tool == "browser_fill" {
				key = "Backspace"
			}
			return d.browserAgentKey(ctx, lease, epoch, key)
		})
	case "browser_check", "browser_uncheck":
		checked := tool == "browser_check"
		params := map[string]any{"checked": checked}
		if err := evaluate("check", params); err != nil || done {
			return false, err
		}
		dispatched, err := d.browserAgentClickRef(ctx, lease, world, epoch, ref, &checked)
		if err != nil || !dispatched {
			return false, err
		}
		if err := evaluate("check", params); err != nil || !done {
			return false, errors.New("The control did not reach the requested checked state")
		}
		return true, nil
	default:
		return false, errors.New("Unknown browser action")
	}
}

func (d *desktop) moveBrowserAgentPointer(ctx context.Context, lease *browserAgentLease, epoch int, point *b.PointerPoint, label browserPointerAction) (browserAgentPointer, error) {
	if point == nil {
		return browserAgentPointer{}, nil
	}
	pointer, err := d.showBrowserAgentPointer(ctx, lease, epoch, browserAgentPointer{}, point, label, pointerMove)
	if err == nil && pointer.travel {
		err = waitBrowserPointer(ctx, b.PointerTravel)
	}
	return pointer, err
}

func (d *desktop) browserAgentClickRef(ctx context.Context, lease *browserAgentLease, world, epoch, ref int, checked *bool) (dispatched bool, err error) {
	point, err := d.browserAgentPosition(ctx, lease, world, epoch, ref, false)
	if err != nil {
		return false, err
	}
	label := i18n.Translator.BrowserPointerClicking
	pointer, err := d.moveBrowserAgentPointer(ctx, lease, epoch, point, label)
	defer func() {
		if !dispatched && !errors.Is(err, errBrowserOutcomeUnknown) && !errors.Is(err, errBrowserActionDialogOpened) {
			d.cancelBrowserAgentPointer(lease, pointer)
		}
	}()
	if err != nil {
		return false, err
	}
	// The window fixture can change the page at this boundary without relying
	// on the optional pointer animation to delay input.
	if before := d.browser.beforeAgentClickRecheck; before != nil {
		if err := before(ctx, lease); err != nil {
			return false, err
		}
	}
	if pointer.sequence != 0 || checked != nil {
		var target browserAgentRect
		params := map[string]any{"ref": ref, "action": true, "recheck": true}
		if checked != nil {
			params["checked"] = *checked
		}
		if err := d.browserEvaluate(ctx, lease, world, epoch, "target", params, &target); err != nil {
			return false, err
		}
		if target.AlreadyChecked {
			return false, nil
		}
		latest := target.center()
		// Never redirect a click if the page moves during pointer feedback.
		if math.Hypot(latest.X-point.X, latest.Y-point.Y) > 6 {
			return false, errBrowserPointerTargetMoved
		}
		point = latest
	}
	err = d.agentPageCDP(ctx, lease, false, epoch, "Hearth.click", map[string]any{"x": point.X, "y": point.Y}, nil, func() (*browserPage, error) {
		page, err := d.browserAgentPage(lease, epoch)
		if err == nil && pointer.sequence != 0 && page.pointerSequence == pointer.sequence && page.visible && d.browserActive(lease.key) {
			d.sendBrowserAgentPointer(page, pointer, point, label, pointerClick)
		}
		return page, err
	})
	return err == nil, err
}

func (d *desktop) browserAgentKey(ctx context.Context, lease *browserAgentLease, epoch int, combination string) error {
	params, err := browserAgentKeyParams(combination)
	if err != nil {
		return err
	}
	return d.browserCDP(ctx, lease, epoch, "Hearth.press", params, nil)
}

// browserNamedKeys maps each named key, which is also its DOM code, to its
// Windows virtual-key code.
var browserNamedKeys = map[string]int{
	"Enter": 13, "Tab": 9, "Escape": 27, "Backspace": 8, "Delete": 46, "ArrowLeft": 37, "ArrowUp": 38,
	"ArrowRight": 39, "ArrowDown": 40, "Home": 36, "End": 35, "PageUp": 33, "PageDown": 34, "Space": 32,
}

var browserKeyModifiers = map[string]int{"Alt": 1, "Control": 2, "Meta": 4, "Shift": 8}

func browserAgentKeyParams(combination string) (map[string]any, error) {
	if combination == "" {
		return nil, errors.New("Unknown browser key")
	}
	// The final key may itself be "+", as in "Control++".
	key, prefix := combination, ""
	if split := strings.LastIndex(combination[:len(combination)-1], "+"); split >= 0 {
		key, prefix = combination[split+1:], combination[:split]
	}
	modifiers := 0
	if prefix != "" {
		for _, part := range strings.Split(prefix, "+") {
			bit := browserKeyModifiers[part]
			if bit == 0 || modifiers&bit != 0 {
				return nil, errors.New("Unknown or repeated browser key modifier")
			}
			modifiers |= bit
		}
	}
	vk, present := browserNamedKeys[key]
	code := ""
	if present {
		code = key
	}
	text := ""
	switch {
	case key == "Space":
		key, text = " ", " "
	case key == "Enter":
		text = "\r"
	case !present && utf8.RuneCountInString(key) == 1:
		r, _ := utf8.DecodeRuneInString(key)
		if modifiers&8 != 0 {
			// Shift selects the uppercase character a physical keyboard types.
			r = unicode.ToUpper(r)
			key = string(r)
		}
		text = key
		if upper := unicode.ToUpper(r); upper >= 'A' && upper <= 'Z' {
			code, vk = "Key"+string(upper), int(upper)
		} else if r >= '0' && r <= '9' {
			code, vk = "Digit"+key, int(r)
		}
	case !present:
		return nil, errors.New("Unknown browser key")
	}
	if modifiers&7 != 0 {
		text = ""
	}
	return map[string]any{"key": key, "code": code, "windowsVirtualKeyCode": vk, "modifiers": modifiers, "text": text}, nil
}
