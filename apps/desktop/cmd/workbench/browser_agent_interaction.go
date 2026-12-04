package main

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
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
	var err error
	evaluate := func(op string, params any) error {
		return d.browserEvaluate(ctx, lease, world, epoch, op, params, &done)
	}
	switch tool {
	case "browser_scroll":
		if args.DeltaX == 0 && args.DeltaY == 0 || args.DeltaX > 10000 || args.DeltaX < -10000 ||
			args.DeltaY > 10000 || args.DeltaY < -10000 {
			return false, errors.New("Specify a signed scroll delta within 10000 pixels")
		}
		err = evaluate("interact", map[string]any{"action": "scroll", "ref": ref, "x": args.DeltaX, "y": args.DeltaY})
	case "browser_select":
		err = evaluate("interact", map[string]any{"action": "select", "ref": ref, "value": args.Value})
	case "browser_fill", "browser_press":
		var rect struct{ X, Y, W, H float64 }
		if err := d.browserEvaluate(ctx, lease, world, epoch, "target", map[string]any{"ref": ref, "type": tool == "browser_fill", "action": true}, &rect); err != nil {
			return false, err
		}
		err = evaluate("focusInput", map[string]any{"ref": ref, "replace": tool == "browser_fill"})
		if err != nil || !done {
			return false, errors.New("The target does not have page input focus")
		}
		if tool == "browser_fill" && args.Text != "" {
			err = d.browserCDP(ctx, lease, epoch, "Input.insertText", map[string]any{"text": args.Text}, nil)
		} else {
			key := args.Key
			if tool == "browser_fill" {
				key = "Backspace"
			}
			err = d.browserAgentKey(ctx, lease, epoch, key)
		}
	case "browser_check", "browser_uncheck":
		params := map[string]any{"action": "check", "ref": ref, "checked": tool == "browser_check"}
		if err := evaluate("interact", params); err != nil || done {
			return false, err
		}
		if err := d.browserAgentClickRef(ctx, lease, world, epoch, ref); err != nil {
			return false, err
		}
		if err := evaluate("interact", params); err != nil || !done {
			return false, errors.New("The control did not reach the requested checked state")
		}
	default:
		return false, errors.New("Unknown browser action")
	}
	return true, err
}

func (d *desktop) browserAgentClickRef(ctx context.Context, lease *browserAgentLease, world, epoch, ref int) error {
	var rect struct{ X, Y, W, H float64 }
	if err := d.browserEvaluate(ctx, lease, world, epoch, "target", map[string]any{"ref": ref, "action": true}, &rect); err != nil {
		return err
	}
	return d.browserCDP(ctx, lease, epoch, "Hearth.click", map[string]any{"x": rect.X + rect.W/2, "y": rect.Y + rect.H/2}, nil)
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
