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
	err := browserPoll(wait, func() bool {
		var matched bool
		world, err := d.browserAgentWorld(wait, lease)
		if err != nil {
			return false
		}
		if ref != 0 {
			if _, err := d.browserAgentRef(wait, lease, condition.Ref); err != nil {
				return condition.Condition == "element_gone"
			}
		}
		params := map[string]any{"condition": condition.Condition, "ref": ref, "text": condition.Text}
		return d.browserEvaluate(wait, lease, world, 0, "condition", params, &matched) == nil && matched
	})
	if err != nil {
		return errors.New("Timed out waiting for browser condition")
	}
	return nil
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
	case "browser_type", "browser_fill", "browser_press":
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
		if !dispatched && !errors.Is(err, errBrowserOutcomeUnknown) {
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
	err = d.pageCDP(ctx, epoch, "Hearth.click", map[string]any{"x": point.X, "y": point.Y}, nil, func() (*browserPage, error) {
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

func browserAgentKeyParams(combination string) (map[string]any, error) {
	type keyInfo struct {
		code string
		vk   int
	}
	keys := map[string]keyInfo{
		"Enter": {"Enter", 13}, "Tab": {"Tab", 9}, "Escape": {"Escape", 27}, "Backspace": {"Backspace", 8},
		"Delete": {"Delete", 46}, "ArrowLeft": {"ArrowLeft", 37}, "ArrowUp": {"ArrowUp", 38},
		"ArrowRight": {"ArrowRight", 39}, "ArrowDown": {"ArrowDown", 40}, "Home": {"Home", 36}, "End": {"End", 35},
		"PageUp": {"PageUp", 33}, "PageDown": {"PageDown", 34}, "Space": {"Space", 32},
	}
	parts := strings.Split(combination, "+")
	modifiers := 0
	for _, part := range parts[:len(parts)-1] {
		bit := map[string]int{"Alt": 1, "Control": 2, "Meta": 4, "Shift": 8}[part]
		if bit == 0 || modifiers&bit != 0 {
			return nil, errors.New("Unknown or repeated browser key modifier")
		}
		modifiers |= bit
	}
	key := parts[len(parts)-1]
	info, present := keys[key]
	text := ""
	switch {
	case key == "Space":
		key, text = " ", " "
	case key == "Enter":
		text = "\r"
	case !present && utf8.RuneCountInString(key) == 1:
		text = key
		r, _ := utf8.DecodeRuneInString(key)
		if upper := unicode.ToUpper(r); upper >= 'A' && upper <= 'Z' {
			info = keyInfo{"Key" + string(upper), int(upper)}
		} else if r >= '0' && r <= '9' {
			info = keyInfo{"Digit" + key, int(r)}
		}
	case !present:
		return nil, errors.New("Unknown browser key")
	}
	if modifiers&7 != 0 {
		text = ""
	}
	return map[string]any{"key": key, "code": info.code, "windowsVirtualKeyCode": info.vk, "modifiers": modifiers, "text": text}, nil
}
