package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"image"
	"log"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	mygo "github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type simulatorMenus struct {
	edit, device, view, picker u.ContextMenuState
}

type simulatorAction struct {
	u.ContextMenuAction
	mods n.Modifiers
	key  n.Key
	run  func()
}

func (d *desktop) simulatorContent(ctx *n.Context, tab *c.SimulatorTab) {
	state := d.simulatorView(tab)
	if state.closed {
		return
	}
	if !state.loaded {
		d.refreshSimulator(state)
	}
	state.mounted = true
	state.builds++
	build := state.builds
	d.showSimulatorPreview(state)
	d.connectSimulator(state)
	d.adaptSimulatorStream(state)
	d.watchSimulatorDevices(state)
	connection := state.connection
	panel := n.Column(ctx.Key(tab.ID)).Fill().MinWidth(0).MinHeight(0).OnUnmount(func() {
		// A panel that moved builds again before the old one unmounts.
		if state.builds == build {
			state.mounted = false
			state.screenFocused, state.refocusScreen = false, false
			state.stopDeviceWatch()
			if state.connection == connection {
				d.hideSimulatorPreview(state)
			}
		}
	})
	// Clicking anywhere in the panel gives it the keyboard, so its menu keys
	// work there and nowhere else.
	panel.TabStop(false).FocusRing(false)
	d.simulatorShortcuts(ctx, panel, state)
	screenBuilt := false
	panel.Children(func() {
		d.simulatorMenuBar(ctx, state)
		n.Box(ctx.Key("simulator-viewport")).Fill().Grow(1).MinWidth(0).MinHeight(0).Children(func() {
			if state.bitmap == nil {
				d.simulatorEmpty(ctx, state)
			} else {
				d.simulatorScreen(ctx, state.recordingOwner, state)
				screenBuilt = true
			}
			if state.isBooted(state.selected) {
				n.Column(ctx.Key("simulator-toolbar")).Absolute().Top(0).Left(0).Right(0).ZIndex(1).
					AlignItems(n.Center).PassThrough().Children(func() {
					d.simulatorToolbar(ctx, state.recordingOwner, state)
				})
			}
		})
	})
	if !screenBuilt {
		// A screen gone before it took the focus back must not take it later.
		state.screenFocused, state.refocusScreen = false, false
	}
}

// simulatorHiddenLimit is how long a hidden tab keeps its preview open.
const simulatorHiddenLimit = 5 * time.Minute

// hideSimulatorPreview keeps a hidden tab's preview open, so the device shows
// again at once with its last frame, input and geometry. Its video is dropped
// until then; past simulatorHiddenLimit the preview closes.
func (d *desktop) hideSimulatorPreview(state *simulatorTabView) {
	conn := state.connection
	if conn == nil || conn.hidden.Swap(true) {
		return
	}
	// A touch held as the tab hid would never see its release.
	d.releaseSimulatorTouch(state)
	state.hiddenLimit = time.AfterFunc(simulatorHiddenLimit, func() {
		mygo.RunOnMain(func() {
			if state.connection == conn && conn.hidden.Load() {
				state.disconnect()
			}
		})
	})
}

func (d *desktop) showSimulatorPreview(state *simulatorTabView) {
	conn := state.connection
	if conn == nil || !conn.hidden.Swap(false) {
		return
	}
	if state.hiddenLimit != nil {
		state.hiddenLimit.Stop()
		state.hiddenLimit = nil
	}
	select {
	case conn.needKeyframe <- struct{}{}:
	default:
	}
}

func (d *desktop) simulatorEmpty(ctx *n.Context, state *simulatorTabView) {
	t, tr := d.theme, d.tr
	environment := state.environment
	n.Column(ctx).Grow(1).FillWidth().MinHeight(0).Center().Padding(16).Children(func() {
		n.Column(ctx).FillWidth().MaxWidth(320).MinWidth(0).AlignItems(n.Center).Gap(8).Children(func() {
			switch {
			case state.booting:
				d.simulatorPending(ctx, tr.SimulatorBooting())
			case state.shuttingDown:
				d.simulatorPending(ctx, tr.SimulatorShuttingDown())
			case state.connection != nil && state.error == "":
				d.simulatorPending(ctx, tr.SimulatorWaitingForScreen())
			case state.error != "":
				n.Text(ctx, state.error).Wrap().TextAlign(n.Center).TextColor(t.Tokens.Color("muted-foreground"))
				d.simulatorSetupActions(ctx, state, "", "")
			case environment.Status == c.SimulatorEnvironmentReady && !state.helper:
				n.Text(ctx, tr.SimulatorPreviewUnavailable()).Role(n.RoleStatus).Wrap().TextAlign(n.Center).TextColor(t.Tokens.Color("muted-foreground"))
				d.simulatorSetupActions(ctx, state, environment.SimulatorPath, tr.SimulatorOpenSimulator())
			case environment.Status == c.SimulatorEnvironmentReady && len(state.devices) > 0:
				if !d.simulatorDeviceChoices(ctx, state) {
					n.Text(ctx, d.simulatorDeviceSummary(state.devices)).FillWidth().Wrap().PaddingX(14).
						FontFeatures("tnum").FontSize(t.SmallFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				}
			case environment.Status == c.SimulatorEnvironmentNoDevices:
				d.simulatorSetupActions(ctx, state, environment.SimulatorPath, tr.SimulatorOpenSimulator())
			case environment.Status == c.SimulatorEnvironmentNoRuntime, environment.Status == c.SimulatorEnvironmentUnavailable:
				d.simulatorSetupActions(ctx, state, environment.XcodePath, tr.SimulatorOpenXcode())
			case state.loaded && environment.Status != c.SimulatorEnvironmentReady:
				d.simulatorSetupActions(ctx, state, "", "")
			}
			d.simulatorEnvironmentStatus(ctx, state)
		})
	})
}

// simulatorRecentLimit bounds the shut-down devices offered beside the running ones.
const simulatorRecentLimit = 5

// simulatorDeviceGroups lists the running devices, then the most recently used
// devices that are shut down.
func simulatorDeviceGroups(devices []c.SimulatorDevice) (running, recent []c.SimulatorDevice) {
	for _, device := range devices {
		switch {
		case device.State == "Booted":
			running = append(running, device)
		case device.State == "Shutdown" && device.LastUsedAt != "":
			recent = append(recent, device)
		}
	}
	slices.SortStableFunc(recent, func(a, b c.SimulatorDevice) int {
		at, _ := time.Parse(time.RFC3339Nano, a.LastUsedAt)
		bt, _ := time.Parse(time.RFC3339Nano, b.LastUsedAt)
		return bt.Compare(at)
	})
	return running, recent[:min(simulatorRecentLimit, len(recent))]
}

// simulatorDeviceChoices offers the devices to connect, and reports whether
// there were any.
func (d *desktop) simulatorDeviceChoices(ctx *n.Context, state *simulatorTabView) bool {
	t, tr := d.theme, d.tr
	running, recent := simulatorDeviceGroups(state.devices)
	if len(running) == 0 && len(recent) == 0 {
		return false
	}
	n.Column(ctx).FillWidth().Gap(16).Children(func() {
		for _, group := range []struct {
			key, label, action string
			devices            []c.SimulatorDevice
		}{{"running", tr.SimulatorRunning(), tr.SimulatorConnect(), running}, {"recent", tr.SimulatorRecentDevices(), tr.SimulatorBootDevice(), recent}} {
			if len(group.devices) == 0 {
				continue
			}
			groupCtx := ctx.Key(group.key)
			n.Column(groupCtx).FillWidth().Gap(6).Role(n.RoleGroup).Label(group.label).Children(func() {
				n.Text(groupCtx, group.label).PaddingX(4).FontSize(t.SmallFontSize()).FontWeight(500).
					TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
				n.Column(groupCtx).FillWidth().Role(n.RoleList).Radius(u.RadiusLG).Clip().Border(1, t.Tokens.Color("edge")).Children(func() {
					for i, device := range group.devices {
						if i > 0 {
							n.Box(groupCtx).FillWidth().Height(1).Background(t.Tokens.Color("edge"))
						}
						rowCtx := groupCtx.Key(device.ID)
						version := "iOS " + device.OSVersion
						n.Row(rowCtx).FillWidth().MinHeight(44).Padding(6, 6, 6, 12).Gap(8).AlignItems(n.Center).
							Role(n.RoleListItem).Label(device.Name + " " + version).Children(func() {
							n.Text(rowCtx, device.Name).Grow(1).Shrink(1).MinWidth(0).SingleLine()
							n.Text(rowCtx, version).Shrink(0).SingleLine().FontSize(t.CaptionFontSize()).
								TextColor(t.Tokens.Color("muted-foreground"))
							if t.Button(rowCtx, u.ButtonOptions{Label: group.action, Variant: u.ButtonOutline, Size: "sm", Disabled: d.quitRequest != nil}).Shrink(0).Clicked() {
								d.selectSimulator(state, device.ID)
							}
						})
					}
				})
			})
		}
	})
	return true
}

func (d *desktop) simulatorDeviceSummary(devices []c.SimulatorDevice) string {
	versions := make([]string, 0, 2)
	for _, device := range devices {
		if version := device.OSVersion; version != "" && !slices.Contains(versions, version) {
			versions = append(versions, version)
		}
	}
	count := len(devices)
	switch len(versions) {
	case 0:
		return d.tr.SimulatorAvailableDeviceCount(count)
	case 1, 2:
		slices.SortFunc(versions, func(a, b string) int { return compareSimulatorVersions(b, a) })
		return d.tr.SimulatorDeviceSummaryVersions(count, strings.Join(versions, " / "))
	default:
		return d.tr.SimulatorDeviceSummaryVersionCount(count, strconv.Itoa(len(versions)))
	}
}

func compareSimulatorVersions(a, b string) int {
	for a != "" || b != "" {
		first, nextA, _ := strings.Cut(a, ".")
		second, nextB, _ := strings.Cut(b, ".")
		x, _ := strconv.Atoi(first)
		y, _ := strconv.Atoi(second)
		if order := cmp.Compare(x, y); order != 0 {
			return order
		}
		a, b = nextA, nextB
	}
	return 0
}

func (d *desktop) simulatorPending(ctx *n.Context, label string) {
	n.Row(ctx).Role(n.RoleStatus).AlignItems(n.Center).Gap(8).Children(func() {
		d.theme.Spinner(ctx, "").AccessHidden(true)
		n.Text(ctx, label).MinWidth(0).Wrap().TextColor(d.theme.Tokens.Color("muted-foreground"))
	})
}

func (d *desktop) simulatorSetupActions(ctx *n.Context, state *simulatorTabView, path, label string) {
	t := d.theme
	n.Row(ctx).FillWidth().Wrap().Justify(n.Center).Gap(8).Children(func() {
		if path != "" && t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
			if err := mygo.Shell.OpenPath(path); err != nil {
				d.toasts.Show(u.ToastError, d.tr.SimulatorOperationFailed(err.Error()), u.ToastOptions{})
			}
		}
		if t.Button(ctx, u.ButtonOptions{Label: d.tr.SimulatorRecheckEnvironment(), Variant: u.ButtonGhost, Size: "sm", Disabled: state.loading}).Clicked() {
			d.refreshSimulator(state)
		}
	})
}

func (d *desktop) simulatorEnvironmentStatus(ctx *n.Context, state *simulatorTabView) {
	t, tr := d.theme, d.tr
	label, icon, color := tr.SimulatorCheckingEnvironment(), "", "muted-foreground"
	if state.loaded && (!state.loading || state.environment.Status == c.SimulatorEnvironmentReady) {
		icon, color = "AlertCircleIcon", "warning-foreground"
		switch state.environment.Status {
		case c.SimulatorEnvironmentReady:
			label, icon = tr.SimulatorEnvironmentInstalled(), "Tick02Icon"
		case c.SimulatorEnvironmentNoRuntime:
			label = tr.SimulatorEnvironmentNoRuntime()
		case c.SimulatorEnvironmentNoDevices:
			label, icon, color = tr.SimulatorEnvironmentNoDevices(), "InformationCircleIcon", "muted-foreground"
		case c.SimulatorEnvironmentUnavailable:
			label = tr.SimulatorToolchainUnavailable()
		default:
			label = tr.SimulatorEnvironmentCheckFailed()
		}
	}
	n.Row(ctx).Role(n.RoleStatus).FillWidth().MinHeight(44).Padding(10, 14).Gap(10).AlignItems(n.Center).
		Radius(u.RadiusLG).Background(t.Tokens.Color("secondary")).Children(func() {
		switch icon {
		case "":
			t.Spinner(ctx, "").AccessHidden(true)
		case "Tick02Icon":
			n.Box(ctx).Size(16, 16).Shrink(0).Center().Radius(8).Background(t.Tokens.Color("success")).Children(func() {
				n.Icon(ctx, icons.Get(icon, true)).Size(12, 12).TextColor(t.Tokens.Color("background")).AccessHidden(true)
			})
		default:
			n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color(color)).AccessHidden(true)
		}
		n.Text(ctx, label).MinWidth(0).Wrap().TextColor(t.Tokens.Color("secondary-foreground"))
	})
}

func (d *desktop) simulatorMenuBar(ctx *n.Context, state *simulatorTabView) {
	tr := d.tr
	n.Row(ctx).FillWidth().MinHeight(36).Shrink(0).Gap(4).Padding(4, 8).Wrap().AlignItems(n.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(d.theme.Tokens.Color("edge")).Children(func() {
		d.simulatorMenu(ctx, &state.menus.edit, tr.SimulatorEdit(), d.simulatorEditActions(state))
		d.simulatorMenu(ctx, &state.menus.device, tr.SimulatorDevice(), d.simulatorDeviceActions(state))
		d.simulatorMenu(ctx, &state.menus.view, tr.SimulatorView(), d.simulatorViewActions(state))
		d.simulatorPicker(ctx.Key("header-picker"), state)
	})
}

func (d *desktop) simulatorMenu(ctx *n.Context, menu *u.ContextMenuState, label string, actions []simulatorAction) {
	menu.AlignTriggerStart, menu.FitContent = true, true
	button := d.theme.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Popup: n.PopupMenu, Expanded: menu.Open}).
		FontWeight(400).Shrink(0)
	options := make([]u.ContextMenuAction, 0, len(actions))
	nested := make(map[string]bool)
	for _, action := range actions {
		for _, child := range action.Children {
			nested[child.ID] = true
		}
	}
	for _, action := range actions {
		if !nested[action.ID] {
			options = append(options, action.ContextMenuAction)
		}
	}
	id := d.theme.ContextMenu(ctx, menu, button, options)
	for _, action := range actions {
		if action.ID != "" && action.ID == id && !action.Disabled && action.run != nil {
			action.run()
			break
		}
	}
}

// simulatorShortcuts runs the menus' key equivalents while the focus is in
// the panel.
func (d *desktop) simulatorShortcuts(ctx *n.Context, panel n.Element, state *simulatorTabView) {
	actions := append(d.simulatorCaptureActions(state.recordingOwner, state), d.simulatorEditActions(state)...)
	actions = append(actions, d.simulatorViewActions(state)...)
	for _, action := range actions {
		// Backspace is typing on the device screen, not a panel key.
		if action.key == n.KeyUnknown || action.mods == 0 {
			continue
		}
		pressed := panel.Shortcut(action.mods, action.key)
		if action.ID == "zoom-in" && panel.Shortcut(action.mods|n.Shift, action.key) {
			pressed = true
		}
		if !pressed || action.Disabled || action.run == nil {
			continue
		}
		if ctx.ShortcutRepeated() && action.ID != "zoom-in" && action.ID != "zoom-out" && action.ID != "undo" && action.ID != "redo" {
			continue
		}
		action.run()
	}
}

func (d *desktop) simulatorPicker(ctx *n.Context, state *simulatorTabView) {
	t, tr := d.theme, d.tr
	name, version := tr.SimulatorSelectDevice(), ""
	for _, device := range state.devices {
		if device.ID == state.selected {
			name, version = device.Name, "iOS "+device.OSVersion
			break
		}
	}
	menu := &state.menus.picker
	menu.AlignEnd = true
	menu.FitContent = true
	menu.RevealFromTrigger = true
	menu.ListMaxHeight = 320
	disabled := state.booting || state.shuttingDown
	button := t.ButtonBase(ctx, disabled).Role(n.RolePopUpButton).HasPopup(n.PopupMenu).Expanded(menu.Open)
	t.SelectTrigger(ctx, button, u.SelectChoiceOptions{Label: strings.TrimSpace(name + " " + version), Disabled: disabled, Inline: true, Small: true}, menu.Open)
	button.MaxWidth(250).Shrink(1).MarginStart(n.Auto).FontSize(t.SmallFontSize())
	button.Children(func() {
		text := n.Text(ctx, name).Grow(1).MinWidth(0).SingleLine()
		if version != "" {
			n.Text(ctx, version).SingleLine().Shrink(0).FontSize(t.CaptionFontSize()).
				TextColor(t.Tokens.Color("muted-foreground"))
		} else {
			text.TextColor(t.Tokens.Color("muted-foreground"))
		}
		t.SelectChevron(ctx, button, menu.Open, 0)
	})
	id := t.ContextMenuDynamicWithFooter(ctx, menu, button, func(opening bool) []u.ContextMenuAction {
		if opening {
			d.refreshSimulator(state)
		}
		var choices []u.ContextMenuAction
		for _, group := range []struct {
			booted bool
			label  string
		}{{true, tr.SimulatorStarted()}, {false, tr.SimulatorAvailable()}} {
			groupStart := len(choices)
			for _, device := range state.devices {
				if (device.State == "Booted") != group.booted {
					continue
				}
				if len(choices) == groupStart {
					choices = append(choices, u.ContextMenuAction{Label: group.label, Heading: true})
				}
				choice := u.ContextMenuAction{
					ID: device.ID, Label: device.Name, Value: "iOS " + device.OSVersion,
					OmitIconPlaceholder: true,
					Disabled:            device.State != "Booted" && device.State != "Shutdown",
				}
				if selected := group.booted && device.ID == state.selected; selected {
					choice.Checked = &selected
				}
				choices = append(choices, choice)
			}
		}
		return choices
	}, func() []u.ContextMenuAction {
		footer := []u.ContextMenuAction{{ID: "refresh", Label: tr.SimulatorRefresh(), Icon: "RefreshIcon", Disabled: state.loading}}
		if state.selected != "" {
			footer = append(footer, u.ContextMenuAction{ID: "disconnect", Label: tr.SimulatorDisconnect(), Icon: "Unlink02Icon", Disabled: state.booting || state.shuttingDown})
		}
		for _, device := range state.devices {
			if device.State == "Booted" {
				return append(footer, u.ContextMenuAction{ID: "shutdown", Label: tr.SimulatorShutdown(), Icon: "PowerIcon", Destructive: true, Disabled: !state.isBooted(state.selected)})
			}
		}
		return footer
	})
	switch id {
	case "refresh":
		d.refreshSimulator(state)
	case "disconnect":
		d.disconnectSimulator(state)
	case "shutdown":
		d.shutdownSelectedSimulator(state)
	case "":
	default:
		d.selectSimulator(state, id)
	}
}

func (d *desktop) simulatorEditActions(state *simulatorTabView) []simulatorAction {
	tr := d.tr
	spec := []struct {
		id, label, icon string
		mods            n.Modifiers
		key             n.Key
		hint            string
	}{
		{"cut", tr.SimulatorCut(), "ScissorIcon", n.Super, n.KeyX, "⌘X"},
		{"copy", tr.SimulatorCopy(), "Copy01Icon", n.Super, n.KeyC, "⌘C"},
		{"paste", tr.SimulatorPaste(), "ClipboardPasteIcon", n.Super, n.KeyV, "⌘V"},
		{"delete", tr.SimulatorDelete(), "Delete02Icon", 0, n.KeyBackspace, "⌫"},
		{"selectAll", tr.SimulatorSelectAll(), "TextSelectIcon", n.Super, n.KeyA, "⌘A"},
		{"undo", tr.SimulatorUndo(), "Undo02Icon", n.Super, n.KeyZ, "⌘Z"},
		{"redo", tr.SimulatorRedo(), "Redo02Icon", n.Super | n.Shift, n.KeyZ, "⌘⇧Z"},
	}
	actions := make([]simulatorAction, 0, len(spec)+2)
	for _, item := range spec {
		actions = append(actions, simulatorAction{ContextMenuAction: u.ContextMenuAction{ID: item.id, Label: item.label, Icon: item.icon, Hint: item.hint, Disabled: !state.inputReady},
			mods: item.mods, key: item.key, run: func() { d.simulatorEdit(state, item.id) }})
	}
	on := state.clipboards[state.selected]
	return append(actions, simulatorAction{}, simulatorAction{ContextMenuAction: u.ContextMenuAction{ID: "clipboard", Label: tr.SimulatorClipboard(), Icon: "LaptopPhoneSyncIcon", Checked: &on, Disabled: !state.inputReady}, run: func() {
		state.clipboards[state.selected] = !on
		if state.connection != nil {
			state.connection.clipboardSeen = false
		}
	}})
}

func (d *desktop) simulatorDeviceActions(state *simulatorTabView) []simulatorAction {
	tr := d.tr
	settings := state.settings[state.selected]
	connected := state.connection != nil && state.bitmap != nil
	light, dark := settings.appearance == "light", settings.appearance == "dark"
	actions := []simulatorAction{
		{ContextMenuAction: u.ContextMenuAction{ID: "appearance", Label: tr.SimulatorAppearance(), Icon: "ContrastIcon", Disabled: !connected, Children: []u.ContextMenuAction{
			{ID: "light", Label: tr.SimulatorLight(), Icon: "Sun03Icon", Checked: &light},
			{ID: "dark", Label: tr.SimulatorDark(), Icon: "Moon02Icon", Checked: &dark},
			{ID: "toggle", Label: tr.SimulatorToggle(), Icon: "ArrowLeftRightIcon"},
		}}},
		{ContextMenuAction: u.ContextMenuAction{ID: "softwareKeyboard", Label: tr.SimulatorSoftwareKeyboard(), Icon: "KeyboardIcon", Checked: settings.keyboard, Disabled: !state.inputReady}, run: func() { d.simulatorToggleSetting(state, "softwareKeyboard", settings.keyboard) }},
		{ContextMenuAction: u.ContextMenuAction{ID: "import", Label: tr.SimulatorImport(), Icon: "FileImportIcon", Disabled: !connected}, run: func() { d.simulatorImport(state) }},
		{ContextMenuAction: u.ContextMenuAction{ID: "slowAnimations", Label: tr.SimulatorSlowAnimations(), Icon: "TurtleIcon", Checked: settings.slow, Disabled: !state.inputReady}, run: func() { d.simulatorToggleSetting(state, "slowAnimations", settings.slow) }},
	}
	for _, item := range d.simulatorCaptureActions(state.recordingOwner, state) {
		if item.ID == "screenshotAs" || item.ID == "recordAs" {
			actions = append(actions, item)
		}
	}
	for _, item := range actions[0].Children {
		actions = append(actions, simulatorAction{ContextMenuAction: item, run: func() { d.simulatorAppearance(state, item.ID) }})
	}
	return actions
}

func (d *desktop) simulatorViewActions(state *simulatorTabView) []simulatorAction {
	tr := d.tr
	makeAction := func(id, label, icon, hint string, key n.Key, scale float64) simulatorAction {
		return simulatorAction{ContextMenuAction: u.ContextMenuAction{ID: id, Label: label, Icon: icon, Hint: hint, Disabled: state.bitmap == nil}, mods: n.Super, key: key, run: func() {
			d.releaseSimulatorTouch(state)
			if (state.zoom[state.selected] == 0) != (scale == 0) && state.screenFocused {
				state.refocusScreen = true
			}
			state.zoom[state.selected] = scale
			d.window.Invalidate()
		}}
	}
	current := state.zoom[state.selected]
	fit := makeAction("fit", tr.SimulatorFit(), "FitToScreenIcon", "", n.KeyUnknown, 0)
	fit.Disabled = fit.Disabled || current == 0
	if current == 0 {
		current = 1
		if state.width > 0 && state.scale > 0 && state.screenLayout.screen.W > 0 {
			current = float64(state.screenLayout.screen.W) / state.width * state.scale
		}
	}
	return []simulatorAction{
		makeAction("zoom-in", tr.SimulatorZoomIn(), "ZoomInIcon", "⌘+", n.KeyEqual, min(4, current*1.25)),
		makeAction("zoom-out", tr.SimulatorZoomOut(), "ZoomOutIcon", "⌘−", n.KeyMinus, max(.25, current/1.25)),
		fit,
		makeAction("actual", tr.SimulatorActualSize(), "ImageActualSizeIcon", "", n.KeyUnknown, 1),
	}
}

func (d *desktop) simulatorCaptureActions(owner string, state *simulatorTabView) []simulatorAction {
	tr := d.tr
	recording := state.recording[state.selected]
	record := tr.SimulatorRecord()
	if recording {
		record = tr.SimulatorStopRecording()
	}
	return []simulatorAction{
		{ContextMenuAction: u.ContextMenuAction{ID: "home", Label: tr.SimulatorHome(), Hint: "⌘⇧H", Icon: "Home01Icon", Disabled: !state.inputReady}, mods: n.Super | n.Shift, key: n.KeyH, run: func() { d.simulatorInput(state, "button", "home") }},
		{ContextMenuAction: u.ContextMenuAction{ID: "rotate", Label: tr.SimulatorRotate(), Hint: "⌘→", Icon: "RotateCwSquareIcon", Disabled: !state.inputReady}, mods: n.Super, key: n.KeyRight, run: func() { d.releaseSimulatorTouch(state); d.simulatorInput(state, "rotate", "") }},
		{ContextMenuAction: u.ContextMenuAction{ID: "screenshot", Label: tr.SimulatorScreenshot(), Hint: "⌘S", Icon: "Camera01Icon", Disabled: state.bitmap == nil}, mods: n.Super, key: n.KeyS, run: func() { d.simulatorScreenshot(owner, state, false) }},
		{ContextMenuAction: u.ContextMenuAction{ID: "screenshotAs", Label: tr.SimulatorScreenshotAs(), Hint: "⌘⇧S", Icon: "Camera01Icon", Disabled: state.bitmap == nil}, mods: n.Super | n.Shift, key: n.KeyS, run: func() { d.simulatorScreenshot(owner, state, true) }},
		{ContextMenuAction: u.ContextMenuAction{ID: "record", Label: record, Hint: "⌘R", Icon: "Video01Icon", Disabled: state.bitmap == nil && !recording}, mods: n.Super, key: n.KeyR, run: func() { d.simulatorRecord(owner, state, false) }},
		{ContextMenuAction: u.ContextMenuAction{ID: "recordAs", Label: tr.SimulatorRecordAs(), Hint: "⌘⇧R", Icon: "Video01Icon", Disabled: state.bitmap == nil || recording}, mods: n.Super | n.Shift, key: n.KeyR, run: func() { d.simulatorRecord(owner, state, true) }},
	}
}

const (
	simulatorToolbarHeight       = 34
	simulatorToolbarMarginTop    = 6
	simulatorToolbarMarginBottom = 4
	simulatorHingeSliderHeight   = 23
	simulatorHingeTrackHeight    = 18
)

func (state *simulatorTabView) simulatorToolbarInset() float32 {
	if !state.isBooted(state.selected) {
		return 0
	}
	inset := float32(simulatorToolbarHeight + simulatorToolbarMarginTop + simulatorToolbarMarginBottom)
	if state.bezel.duo {
		inset += simulatorHingeSliderHeight
	}
	return inset
}

func (d *desktop) simulatorToolbar(ctx *n.Context, owner string, state *simulatorTabView) {
	tokens := d.theme.Tokens
	n.Row(ctx).AlignSelf(n.Center).Shrink(0).PaddingX(6).Margin(simulatorToolbarMarginTop, 0, simulatorToolbarMarginBottom).Gap(4).AlignItems(n.Start).Children(func() {
		n.Box(ctx).Absolute().Left(0).Right(0).Top(0).Height(simulatorToolbarHeight).ZIndex(-1).PassThrough().AccessHidden(true).
			Radius(u.RadiusXL).Background(tokens.Color("popover")).Border(1, tokens.Color("edge-strong"))
		for _, action := range d.simulatorCaptureActions(owner, state) {
			if state.bezel.duo && action.ID == "screenshot" {
				hinge := n.Column(ctx.Key("hinge-controls")).AlignItems(n.Center)
				held := n.Local(hinge, "slider-held", func() bool { return false })
				// A click leaves the focus on a preset, so there only focus from the
				// keyboard keeps the drawer open without hover; the slider keeps it
				// open while focused. It is read before the controls are built, as
				// the previous build saw it.
				active := n.Local(hinge, "active", func() bool { return false })
				visible := *held || hinge.Hovered() || *active || !ctx.Preferences().Hover()
				target := float32(0)
				if visible {
					target = 1
				}
				reveal := hinge.AnimateTo("reveal", target, n.Animation{
					Duration: tokens.Duration("motion-fast"), Ease: tokens.Easing("easing-emphasized"),
				})
				focused := false
				hinge.Children(func() {
					n.Row(ctx).Height(simulatorToolbarHeight).AlignItems(n.Center).Gap(4).Children(func() {
						focused = d.simulatorHingeButtons(ctx, state)
					})
					focused = d.simulatorHingeSlider(ctx, state, visible, reveal, held) || focused
				})
				if *active != focused {
					*active = focused
					ctx.AnimationFrame()
				}
			}
			if action.ID == "screenshotAs" || action.ID == "recordAs" {
				continue
			}
			if action.ID == "record" && state.recording[state.selected] {
				n.Row(ctx.Key(action.ID)).Height(simulatorToolbarHeight).AlignItems(n.Center).Children(func() {
					if d.simulatorStopRecordingButton(ctx, state, action.Label).Clicked() {
						action.run()
					}
				})
				continue
			}
			icon := action.Icon
			n.Row(ctx.Key(action.ID)).Height(simulatorToolbarHeight).AlignItems(n.Center).Children(func() {
				if d.sourceIcon(ctx, action.Label, icon, action.Disabled).Clicked() {
					action.run()
				}
			})
		}
	})
}

// simulatorZoomView is how a zoomed device shows in its viewport: the
// scrolling of its containers, and the size and center it was laid out
// at, so that a change of size keeps its center in place.
type simulatorZoomView struct {
	x, y             n.ScrollState
	width, height    float32
	centerX, centerY float32
}

func (d *desktop) simulatorScreen(ctx *n.Context, owner string, state *simulatorTabView) {
	zoom := state.zoom[state.selected]
	toolbarInset := state.simulatorToolbarInset()
	viewport := n.Box(ctx).Fill().Grow(1).MinHeight(0).MinWidth(0).Clip()
	viewport.Children(func() {
		screen := func(element n.Element) {
			state.screenBounds = element.Bounds()
			element.Focusable().Label(d.tr.SimulatorScreen())
			if state.refocusScreen {
				state.refocusScreen = false
				element.Focus()
			}
			state.screenFocused = element.Focused()
			pressed := ""
			element.Children(func() {
				pressed = d.simulatorSideButtons(ctx, state)
			})
			if element.Focused() {
				element.TextCaret(n.Rect{W: 1, H: 1})
			}
			element.HandleInput(func(event n.InputEvent) bool {
				layout := state.screenLayout
				bounds := layout.screen
				event.X, event.Y = layout.screenInput(event.X, event.Y)
				if event.Kind == n.InputPointerDown {
					now := time.Now()
					unlitFace := state.bezel.duo && layout.duoInner != simulatorDuoInner(float32(state.paintedSize.X), float32(state.paintedSize.Y))
					if unlitFace || state.hingeDraft != nil || !state.hingeRequested.IsZero() || state.screenMotion.moving(now) || state.geometryPending || state.simulatorDisplayWaiting() || state.paintedSize != image.Pt(int(state.width), int(state.height)) || !layout.visible(event.X, event.Y, state.bezel, state.activeScreenMask()) {
						return false
					}
				}
				return d.simulatorScreenInput(state, owner, event, bounds.W, bounds.H)
			})
			element.Draw(func(p *n.Painter, rect n.Rect) {
				if state.bitmap != nil {
					size := image.Pt(int(state.width), int(state.height))
					now := time.Now()
					if conn := state.connection; conn != nil {
						frame, more := conn.frames.take(size)
						protectDark := state.paintedLit && now.Before(state.hingePreviewUntil)
						dual, waitingDark := conn.frames.takeDuo(state.duoDisplay.geometry, state.shownFrame, state.duoDisplay.feedSince, protectDark)
						if waitingDark && protectDark {
							p.After(state.hingePreviewUntil.Sub(now))
						}
						if dual != nil {
							frame.recycle()
							frame = dual
							state.paintedLit = !frame.blackVideo()
							if size != frame.size() {
								d.releaseSimulatorTouch(state)
								ctx.Invalidate()
							}
							state.width, state.height = float64(frame.size().X), float64(frame.size().Y)
							size = frame.size()
							if d.updateSimulatorGeometry(state, &state.duoDisplay.geometry) {
								ctx.Invalidate()
							}
						} else {
							frame = state.previewFrame(frame, size, now)
						}
						if state.deferredHandoffFrame != nil && now.Before(state.hingePreviewUntil) {
							p.After(state.hingePreviewUntil.Sub(now))
						}
						if frame != nil {
							if simulatorTrace && (state.shownFrame == nil || !simulatorSamePanel(state.shownFrame, frame) || state.shownFrame.source.Mount != frame.source.Mount) {
								var handoff time.Duration
								if !state.duoDisplay.feedChangedAt.IsZero() && frame.source.DisplayID == state.duoDisplay.geometry.DisplayID {
									handoff = time.Since(state.duoDisplay.feedChangedAt).Round(time.Millisecond)
									state.duoDisplay.feedChangedAt = time.Time{}
								}
								log.Printf("Simulator preview presented display=%s feed=%s mount=%d encoded=%d displayObserved=%d desktopHandoff=%v size=%v",
									frame.source.DisplayID, frame.source.Feed, frame.source.Mount, frame.source.Timestamp, state.duoDisplay.geometry.DisplayObservedAt,
									handoff, frame.size())
							}
							state.lastFrameAt = now
							state.paintedSize = frame.size()
							if state.bezel.duo {
								state.updateDuoPicture(frame)
							} else {
								state.bitmap.UpdateYUV(frame.video)
								// The bitmap no longer reads the planes it showed before.
								if state.shownFrame != frame {
									state.shownFrame.recycle()
								}
							}
							state.shownFrame = frame
						}
						state.recoverSimulatorDisplay(p, conn, now)
						switch {
						case more:
							p.After(time.Millisecond)
							conn.drawArmed.Store(true)
						case now.Sub(state.lastFrameAt) < time.Second:
							// Stay among the parts a repaint runs again while frames
							// flow, so the Window.Repaint of the next one reaches this
							// callback even while other drawings in the window animate.
							p.After(time.Hour)
							conn.drawArmed.Store(true)
						default:
							conn.drawArmed.Store(false)
						}
					}
					if state.paintedSize == size && !state.simulatorDisplayWaiting() {
						turned := state.paintedTurns != state.turns || state.paintedExtra != state.extraTurns
						state.paintedTurns, state.paintedExtra = state.turns, state.extraTurns
						// A zoomed box is sized for the picture it shows.
						if turned && zoom != 0 && !state.bezel.duo {
							ctx.Invalidate()
						}
					}
					if state.paintedSize.X == 0 {
						return
					}
					width, height, hinge := float32(state.paintedSize.X), float32(state.paintedSize.Y), state.displayedHinge()
					layout := state.bezel.layout(rect, width, height, state.paintedTurns, state.paintedExtra)
					layout.hinge = hinge
					duo := state.bezel.duo
					if duo {
						// Feed the same viewport and physical orientation to the
						// animation when either display is supplying the bitmap.
						layout = state.bezel.duoMotionLayout(rect, width, height, state.paintedTurns, state.paintedExtra, hinge)
					}
					duration := d.theme.Tokens.Duration("motion-device")
					if ctx.Preferences().ReduceMotion {
						duration = 0
					}
					pose := state.screenMotion.retarget(now, layout, rect, zoom, state.hingeDraft != nil,
						duration, d.theme.Tokens.Easing("easing-device"))
					if state.screenMotion.moving(now) {
						p.AnimationFrameRate(60)
					}
					scale := float32(1)
					if duo {
						if simulatorTrace {
							if state.hingeDraft != nil || state.screenMotion.moving(now) {
								if !state.duoDisplay.paintAt.IsZero() {
									log.Printf("Simulator Duo paint interval=%v angle=%.1f", now.Sub(state.duoDisplay.paintAt).Round(100*time.Microsecond), pose.hinge)
								}
								state.duoDisplay.paintAt = now
							} else {
								state.duoDisplay.paintAt = time.Time{}
							}
						}
						// The motion carries the previous orientation's size. Fold
						// this fit to it about the silhouette's center.
						scale = pose.short / layout.short
						pose.simulatorFrameLayout = state.bezel.duoLayout(rect, pose.turns, pose.extra, pose.hinge)
						layout = state.bezel.duoLayout(rect, layout.turns, layout.extra, layout.hinge).duoTouchLayout()
					}
					since, recording := state.recordingSince[state.selected]
					glow := float32(0)
					if recording {
						glow = simulatorRecordingGlow(p, now.Sub(since))
					}
					primary := d.theme.Tokens.Color("primary")
					paint := func() {
						if duo {
							coverMask := state.screenMaskForSize(simulatorDuoCoverWidth, simulatorDuoCoverHeight)
							innerMask := state.screenMaskForSize(simulatorDuoInnerWidth, simulatorDuoInnerHeight)
							// The halo follows the leaf that faces the user, once it
							// rests: a folding device's outline moves in depth.
							if glow > 0 && !state.screenMotion.moving(now) && state.hingeDraft == nil && pose.hinge == layout.hinge {
								state.bezel.paintDuoRecording(p, layout, coverMask, innerMask, primary, glow)
							}
							state.bezel.paintDuo(p, pose.simulatorFrameLayout, state.duoCoverPicture.bitmap, state.duoInnerPicture.bitmap, coverMask, innerMask, pressed)
						} else {
							mask := state.screenMaskForSize(float64(width), float64(height))
							// The halo goes under the bezel, so its side buttons stay on top.
							state.bezel.paintRecording(p, pose.simulatorFrameLayout, primary, glow, true)
							state.bezel.paint(p, pose.simulatorFrameLayout, state.bitmap, mask, pressed)
							state.bezel.paintRecording(p, pose.simulatorFrameLayout, primary, glow, false)
						}
					}
					if rotation := pose.rotation + float32(pose.extra*90); rotation != 0 || scale != 1 {
						cx, cy := pose.turnCenter()
						p.Transform(n.Rotation(rotation).Then(n.Scaling(scale, scale)), cx, cy, paint)
					} else {
						paint()
					}
					layout.screen.X -= rect.X
					layout.screen.Y -= rect.Y
					layout.panel.X -= rect.X
					layout.panel.Y -= rect.Y
					if state.screenLayout != layout || state.paintScale != p.Scale() {
						state.screenLayout, state.paintScale = layout, p.Scale()
						ctx.Invalidate()
					}
				}
			})
			if !element.Focused() {
				d.releaseSimulatorTouch(state)
			}
		}
		view := state.zoomViews[state.selected]
		if view == nil {
			view = &simulatorZoomView{}
			state.zoomViews[state.selected] = view
		}
		if zoom == 0 {
			view.width, view.height = 0, 0
			n.Box(ctx).Fill().Padding(8+toolbarInset, 8, 8, 8).Children(func() { screen(n.Box(ctx.Key(state.selected)).Fill()) })
			return
		}
		size := viewport.Bounds()
		frameWidth, frameHeight, pixelScale := state.width, state.height, state.scale
		turns, extra := state.turns, state.extraTurns
		if !state.bezel.duo && state.paintedSize.X != 0 {
			// Size the box for the picture on screen, so that it changes
			// with the turn it shows rather than ahead of it.
			frameWidth, frameHeight = float64(state.paintedSize.X), float64(state.paintedSize.Y)
			turns, extra = state.paintedTurns, state.paintedExtra
			// A stream rescaled to follow the zoom brings a new pixel scale
			// before its first picture paints: the picture on screen keeps
			// the scale it came at, or the box would jump for a frame.
			if state.scaleLong > 0 {
				pixelScale *= max(frameWidth, frameHeight) / state.scaleLong
			}
		}
		if state.bezel.duo && state.paintedSize.X != 0 {
			turns, extra = state.paintedTurns, state.paintedExtra
			if simulatorDuoInner(float32(state.paintedSize.X), float32(state.paintedSize.Y)) {
				turns = (turns - 1) & 3
			}
			width, height := simulatorDuoScreenSize(true, turns)
			frameWidth, frameHeight = float64(width), float64(height)
			turns, pixelScale = (turns+1)&3, max(2, state.duoDisplay.geometry.Scale)
		}
		scale := zoom / max(.01, pixelScale)
		width, height := state.bezel.frameSize(float32(frameWidth*scale), float32(frameHeight*scale), turns)
		if extra%2 != 0 {
			width, height = height, width
		}
		contentHeight := max(height, size.H-toolbarInset)
		centerX, centerY := max(width, size.W)/2, toolbarInset+contentHeight/2
		if width != view.width || height != view.height {
			// The device changes size about its center, which stays where it
			// shows: from a fitted view, the middle of the area it fit in.
			x, y := size.W/2, (toolbarInset+size.H)/2
			if view.width > 0 {
				x, y = view.centerX-view.x.X, view.centerY-view.y.Y
			}
			view.x.X, view.y.Y = max(0, centerX-x), max(0, centerY-y)
			view.width, view.height = width, height
		}
		view.centerX, view.centerY = centerX, centerY
		n.Scroll(ctx).Fill().TrackScroll(&view.y).Children(func() {
			n.Column(ctx).FillWidth().Children(func() {
				// The toolbar's inset is inside the horizontal scroller, which
				// clips: a device moving to a new zoom passes under the toolbar
				// rather than being cut off at its lower edge.
				n.ScrollHorizontal(ctx).FillWidth().Height(toolbarInset + contentHeight).TrackScroll(&view.x).Children(func() {
					n.Box(ctx).Size(max(width, size.W), toolbarInset+contentHeight).Padding(toolbarInset, 0, 0, 0).Center().Children(func() {
						screen(n.Box(ctx.Key(state.selected)).Size(width, height).Shrink(0))
					})
				})
			})
		})
	})
}

func (d *desktop) simulatorSideButtons(ctx *n.Context, state *simulatorTabView) string {
	layout := state.screenLayout
	if layout.short <= 0 {
		return ""
	}
	disabled := !state.inputReady || state.geometryPending
	pressed := ""
	for _, side := range state.bezel.frameButtons(layout) {
		var label string
		switch side.action {
		case "lock":
			label = d.tr.SimulatorLock()
		case "volumeUp":
			label = d.tr.SimulatorVolumeUp()
		case "volumeDown":
			label = d.tr.SimulatorVolumeDown()
		default:
			continue
		}
		hit := state.bezel.buttonHit(layout, side)
		button := d.theme.ButtonBase(ctx.Key(side.action), disabled).Absolute().
			Left(hit.X).Top(hit.Y).Size(hit.W, hit.H).Role(n.RoleButton).Label(label)
		if button.Pressed() || button.Focused() && ctx.KeyDown(n.KeySpace) {
			pressed = side.action
		}
		if button.Clicked() && !state.screenMotion.moving(time.Now()) {
			d.releaseSimulatorTouch(state)
			d.simulatorInput(state, "button", side.action)
		}
	}
	return pressed
}

func (d *desktop) simulatorScreenInput(state *simulatorTabView, owner string, event n.InputEvent, width, height float32) bool {
	switch event.Kind {
	case n.InputKeyDown:
		// The panel's shortcuts take the menu keys (simulatorShortcuts).
		if event.Key == n.KeyBackspace && event.Mods == 0 && state.inputReady {
			d.simulatorEdit(state, "delete")
			return true
		}
		key, supported := simulatorNavigationKeys[event.Key]
		if state.inputReady && event.Mods == 0 && supported {
			d.simulatorInput(state, "key", key)
			return true
		}
	case n.InputCommand:
		for _, action := range d.simulatorEditActions(state) {
			if action.ID == event.Text && !action.Disabled {
				action.run()
				return true
			}
		}
	case n.InputText:
		if state.inputReady {
			d.simulatorInput(state, "text", event.Text)
			return true
		}
	case n.InputPointerDown, n.InputPointerMove, n.InputPointerUp:
		if !state.inputReady || event.Button != 0 || width <= 0 || height <= 0 {
			return false
		}
		phase := "move"
		switch event.Kind {
		case n.InputPointerDown:
			state.touch, phase = true, "down"
			state.touchGesture = uuid.NewString()
			state.touchPair = event.Mods&n.Alt != 0 && state.connection.touchLimit >= 2
		case n.InputPointerUp:
			if event.Canceled {
				d.releaseSimulatorTouch(state)
				return true
			}
			phase = "up"
		}
		if !state.touch {
			return false
		}
		state.touch = phase != "up"
		x := float64(min(max(0, event.X), width-.01))
		y := float64(min(max(0, event.Y), height-.01))
		contacts := []c.SimulatorContact{{ID: 0, X: x, Y: y}}
		if state.touchPair {
			// Mirror the second finger around the center of the simulated display.
			contacts = append(contacts, c.SimulatorContact{ID: 1, X: float64(width-.01) - x, Y: float64(height-.01) - y})
		}
		d.sendSimulatorTouch(state, c.SimulatorInput{Value: phase, Contacts: contacts, Width: float64(width), Height: float64(height)})
		return true
	}
	return false
}

var simulatorNavigationKeys = map[n.Key]string{
	n.KeyEnter: "Enter", n.KeyTab: "Tab", n.KeyEscape: "Escape", n.KeyDelete: "ForwardDelete",
	n.KeyUp: "ArrowUp", n.KeyDown: "ArrowDown", n.KeyLeft: "ArrowLeft", n.KeyRight: "ArrowRight",
}

func (d *desktop) simulatorInput(state *simulatorTabView, action, value string) {
	if conn := state.connection; conn != nil {
		conn.lastInput = time.Now()
	}
	command := simulatorCommand{method: "simulator.input", input: c.SimulatorInput{Action: action, Value: value}, report: true}
	if action == "text" {
		conn := state.connection
		command.callback = func(result c.SimulatorResult) {
			if !result.TextPasteNeedsMenu || conn == nil {
				return
			}
			d.toasts.Show(u.ToastInfo, d.tr.SimulatorTextPasteRequired(), u.ToastOptions{
				Action: &u.ToastAction{Label: d.tr.SimulatorCopyTextToDevice(), OnClick: func() {
					if state.connection != conn {
						return
					}
					d.queueSimulator(state, simulatorCommand{
						method: "simulator.clipboard", input: c.SimulatorInput{Action: "copyText", Value: value}, report: true,
						callback: func(c.SimulatorResult) {
							conn.clipboardSeen = false
							d.toasts.Show(u.ToastInfo, d.tr.SimulatorTextPasteReady(), u.ToastOptions{})
						},
					})
				}},
			})
		}
	}
	d.queueSimulator(state, command)
}

func (d *desktop) simulatorToggleSetting(state *simulatorTabView, action string, current *bool) {
	id := state.selected
	next := current == nil || !*current
	value := "off"
	if next {
		value = "on"
	}
	d.queueSimulator(state, simulatorCommand{method: "simulator.input", input: c.SimulatorInput{Action: action, Value: value}, report: true, callback: func(c.SimulatorResult) {
		settings := state.settings[id]
		if action == "softwareKeyboard" {
			settings.keyboard = &next
		} else {
			settings.slow = &next
		}
		state.settings[id] = settings
	}})
}

func (d *desktop) simulatorAppearance(state *simulatorTabView, value string) {
	id := state.selected
	d.queueSimulator(state, simulatorCommand{method: "simulator.appearance", input: c.SimulatorInput{Value: value}, report: value != "", callback: func(result c.SimulatorResult) {
		settings := state.settings[id]
		settings.appearance = result.Value
		state.settings[id] = settings
	}})
}

func (d *desktop) simulatorEdit(state *simulatorTabView, action string) {
	id := state.selected
	if action == "paste" && state.clipboards[id] {
		d.simulatorInput(state, "pasteClipboard", mygo.Clipboard.ReadText())
		return
	}
	d.simulatorInput(state, "key", action)
	if (action == "copy" || action == "cut") && state.clipboards[id] {
		d.queueSimulator(state, simulatorCommand{method: "simulator.clipboard", input: c.SimulatorInput{Action: "read"}, report: true, callback: func(result c.SimulatorResult) {
			if state.clipboards[id] && result.Value != mygo.Clipboard.ReadText() {
				mygo.Clipboard.WriteText(result.Value)
			}
		}})
	}
}

// simulatorScreenshot saves the screen where Simulator saves its own
// screenshots, or, with saveAs, where the user chooses, and keeps it in the
// window's capture tray.
func (d *desktop) simulatorScreenshot(owner string, state *simulatorTabView, saveAs bool) {
	if state.shuttingDown || d.quitRequest != nil {
		return
	}
	id := state.selected
	if !saveAs {
		d.saveSimulatorScreenshot(state, c.SimulatorInput{Device: id, Owner: owner, Action: "default"})
		return
	}
	if state.screenshotPrompt {
		return
	}
	state.screenshotPrompt = true
	options := mygo.SaveDialogOptions{Parent: d.window, Title: d.tr.SimulatorScreenshotAs(), DefaultPath: "Simulator.png", Filters: []mygo.FileFilter{{Name: "PNG", Extensions: []string{"png"}}}}
	// Return from the input handler before AppKit presents the file sheet.
	d.runCloseWork(func() {
		path, err := mygo.Dialog.Save(options)
		mygo.RunOnMain(func() {
			state.screenshotPrompt = false
			if err != nil || path == "" || state.selected != id || state.closed || state.shuttingDown || d.quitRequest != nil {
				return
			}
			if !strings.EqualFold(filepath.Ext(path), ".png") {
				path += ".png"
			}
			d.saveSimulatorScreenshot(state, c.SimulatorInput{Device: id, Owner: owner, Path: path})
		})
	})
}

func (d *desktop) saveSimulatorScreenshot(state *simulatorTabView, input c.SimulatorInput) {
	input.Display = state.captureDisplay()
	screen, radius := state.screenInWindow()
	d.captures.Flash(screen, radius)
	for _, device := range state.devices {
		if device.ID == input.Device {
			input.Value = device.Name
		}
	}
	// simctl takes about half a second to write the file. The picture on
	// screen flies into the tray as soon as it is converted, and the file
	// joins it when written. The frame's planes are reused by the next
	// frame: copy them here and convert them off the main thread.
	frame, turns := state.liveFrame()
	d.window.Invalidate()
	client := d.client
	pending := ""
	d.runCloseWork(func() {
		livePortrait := false
		if live := turnClockwise(yuvPreview(frame, capturePreviewPixels), turns); live != nil {
			livePortrait = live.Bounds().Dy() >= live.Bounds().Dx()
			bitmap := n.NewBitmap(live)
			mygo.RunOnMain(func() {
				pending = d.captures.Add(u.CaptureItem{Kind: u.CaptureImage, Preview: bitmap, Origin: screen})
				d.window.Invalidate()
			})
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		var result c.SimulatorResult
		err := client.Request(ctx, "simulator.screenshot", input, &result)
		var preview *n.Bitmap
		if err == nil {
			preview, _ = u.LoadCapturePreview(result.Value, capturePreviewPixels)
		}
		// Runs after the pending card's Add: the main thread keeps order.
		mygo.RunOnMain(func() {
			switch {
			case err != nil:
				if pending != "" {
					d.captures.Remove(pending)
				}
				d.toasts.Show(u.ToastError, d.tr.SimulatorOperationFailed(err.Error()), u.ToastOptions{})
			case pending != "":
				// Keep the picture that flew in if the file is turned from it.
				if preview != nil && livePortrait != simulatorPortrait(preview) {
					preview = nil
				}
				d.captures.Resolve(pending, result.Value, preview)
			default:
				// The screen may have moved, or gone, while the file was written.
				origin, _ := state.screenInWindow()
				d.captures.Add(u.CaptureItem{Kind: u.CaptureImage, Path: result.Value, Preview: preview, Origin: origin})
			}
			d.window.Invalidate()
		})
	})
}

// liveFrame copies the frame on screen, and the quarter turns clockwise it
// shows at: nil for a device turning or folding, whose capture waits for
// its file instead. The frame is the application's picture, upright as it
// shows: the bezel turns around it, and a device turned further than its
// application turns the whole preview with it. A resting foldable shows
// the picture of the screen that faces the user. Main thread only.
func (s *simulatorTabView) liveFrame() (*n.YUVImage, int) {
	frame := s.shownFrame
	if s.bezel.duo {
		frame = s.duoCoverPicture.frame
		if s.screenLayout.duoInner {
			frame = s.duoInnerPicture.frame
		}
		if s.hingeDraft != nil {
			frame = nil
		}
	}
	if s.screenMotion.moving(time.Now()) || frame == nil || frame.recycled || frame.video == nil {
		return nil, 0
	}
	video := *frame.video
	for i, plane := range video.Planes {
		video.Planes[i] = bytes.Clone(plane)
	}
	return &video, s.paintedExtra
}

// turnClockwise turns img by quarter turns clockwise.
func turnClockwise(img *image.RGBA, quarters int) *image.RGBA {
	quarters &= 3
	if img == nil || quarters == 0 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if quarters%2 != 0 {
		out = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	for y := range h {
		for x := range w {
			tx, ty := x, y
			switch quarters {
			case 1:
				tx, ty = h-1-y, x
			case 2:
				tx, ty = w-1-x, h-1-y
			case 3:
				tx, ty = y, w-1-x
			}
			copy(out.Pix[out.PixOffset(tx, ty):out.PixOffset(tx, ty)+4], img.Pix[img.PixOffset(x, y):img.PixOffset(x, y)+4])
		}
	}
	return out
}

func simulatorPortrait(b *n.Bitmap) bool {
	w, h := b.Size()
	return h >= w
}

// yuvPreview samples a 4:2:0 picture down to at most size pixels on either side.
func yuvPreview(v *n.YUVImage, size int) *image.RGBA {
	if v == nil || v.Width <= 0 || v.Height <= 0 {
		return nil
	}
	scale := min(1, float64(size)/float64(max(v.Width, v.Height)))
	w, h := max(1, int(float64(v.Width)*scale)), max(1, int(float64(v.Height)*scale))
	kr, kb := .2126, .0722
	switch v.Matrix {
	case n.BT601:
		kr, kb = .299, .114
	case n.BT2020:
		kr, kb = .2627, .0593
	}
	clamp := func(f float64) uint8 { return uint8(min(255, max(0, f+.5))) }
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		sy := y * v.Height / h
		for x := range w {
			sx := x * v.Width / w
			luma := float64(v.Planes[0][sy*v.Strides[0]+sx])
			var cb, cr float64
			if v.Format == n.NV12 {
				at := sy/2*v.Strides[1] + sx/2*2
				cb, cr = float64(v.Planes[1][at]), float64(v.Planes[1][at+1])
			} else {
				cb, cr = float64(v.Planes[1][sy/2*v.Strides[1]+sx/2]), float64(v.Planes[2][sy/2*v.Strides[2]+sx/2])
			}
			cb, cr = cb-128, cr-128
			if !v.FullRange {
				luma, cb, cr = (luma-16)*255/219, cb*255/224, cr*255/224
			}
			r, b := luma+2*(1-kr)*cr, luma+2*(1-kb)*cb
			g := (luma - kr*r - kb*b) / (1 - kr - kb)
			i := img.PixOffset(x, y)
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = clamp(r), clamp(g), clamp(b), 255
		}
	}
	return img
}

// simulatorRecord stops the device's recording, or starts one saving where
// Simulator saves its own, or, with saveAs, where the user chooses.
func (d *desktop) simulatorRecord(owner string, state *simulatorTabView, saveAs bool) {
	if state.shuttingDown || d.quitRequest != nil {
		return
	}
	id := state.selected
	if state.recording[id] {
		d.finishSimulatorRecording(owner, state, id)
		return
	}
	if !saveAs {
		d.startSimulatorRecording(owner, state, id, "")
		return
	}
	if state.recordPrompt {
		return
	}
	state.recordPrompt = true
	// Simulator records QuickTime movies: an MP4 is converted from one.
	options := mygo.SaveDialogOptions{Parent: d.window, Title: d.tr.SimulatorRecordAs(), DefaultPath: "Simulator.mov", Filters: []mygo.FileFilter{{Name: "QuickTime Movie", Extensions: []string{"mov"}}, {Name: "MPEG-4", Extensions: []string{"mp4"}}}}
	// Return from the input handler before AppKit presents the file sheet.
	d.runCloseWork(func() {
		path, err := mygo.Dialog.Save(options)
		mygo.RunOnMain(func() {
			state.recordPrompt = false
			if err != nil || path == "" || state.selected != id || state.closed || state.shuttingDown || d.quitRequest != nil || state.recording[id] {
				return
			}
			if ext := strings.ToLower(filepath.Ext(path)); ext != ".mov" && ext != ".mp4" {
				path += ".mov"
			}
			d.startSimulatorRecording(owner, state, id, path)
		})
	})
}

// startSimulatorRecording records the device into path, or with no path
// where Simulator saves its own recordings.
func (d *desktop) startSimulatorRecording(owner string, state *simulatorTabView, id, path string) {
	state.recording[id] = true
	state.recordingStart[id] = true
	state.recordingMP4[id] = strings.EqualFold(filepath.Ext(path), ".mp4")
	input := c.SimulatorInput{Device: id, Owner: owner, Action: "start", Path: path, Display: state.captureDisplay()}
	state.recordingDisplay[id] = input.Display
	for _, device := range state.devices {
		if device.ID == id {
			input.Value = device.Name
		}
	}
	d.simulatorMedia(state, "simulator.record", input, func(_ c.SimulatorResult, err error) {
		delete(state.recordingStart, id)
		if err != nil {
			delete(state.recording, id)
			return
		}
		if !state.recording[id] {
			// The device stopped, or shut down, as the recording started:
			// its owner collects the video the Runtime saved.
			state.recording[id] = true
			d.finishSimulatorRecording(owner, state, id)
			return
		}
		// The request returns as simctl reports the recording started.
		state.recordingSince[id] = time.Now()
		if state.closed {
			d.finishSimulatorRecording(owner, state, id)
			return
		}
		// The foldable may have opened or closed as the recording started.
		d.followSimulatorRecordingDisplay(owner, state, id)
	})
}

// followSimulatorRecordingDisplay turns the device's recording to the
// screen of a foldable that faces the user, as soon as it does: simctl
// records one screen, and the one put away goes dark.
func (d *desktop) followSimulatorRecordingDisplay(owner string, state *simulatorTabView, id string) {
	display := state.captureDisplay()
	if display == "" || !state.recording[id] || state.recordingStart[id] || state.recordingDisplay[id] == display {
		return
	}
	previous := state.recordingDisplay[id]
	state.recordingDisplay[id] = display
	d.simulatorMedia(state, "simulator.record", c.SimulatorInput{Device: id, Owner: owner, Action: "display", Display: display}, func(_ c.SimulatorResult, err error) {
		// A turn that did not reach the Runtime is asked again.
		if err != nil && state.recordingDisplay[id] == display {
			state.recordingDisplay[id] = previous
		}
	})
}

func (d *desktop) simulatorImport(state *simulatorTabView) {
	id := state.selected
	options := mygo.OpenDialogOptions{Parent: d.window, Title: d.tr.SimulatorImport(), Multiple: true}
	d.runCloseWork(func() {
		paths, err := mygo.Dialog.Open(options)
		if err != nil || len(paths) == 0 {
			return
		}
		mygo.RunOnMain(func() {
			if state.selected == id && !state.closed && !state.shuttingDown && d.quitRequest == nil {
				d.importSimulatorFiles(id, paths)
			}
		})
	})
}

func (d *desktop) importSimulatorFiles(id string, paths []string) {
	client := d.client
	d.runCloseWork(func() {
		var failed error
		for _, path := range paths {
			ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
			var result c.SimulatorResult
			err := client.Request(ctx, "simulator.import", c.SimulatorInput{Device: id, Path: path}, &result)
			cancel()
			failed = errors.Join(failed, err)
		}
		if failed != nil {
			mygo.RunOnMain(func() {
				d.toasts.Show(u.ToastError, d.tr.SimulatorOperationFailed(failed.Error()), u.ToastOptions{})
				d.window.Invalidate()
			})
		}
	})
}

func (d *desktop) simulatorMedia(state *simulatorTabView, method string, input c.SimulatorInput, complete func(c.SimulatorResult, error)) {
	client := d.client
	if method == "simulator.record" && input.Action == "stop" {
		// A stop returns as the video is saved: converting or joining it
		// can take minutes, within the Runtime's bounds. A quit asks
		// whether to wait for it.
		d.simulatorSaving++
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
			defer cancel()
			var result c.SimulatorResult
			err := client.Request(ctx, method, input, &result)
			mygo.RunOnMain(func() {
				d.simulatorSaving--
				if complete != nil {
					complete(result, err)
				}
				if err != nil {
					d.toasts.Show(u.ToastError, d.tr.SimulatorOperationFailed(err.Error()), u.ToastOptions{})
				}
				d.window.Invalidate()
				d.resumeApplicationClose()
			})
		}()
		return
	}
	timeout := 45 * time.Second
	d.runCloseWork(func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		var result c.SimulatorResult
		err := client.Request(ctx, method, input, &result)
		mygo.RunOnMain(func() {
			if complete != nil {
				complete(result, err)
			}
			if err != nil {
				d.toasts.Show(u.ToastError, d.tr.SimulatorOperationFailed(err.Error()), u.ToastOptions{})
			}
			d.window.Invalidate()
		})
	})
}

// finishSimulatorRecording stops the device's recording. The screen on
// show flies into the capture tray as it stops, and the video joins it
// once exported.
func (d *desktop) finishSimulatorRecording(owner string, state *simulatorTabView, id string) {
	if !state.recording[id] || state.recordingStart[id] {
		return
	}
	since, mp4 := state.recordingSince[id], state.recordingMP4[id]
	delete(state.recording, id)
	delete(state.recordingSince, id)
	delete(state.recordingMP4, id)
	delete(state.recordingDisplay, id)
	item := u.CaptureItem{Kind: u.CaptureVideo}
	if !since.IsZero() {
		item.Duration = time.Since(since)
	}
	var frame *n.YUVImage
	turns := 0
	// A recording stopped as its view closes, or of a device not on show,
	// rises into the tray without a picture of the screen.
	if !state.closed && state.selected == id {
		item.Origin, _ = state.screenInWindow()
		frame, turns = state.liveFrame()
	}
	// The card flies in once its picture is converted, and the video
	// joins it when exported; an export that finished first comes with it.
	pending, stopped, saved := "", false, ""
	show := func(preview *n.Bitmap) {
		if stopped && saved == "" {
			return
		}
		item.Preview, item.Path = preview, saved
		pending = d.captures.Add(item)
		d.window.Invalidate()
	}
	if frame == nil {
		show(nil)
	} else {
		d.runCloseWork(func() {
			var bitmap *n.Bitmap
			if preview := turnClockwise(yuvPreview(frame, capturePreviewPixels), turns); preview != nil {
				bitmap = n.NewBitmap(preview)
			}
			mygo.RunOnMain(func() { show(bitmap) })
		})
	}
	d.simulatorMedia(state, "simulator.record", c.SimulatorInput{Device: id, Owner: owner, Action: "stop"}, func(result c.SimulatorResult, err error) {
		stopped = true
		if err == nil {
			saved = result.Value
		}
		if mp4 && saved != "" && !strings.EqualFold(filepath.Ext(saved), ".mp4") {
			d.toasts.Show(u.ToastWarning, d.tr.SimulatorRecordingKeptAsMovie(), u.ToastOptions{})
		}
		switch {
		case pending == "":
		case saved == "":
			d.captures.Remove(pending)
		default:
			d.captures.Resolve(pending, saved, nil)
		}
	})
}

func (d *desktop) closeSimulatorTab(tab *c.SimulatorTab) {
	state := d.simulatorView(tab)
	if state.closed {
		return
	}
	state.closed = true
	state.cancelRefresh()
	state.disconnect()
	d.worktreeWrites = append(d.worktreeWrites, viewWrite{
		worktreeID: tab.WorktreeID,
		transform: func(current *c.ChatView) (*c.ChatView, error) {
			return core.RemoveViewTab(current, tab.ID)
		},
		settled: func(err error) {
			if err != nil {
				state.closed = false
				d.reportWorktreeError(err, "worktree.errors.generic")
				return
			}
			d.releaseSimulatorView(tab.ID, state)
		},
	})
	d.flushWorktreeWrites()
}

func (d *desktop) releaseSimulatorView(tabID string, state *simulatorTabView) {
	if d.simulators[tabID] != state {
		return
	}
	delete(d.simulators, tabID)
	state.closed = true
	state.cancelRefresh()
	state.disconnect()
	// Pending recording starts retain this view until they can finish and
	// export. A reopened tab gets a different recording owner.
	for id := range state.recording {
		d.finishSimulatorRecording(state.recordingOwner, state, id)
	}
}

func (d *desktop) syncSimulatorClipboard(state *simulatorTabView, conn *simulatorConnection) {
	if !state.clipboards[conn.device] || conn.hidden.Load() || !d.window.IsVisible() || !d.window.IsFocused() {
		conn.clipboardSeen = false
		return
	}
	if conn.clipboardPending {
		return
	}
	host := mygo.Clipboard.ReadText()
	if conn.clipboardSeen && host != conn.hostText {
		// The host side changed: send it without reading the device first.
		select {
		case conn.commands <- simulatorCommand{
			method: "simulator.clipboard", input: c.SimulatorInput{Device: conn.device, Owner: conn.owner, Action: "write", Value: host}, report: true,
			settle:   func() { conn.clipboardPending = false },
			callback: func(c.SimulatorResult) { conn.guestText = host },
		}:
			conn.hostText, conn.clipboardPending = host, true
		default:
		}
		return
	}
	// Reading the device starts a simctl process. Poll it briskly only while
	// the user is working in the simulator, where an in-app copy happens.
	conn.clipboardTicks++
	if conn.clipboardSeen && conn.clipboardTicks%4 != 0 && time.Since(conn.lastInput) > 3*time.Second {
		return
	}
	select {
	case conn.commands <- simulatorCommand{
		method: "simulator.clipboard", input: c.SimulatorInput{Device: conn.device, Owner: conn.owner, Action: "read"},
		settle: func() { conn.clipboardPending = false },
		callback: func(result c.SimulatorResult) {
			if !state.clipboards[conn.device] || !d.window.IsFocused() || !d.window.IsVisible() {
				return
			}
			guest := result.Value
			current := mygo.Clipboard.ReadText()
			if conn.clipboardSeen {
				switch {
				case current != conn.hostText:
					text := current
					conn.clipboardPending = d.queueSimulator(state, simulatorCommand{
						method: "simulator.clipboard", input: c.SimulatorInput{Action: "write", Value: text}, report: true,
						settle:   func() { conn.clipboardPending = false },
						callback: func(c.SimulatorResult) { conn.guestText = text },
					})
				case current == host && guest != conn.guestText && guest != current:
					mygo.Clipboard.WriteText(guest)
					current = guest
				}
			}
			conn.hostText, conn.guestText, conn.clipboardSeen = current, guest, true
		},
	}:
		conn.clipboardPending = true
	default:
	}
}

// simulatorRecordingPulse is how long a recording screen's light takes to
// swell and settle again.
const simulatorRecordingPulse = 2 * time.Second

// simulatorRecordingGlow is how strongly a screen recording for elapsed
// lights its bezel: breathing between dim and full, or steady at full when
// the desktop asks for less motion.
func simulatorRecordingGlow(p *n.Painter, elapsed time.Duration) float32 {
	if p.Preferences().ReduceMotion {
		return 1
	}
	// A lower rate would have the display refresh as slowly, and hold the
	// screen's stream back to it while recording.
	p.AnimationFrameRate(simulatorPreviewFPS)
	phase := float64(elapsed%simulatorRecordingPulse) / float64(simulatorRecordingPulse)
	return float32(.825 - .175*math.Cos(2*math.Pi*phase))
}

// simulatorStopRecordingButton stops the device's recording, and shows how
// long it has run: from when simctl reports it started, held until then.
func (d *desktop) simulatorStopRecordingButton(ctx *n.Context, state *simulatorTabView, label string) n.Element {
	t := d.theme
	since, started := state.recordingSince[state.selected]
	elapsed := time.Duration(0)
	if started {
		elapsed = max(0, ctx.Now().Sub(since))
		ctx.After(time.Second - elapsed%time.Second)
	}
	button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Disabled: !started, Children: func() {
		n.Icon(ctx, icons.Filled("StopIcon")).Size(14, 14).TextColor(t.Tokens.Color("destructive"))
		n.Text(ctx, u.FormatMediaTime(elapsed)).FontFeatures("tnum")
	}}).PaddingX(8).FocusRingOffset(-2)
	return t.Tooltip(ctx, button, label)
}

// captureDisplay is the display a screenshot or recording captures: for a
// foldable, the one lit as the device stands; none for a device of one.
// A recording keeps to it as the device folds.
func (s *simulatorTabView) captureDisplay() string {
	if !s.bezel.duo {
		return ""
	}
	return s.duoDisplay.geometry.DisplayID
}
