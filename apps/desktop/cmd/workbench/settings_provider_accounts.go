package main

import (
	"context"
	"errors"
	"math"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type providerAccountsView struct {
	values     []c.ProviderAccountState
	rows       map[string]*providerAccountRow
	loading    bool
	reload     bool // The accounts changed while they were being read.
	subscribed bool
	err        error
}

// providerSignIn is a sign-in in progress, on this computer or an SSH host.
type providerSignIn struct {
	login, active, cancelling bool
	prompt, input             string
	secret                    bool // What the sign-in asks for must not be shown.
	outputOpen                bool // The sign-in's own output is shown.
	answered                  bool // The person has sent the sign-in an answer.
}

type providerAccountRow struct {
	providerSignIn
	busy                 bool
	revealed             map[string]bool
	menus                map[string]*u.ContextMenuState
	renaming, renameText string                           // The account being renamed and its new name.
	arranged             []c.ProviderAccountRotationEntry // The order being saved.
	heights              map[string]float32               // The height of each account's card.
	sorting              string                           // The account its keyboard handle moves, "" for none.
	adding, apiKey       bool                             // The dialog adding a Pi account is open.
	backend              string
	remove               *c.ProviderManagedAccountSummary
	removeOpen           bool
	dialog, addDialog    u.DialogState
	err                  error
}

func (d *desktop) loadProviderAccounts() {
	view := &d.settings.providers.accounts
	if !view.subscribed {
		// The Runtime moves the default account on its own when one reaches
		// its limit and switching is automatic.
		view.subscribed = true
		d.client.Subscribe(func(event c.RuntimeEventEnvelope) {
			if event.Event.Type == "provider.accounts.changed" {
				mygo.RunOnMain(d.loadProviderAccounts)
			}
		})
	}
	if view.loading {
		// What changed may be missing from the list being read.
		view.reload = true
		return
	}
	view.loading, view.reload = true, false
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		values, err := d.client.ListHostProviderAccounts(ctx, c.ExecutionHost{Kind: "local"})
		mygo.RunOnMain(func() {
			view.loading, view.err = false, err
			if err == nil {
				view.values = values
				for _, chat := range d.chat.views {
					chat.configuration.accountLoaded = time.Time{}
				}
			}
			if view.reload {
				d.loadProviderAccounts()
			}
			d.window.Invalidate()
		})
	}()
}

// rereadSharedLogin looks again at the accounts of the open Provider page if they
// share the CLI's own sign-in, which the person changes outside Hearth.
func (d *desktop) rereadSharedLogin() {
	s := &d.settings.providers
	if !d.settings.open || d.settings.section != "providers" {
		return
	}
	if slices.ContainsFunc(s.accounts.values, func(state c.ProviderAccountState) bool {
		return state.ProviderInstanceID == s.selected && c.ProviderSharesLogin(state.Provider)
	}) {
		d.loadProviderAccounts()
	}
}

func (d *desktop) applyProviderAccount(state *c.ProviderAccountState) {
	if state == nil {
		return
	}
	view := &d.settings.providers.accounts
	index := slices.IndexFunc(view.values, func(value c.ProviderAccountState) bool { return value.ProviderInstanceID == state.ProviderInstanceID })
	if index < 0 {
		view.values = append(view.values, *state)
	} else {
		view.values[index] = *state
	}
	if state.Provider == "claude" {
		mcp := &d.settings.mcp
		if inventory, ok := mcp.inventory[state.ProviderInstanceID]; ok {
			inventory.AccountConnectors = nil
			inventory.AccountConnectorsUnavailable = false
			mcp.inventory[state.ProviderInstanceID] = inventory
		}
		mcp.inventoryRevision++
		mcp.dirty = true
	}
	for _, chat := range d.chat.views {
		chat.configuration.accountLoaded = time.Time{}
		chat.invalidateSessionAccess()
	}
}

// providerAccountState returns the accounts of one Provider instance, loading
// them on first use.
func (d *desktop) providerAccountState(id string) (c.ProviderAccountState, bool) {
	view := &d.settings.providers.accounts
	if view.values == nil && view.err == nil {
		d.loadProviderAccounts()
	}
	index := slices.IndexFunc(view.values, func(value c.ProviderAccountState) bool { return value.ProviderInstanceID == id })
	if index < 0 {
		return c.ProviderAccountState{}, false
	}
	return view.values[index], true
}

func (d *desktop) providerAccountRowFor(id string) *providerAccountRow {
	view := &d.settings.providers.accounts
	if view.rows == nil {
		view.rows = make(map[string]*providerAccountRow)
	}
	row := view.rows[id]
	if row == nil {
		row = &providerAccountRow{revealed: make(map[string]bool)}
		view.rows[id] = row
	}
	return row
}

// menu is the actions menu of the account key names.
func (row *providerAccountRow) menu(key string) *u.ContextMenuState {
	if row.menus == nil {
		row.menus = map[string]*u.ContextMenuState{}
	}
	menu := row.menus[key]
	if menu == nil {
		menu = &u.ContextMenuState{Width: 220, AlignEnd: true}
		row.menus[key] = menu
	}
	return menu
}

// providerAccountAddButton starts adding an account to an instance.
func (d *desktop) providerAccountAddButton(ctx *n.Context, state c.ProviderAccountState, row *providerAccountRow) {
	label := d.tr.SettingsProviderAccountsAdd()
	if c.ProviderSharesLogin(state.Provider) {
		// The account signed in to now is the one to add.
		if state.ActiveAccountID != nil {
			return
		}
		label = d.tr.SettingsProviderAccountsSharedSave()
	}
	if !d.theme.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Size: "sm", Disabled: row.busy || row.adding, InlineStart: true, Children: func() {
		n.Icon(ctx, icons.Get("Add01Icon", false)).Size(14, 14).AccessHidden(true)
		n.Text(ctx, label)
	}}).Shrink(0).Clicked() {
		return
	}
	if state.Provider == "pi" {
		// Pi signs in to one model provider at a time.
		row.adding, row.backend, row.apiKey, row.err = true, "", false, nil
		return
	}
	add := c.ProviderAccountAddInput{ProviderInstanceID: state.ProviderInstanceID}
	if c.ProviderSharesLogin(state.Provider) {
		d.mutateProviderAccount(row, func(ctx context.Context) (*c.ProviderAccountState, error) {
			result, err := d.client.AddProviderAccount(ctx, add)
			if err != nil {
				return nil, err
			}
			return result.State, nil
		})
		return
	}
	d.startProviderAccountLogin(row, add, "")
}

func (d *desktop) providerAccountsGroup(ctx *n.Context, config c.ProviderSettingsConfig, state c.ProviderAccountState, row *providerAccountRow) {
	tr, t := d.tr, d.theme
	instance := state.ProviderInstanceID
	quota := c.ProviderReportsUsage(state.Provider) && len(state.Accounts) > 0
	group := n.Column(ctx).FillWidth().Padding(16).Gap(providerAccountGap)
	group.Children(func() {
		if state.Provider == "pi" {
			d.providerAccountAddDialog(ctx.Key("add"), instance, row)
		}
		if row.err != nil && !row.adding {
			d.providerAccountError(ctx, row.err)
		}
		if row.login && !row.adding {
			d.providerAccountLoginControls(ctx.Key("login"), state.Provider, instance, c.ExecutionHost{Kind: "local"}, &row.providerSignIn, row.fail)
		}
		shared := c.ProviderSharesLogin(state.Provider)
		if shared {
			n.Text(ctx, tr.SettingsProviderAccountsSharedDescription()).FillWidth().Wrap().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
		} else {
			n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Center).Children(func() {
				n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
					n.Text(ctx, tr.SettingsProviderAccountsAutomatic())
					n.Text(ctx, tr.SettingsProviderAccountsAutomaticDescription()).FillWidth().Wrap().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				})
				automatic := config.AccountSwitching == c.ProviderAccountSwitchingAutomatic
				if t.Switch(ctx, &automatic, u.SwitchOptions{Label: tr.SettingsProviderAccountsAutomatic(), Disabled: d.providerCard(instance).saving}).Shrink(0).Changed() {
					mode := c.ProviderAccountSwitchingManual
					if automatic {
						mode = c.ProviderAccountSwitchingAutomatic
					}
					d.saveProviderConfig(instance, "accountSwitching", mode)
				}
			})
		}
		// Cards slide within the list, which moves as one with what is above it.
		list := n.Column(ctx.Key("rotation")).FillWidth().Gap(providerAccountGap)
		rotation := providerAccountRotation(state)
		if !shared {
			rotation = d.providerAccountOrder(group, list, row, instance, rotation)
		}
		names := d.providerAccountNames(state.Accounts)
		list.Children(func() {
			for index, entry := range rotation {
				key := ""
				if entry.AccountID != nil {
					key = *entry.AccountID
				}
				place := providerAccountPlace{entry: entry, index: index, count: len(rotation), rotation: rotation}
				if key == "" {
					if shared && state.ActiveAccountID != nil {
						// The CLI's own sign-in is the account in use.
						continue
					}
					systemLabel := tr.SettingsProviderAccountsUnknownStatus()
					if state.SystemDefault.Label != nil {
						systemLabel = *state.SystemDefault.Label
					} else if len(state.SystemDefault.Backends) > 0 {
						systemLabel = strings.Join(state.SystemDefault.Backends, ", ")
					}
					d.providerAccountChoice(ctx.Key("system"), row, instance, "", tr.SettingsProviderAccountsSystemDefault(), tr.SettingsProviderAccountsSystemDefault(), state.SystemDefault.Email, systemLabel, state.ActiveAccountID == nil, nil, place, quota, shared)
					continue
				}
				index := slices.IndexFunc(state.Accounts, func(account c.ProviderManagedAccountSummary) bool { return account.AccountID == key })
				if index < 0 {
					continue
				}
				account := state.Accounts[index]
				detail := tr.SettingsProviderAccountsUnknownStatus()
				if parsed, err := time.Parse(time.RFC3339, account.LastAuthenticatedAt); err == nil {
					detail = tr.SettingsProviderAccountsLastAuthenticated(parsed.Local().Format("2006-01-02 15:04"))
				}
				if account.AuthStatus == "reauthentication_required" {
					detail = tr.ChatComposerAccountNeedsSignIn()
				}
				if account.WorkspaceName != nil {
					detail = *account.WorkspaceName + " · " + detail
				} else if account.OrganizationName != nil {
					detail = *account.OrganizationName + " · " + detail
				} else if len(account.Backends) > 0 && account.Email != "" {
					detail = strings.Join(account.Backends, ", ") + " · " + detail
				}
				title := ""
				if account.Name != nil {
					title = *account.Name
				}
				var email *string
				if account.Email != "" {
					email = &account.Email
				} else {
					// Without an email the account is known by the name its
					// pickers give it.
					title = names[index].name
				}
				d.providerAccountChoice(ctx.Key(account.AccountID), row, instance, account.AccountID, title, names[index].label, email, detail, state.ActiveAccountID != nil && *state.ActiveAccountID == account.AccountID, &account, place, quota, shared)
			}
		})
		d.providerAccountRemoveDialog(ctx.Key("remove"), instance, row)
	})
}

// providerAccountRotation lists an instance's accounts in the order switching
// tries them, the Provider's own sign-in included.
func providerAccountRotation(state c.ProviderAccountState) []c.ProviderAccountRotationEntry {
	if len(state.Rotation) > 0 {
		return state.Rotation
	}
	rotation := []c.ProviderAccountRotationEntry{{}}
	for _, account := range state.Accounts {
		id := account.AccountID
		rotation = append(rotation, c.ProviderAccountRotationEntry{AccountID: &id})
	}
	return rotation
}

// providerAccountPlace is an account's place in its instance's rotation.
type providerAccountPlace struct {
	entry        c.ProviderAccountRotationEntry
	index, count int
	rotation     []c.ProviderAccountRotationEntry
}

// arrangement is the rotation with change applied to a copy of it.
func (p providerAccountPlace) arrangement(change func([]c.ProviderAccountArrangement)) []c.ProviderAccountArrangement {
	entries := make([]c.ProviderAccountArrangement, len(p.rotation))
	for i, entry := range p.rotation {
		entries[i] = c.ProviderAccountArrangement{AccountID: entry.AccountID, Paused: entry.Paused}
	}
	change(entries)
	return entries
}

func (d *desktop) arrangeProviderAccounts(row *providerAccountRow, instance string, entries []c.ProviderAccountArrangement) {
	d.mutateProviderAccount(row, func(ctx context.Context) (*c.ProviderAccountState, error) {
		return d.client.ArrangeHostProviderAccounts(ctx, c.ExecutionHost{Kind: "local"}, c.ProviderAccountRotationInput{ProviderInstanceID: instance, Entries: entries})
	})
}

func (d *desktop) providerAccountError(ctx *n.Context, err error) {
	var timeout providerAccountLoginTimeout
	if errors.As(err, &timeout) {
		d.failureNotice(ctx, "", i18n.UserMessage{Text: d.tr.SettingsProviderAccountsLoginTimedOut()})
	} else {
		d.errorNotice(ctx, err, "userErrors.settings")
	}
}

// providerAccountAddDialog adds a Pi account: it asks how to sign in, then
// shows the sign-in until it ends. A failed one returns to what was entered.
func (d *desktop) providerAccountAddDialog(ctx *n.Context, instance string, row *providerAccountRow) {
	t, tr := d.theme, d.tr
	open, title := row.adding, tr.SettingsProviderAccountsAdd()
	options := u.DialogOptions{Title: title, CloseLabel: tr.CommonCancel(), HideCloseButton: row.login, Width: 440,
		// A running sign-in ends with its own Cancel.
		AllowDismiss: func(u.DialogDismissReason) bool { return !row.login }}
	t.DialogContent(ctx, &row.addDialog, &row.adding, options, func(n.Element) {
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, title) })
		if row.login {
			if row.err != nil {
				d.providerAccountError(ctx, row.err)
			}
			d.providerAccountLoginControls(ctx.Key("login"), "pi", instance, c.ExecutionHost{Kind: "local"}, &row.providerSignIn, row.fail)
			return
		}
		add, submitted := d.accountBackendFields(ctx.Key("backend"), &row.backend, &row.apiKey, row.busy)
		if row.err != nil {
			d.providerAccountError(ctx, row.err)
		}
		t.DialogFooter(ctx).Children(func() {
			t.DialogClose(ctx, &row.adding, options, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: row.busy})
			if t.Button(ctx, u.ButtonOptions{Label: tr.SettingsProviderAccountsSignIn(), Disabled: row.busy || add == nil}).Clicked() {
				submitted = true
			}
		})
		if submitted && add != nil && !row.busy {
			add.ProviderInstanceID = instance
			d.startProviderAccountLogin(row, *add, "")
		}
	})
	if open && !row.adding {
		row.err = nil // It belonged to the sign-in just given up.
	}
}

// accountBackendFields asks which model provider a Pi account signs in to, and
// whether with an API key. It returns the sign-in once the answers allow one,
// and whether the person submitted it from the keyboard.
func (d *desktop) accountBackendFields(ctx *n.Context, text *string, apiKey *bool, busy bool) (add *c.ProviderAccountAddInput, submitted bool) {
	t, tr := d.theme, d.tr
	t.FieldGroup(ctx).Children(func() {
		n.Column(ctx).FillWidth().Gap(6).Children(func() {
			backend := strings.TrimSpace(*text)
			valid := c.ValidProviderAccountBackend(backend)
			label := t.FieldLabel(ctx, tr.SettingsProviderAccountsBackend(), u.LabelOptions{})
			input := t.Input(ctx, text, u.FieldOptions{Label: tr.SettingsProviderAccountsBackend(), Placeholder: "anthropic", Disabled: busy, Invalid: backend != "" && !valid}).FillWidth().AutoFocus().LabelledBy(label)
			submitted = input.Submitted()
			if valid {
				add = &c.ProviderAccountAddInput{Backend: backend}
			}
		})
		n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Center).Children(func() {
			label := t.FieldLabel(ctx, tr.SettingsProviderAccountsApiKey(), u.LabelOptions{}).Grow(1).MinWidth(0)
			t.Switch(ctx, apiKey, u.SwitchOptions{Label: tr.SettingsProviderAccountsApiKey(), Disabled: busy}).Shrink(0).LabelledBy(label)
		})
	})
	if add != nil {
		add.APIKey = *apiKey
	}
	return add, submitted
}

// providerAccountGap is the space between an instance's account cards.
const providerAccountGap float32 = 12

// providerAccountDrag is an account being dragged to another place in its
// instance's rotation, "" for the Provider's own sign-in.
type providerAccountDrag struct{ instance, account string }

func providerAccountEntryKey(entry c.ProviderAccountRotationEntry) string {
	if entry.AccountID == nil {
		return ""
	}
	return *entry.AccountID
}

// providerAccountOrder is the order the cards show in: with the account
// being dragged over group where letting go would put it, and with a new
// order from when it is let go until the Runtime has it.
func (d *desktop) providerAccountOrder(group, list n.Element, row *providerAccountRow, instance string, rotation []c.ProviderAccountRotationEntry) []c.ProviderAccountRotationEntry {
	drag, over := n.DragOver[providerAccountDrag](group)
	dropped, drop := n.Drop[providerAccountDrag](group)
	if row.busy {
		if row.arranged != nil {
			return row.arranged
		}
		return rotation
	}
	row.arranged = nil
	if drop {
		drag = dropped
	}
	if !over && !drop || drag.instance != instance {
		return rotation
	}
	from := slices.IndexFunc(rotation, func(entry c.ProviderAccountRotationEntry) bool { return providerAccountEntryKey(entry) == drag.account })
	if from < 0 {
		return rotation
	}
	heights := make([]float32, len(rotation))
	for i, entry := range rotation {
		heights[i] = row.heights[providerAccountEntryKey(entry)]
	}
	x, y, _ := group.PointerPosition()
	_, y = group.LocalToWindow(x, y)
	to := providerAccountSlot(heights, from, y-list.Bounds().Y)
	if to == from {
		return rotation
	}
	moved := moveProviderAccount(rotation, from, to)
	if drop {
		d.reorderProviderAccounts(row, instance, moved)
	}
	return moved
}

// providerAccountSlot is the place whose card would be centered nearest to y,
// from the top of the list, if the card at from were there. It does not
// depend on where the cards are now, so making room never changes it.
func providerAccountSlot(heights []float32, from int, y float32) int {
	slot, nearest, top := from, float32(math.MaxFloat32), float32(0)
	for to := range heights {
		if distance := float32(math.Abs(float64(top + heights[from]/2 - y))); distance < nearest {
			slot, nearest = to, distance
		}
		// The card that would be above the next place.
		above := to
		if to >= from {
			above++
		}
		if above < len(heights) {
			top += heights[above] + providerAccountGap
		}
	}
	return slot
}

// moveProviderAccount is rotation with the entry at from placed at to.
func moveProviderAccount(rotation []c.ProviderAccountRotationEntry, from, to int) []c.ProviderAccountRotationEntry {
	entry := rotation[from]
	return slices.Insert(slices.Delete(slices.Clone(rotation), from, from+1), to, entry)
}

// reorderProviderAccounts saves a new order and shows it meanwhile.
func (d *desktop) reorderProviderAccounts(row *providerAccountRow, instance string, rotation []c.ProviderAccountRotationEntry) {
	row.arranged = rotation
	d.arrangeProviderAccounts(row, instance, providerAccountPlace{rotation: rotation}.arrangement(func([]c.ProviderAccountArrangement) {}))
}

// providerAccountHandle moves an account's card within the order, by dragging or
// with the arrow keys.
func (d *desktop) providerAccountHandle(ctx *n.Context, card n.Element, row *providerAccountRow, instance, key, name string, place providerAccountPlace) {
	tr, t := d.tr, d.theme
	sortKey := "account:" + key
	label := tr.SettingsProviderAccountsReorder()
	handle := d.settingButton(ctx.Key("reorder"), u.ButtonOptions{Label: label, Variant: u.ButtonToggle, Size: "icon", Selected: row.sorting == sortKey, Disabled: place.count < 2, Children: func() {
		n.Icon(ctx, icons.Get("DragDropVerticalIcon", false)).Size(16, 16).AccessHidden(true)
	}}).Shrink(0).TextColor(t.Tokens.Color("muted-foreground")).Drag(providerAccountDrag{instance, key})
	u.DragCursor(handle)
	bounds, grip := card.Bounds(), handle.Bounds()
	handle.DragPreview(bounds, func(p *n.Painter, preview n.Rect) {
		// Reordering is vertical, so the preview stays aligned with the
		// list, as a short card around the grip that was picked up.
		top := preview.Y + grip.Y - bounds.Y + grip.H/2
		preview.X = bounds.X
		preview.Y, preview.H = top-22, 44
		d.drawProviderAccountDragPreview(p, preview, grip.X-bounds.X, name)
	})
	if handle.Dragging() {
		card.Opacity(.4)
	}
	if handle.Clicked() || handle.Focused() && handle.Shortcut(0, n.KeySpace) {
		if row.sorting == sortKey {
			row.sorting = ""
		} else {
			row.sorting = sortKey
			handle.Focus()
		}
	}
	t.Tooltip(ctx, handle, label)
	if row.sorting == sortKey && handle.Focused() && !row.busy {
		switch {
		case handle.Shortcut(0, n.KeyEscape), handle.Shortcut(0, n.KeyEnter):
			row.sorting = ""
		case handle.Shortcut(0, n.KeyUp) && place.index > 0:
			d.reorderProviderAccounts(row, instance, moveProviderAccount(place.rotation, place.index, place.index-1))
		case handle.Shortcut(0, n.KeyDown) && place.index < place.count-1:
			d.reorderProviderAccounts(row, instance, moveProviderAccount(place.rotation, place.index, place.index+1))
		}
	}
}

// providerAccountChoice is the card of one account. The accounts of a shared
// sign-in have no order and are switched only by the person.
func (d *desktop) providerAccountChoice(ctx *n.Context, row *providerAccountRow, instance, key, title, name string, email *string, detail string, active bool, managed *c.ProviderManagedAccountSummary, place providerAccountPlace, quota, shared bool) {
	tr, t := d.tr, d.theme
	activeLabel, useLabel, start := tr.SettingsProviderAccountsActive(), tr.SettingsProviderAccountsUse(), float32(4)
	if shared {
		activeLabel, useLabel, start = tr.SettingsProviderAccountsSharedActive(), tr.SettingsProviderAccountsSharedUse(), 12
	}
	card := n.Row(ctx).FillWidth().MinWidth(0).Padding(10, 12, 10, start).Radius(u.RadiusMD).Border(1, t.Tokens.Color("edge")).AlignItems(n.Center).Gap(4)
	// Cards slide to their new places as one is dragged past them, and as
	// the order otherwise changes.
	slide := t.Tokens.Animation("motion-slow", "easing-standard")
	card.Transition(n.ElementTransition{Position: true, Animation: &slide})
	if row.heights == nil {
		row.heights = make(map[string]float32)
	}
	row.heights[key] = card.Bounds().H
	card.Children(func() {
		if !shared {
			d.providerAccountHandle(ctx, card, row, instance, key, name, place)
		}
		reveal := func() n.Element {
			revealed := row.revealed[key]
			element := d.providerAccountReveal(ctx.Key("email"), *email, &revealed)
			row.revealed[key] = revealed
			return element
		}
		n.Column(ctx).MinWidth(0).Grow(1).Margin(0, 12, 0, 0).Children(func() {
			n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.Center).Gap(8).Children(func() {
				if row.renaming == key && managed != nil {
					input := t.Input(ctx, &row.renameText, u.FieldOptions{Label: tr.SettingsProviderAccountsName(), Placeholder: tr.SettingsProviderAccountsName(), Disabled: row.busy}).Grow(1).AutoFocus()
					if input.Submitted() || input.FocusLeft() {
						d.renameProviderAccount(row, instance, managed, row.renameText)
					}
					return
				}
				if title != "" {
					n.Text(ctx, title).MinWidth(0).SingleLine()
				} else if email != nil {
					reveal()
				}
				if active {
					t.Badge(ctx, u.BadgeOptions{Variant: u.ButtonSecondary, InlineStart: true, Children: func() {
						n.Icon(ctx, icons.Get("CheckmarkCircle02Icon", false)).Size(12, 12).AccessHidden(true)
						n.Text(ctx, activeLabel).SingleLine().FontWeight(400)
					}})
				}
				if place.entry.Paused {
					t.Badge(ctx, u.BadgeOptions{Variant: u.ButtonOutline, Children: func() {
						n.Text(ctx, tr.SettingsProviderAccountsManualOnly()).SingleLine().FontWeight(400)
					}})
				}
				if until := place.entry.CooldownUntil; until != nil {
					if parsed, err := time.Parse(time.RFC3339Nano, *until); err == nil {
						t.Badge(ctx, u.BadgeOptions{Variant: u.ButtonOutline, Children: func() {
							n.Text(ctx, tr.SettingsProviderAccountsCooldown(providerAccountTime(parsed))).SingleLine().FontWeight(400).FontFeatures("tnum")
						}})
					}
				}
			})
			if title != "" && email != nil {
				// On its own line the toggle keeps its natural width at the start.
				reveal().AlignSelf(n.Start)
			} else {
				n.Text(ctx, detail).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
			}
		})
		if quota {
			var account *string
			if key != "" {
				account = &key
			}
			d.providerAccountQuota(ctx.Key("quota"), instance, account)
		}
		// The default keeps the button's room, so the quotas of all cards
		// line up.
		use := t.Button(ctx, u.ButtonOptions{Label: useLabel, Variant: u.ButtonGhost, Disabled: row.busy}).Shrink(0)
		if active {
			use.Opacity(0).IgnoreInput(true).AccessHidden(true)
		} else if use.Clicked() {
			var accountID *string
			if key != "" {
				accountID = &key
			}
			d.mutateProviderAccount(row, func(ctx context.Context) (*c.ProviderAccountState, error) {
				return d.client.SelectProviderAccount(ctx, c.ProviderAccountSelectionInput{ProviderInstanceID: instance, AccountID: accountID})
			})
		}
		if shared && managed == nil {
			return
		}
		trigger := t.Button(ctx.Key("more"), u.ButtonOptions{Label: tr.SettingsProviderAccountsMoreActions(), Variant: u.ButtonGhost, Size: "icon", Disabled: row.busy, Children: func() {
			n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(16, 16).AccessHidden(true)
		}}).Shrink(0)
		menu := row.menu(key)
		autoSwitch := !place.entry.Paused
		actions := []u.ContextMenuAction{}
		if !shared {
			actions = append(actions, u.ContextMenuAction{ID: "auto-switch", Label: tr.SettingsProviderAccountsAutoSwitch(), Icon: "RefreshIcon", Checked: &autoSwitch})
		}
		if managed != nil {
			actions = append(actions, u.ContextMenuAction{ID: "rename", Label: tr.SettingsProviderAccountsRename(), Icon: "PencilEdit02Icon"})
			if !shared {
				actions = append(actions, u.ContextMenuAction{ID: "reauthenticate", Label: tr.SettingsProviderAccountsReauthenticate(), Icon: "Login03Icon"})
			}
			actions = append(actions,
				u.ContextMenuAction{},
				u.ContextMenuAction{ID: "remove", Label: tr.SettingsProviderAccountsRemove(), Icon: "Delete02Icon", Destructive: true})
		}
		switch t.ContextMenu(ctx, menu, trigger, actions) {
		case "auto-switch":
			d.arrangeProviderAccounts(row, instance, place.arrangement(func(entries []c.ProviderAccountArrangement) {
				entries[place.index].Paused = !entries[place.index].Paused
			}))
		case "rename":
			// A name the account got from its sign-in is not one to save.
			row.renaming, row.renameText = key, ""
			if managed.Name != nil {
				row.renameText = *managed.Name
			}
		case "reauthenticate":
			d.startProviderAccountLogin(row, c.ProviderAccountAddInput{ProviderInstanceID: instance}, key)
		case "remove":
			row.remove, row.removeOpen = managed, true
		}
	})
}

func (d *desktop) mutateProviderAccount(row *providerAccountRow, action func(context.Context) (*c.ProviderAccountState, error)) {
	row.busy, row.err = true, nil
	d.runCloseWork(func() {
		state, err := action(context.Background())
		mygo.RunOnMain(func() {
			row.busy, row.err = false, err
			d.applyProviderAccount(state)
			d.window.Invalidate()
		})
	})
}

type providerAccountLoginTimeout struct{}

func (providerAccountLoginTimeout) Error() string { return "Provider sign-in timed out" }

// startedProviderSignIn keeps answers off the screen until the sign-in says
// they can be shown.
func startedProviderSignIn() providerSignIn { return providerSignIn{login: true, secret: true} }

// startProviderAccountLogin adds an account, or signs the account reauthenticate
// names in again.
func (d *desktop) startProviderAccountLogin(row *providerAccountRow, add c.ProviderAccountAddInput, reauthenticate string) {
	row.providerSignIn = startedProviderSignIn()
	request := c.ProviderAccountMutationInput{ProviderInstanceID: add.ProviderInstanceID}
	row.busy, row.err = true, nil
	// A sign-in waits on the person, so quitting does not wait for it: the
	// Runtime ends the sign-in when it shuts down, and keeps the previous
	// credentials.
	go func() {
		state, err := d.signInProviderAccount(row, request, add, reauthenticate)
		mygo.RunOnMain(func() {
			row.busy, row.err = false, err
			if err == nil {
				row.adding = false
			}
			d.applyProviderAccount(state)
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) signInProviderAccount(row *providerAccountRow, request c.ProviderAccountMutationInput, add c.ProviderAccountAddInput, reauthenticate string) (*c.ProviderAccountState, error) {
	ctx := context.Background()
	progress, stop := context.WithCancel(ctx)
	defer stop()
	go d.pollProviderAccountLogin(progress, request, row)
	var result *c.ProviderAccountLoginResult
	var err error
	if reauthenticate == "" {
		result, err = d.client.AddProviderAccount(ctx, add)
	} else {
		result, err = d.client.ReauthenticateProviderAccount(ctx, c.ProviderAccountTargetInput{ProviderInstanceID: add.ProviderInstanceID, AccountID: reauthenticate})
	}
	stop()
	mygo.RunOnMain(func() {
		row.providerSignIn = providerSignIn{}
	})
	if err != nil {
		return nil, err
	}
	if result.Status == "timed_out" {
		return nil, providerAccountLoginTimeout{}
	}
	return result.State, nil
}

// renameProviderAccount names an account; an empty name returns it to the
// name its sign-in gives it.
func (d *desktop) renameProviderAccount(row *providerAccountRow, instance string, account *c.ProviderManagedAccountSummary, text string) {
	row.renaming = ""
	var name *string
	if trimmed := strings.TrimSpace(text); trimmed != "" {
		name = &trimmed
	}
	if name == nil && account.Name == nil || name != nil && account.Name != nil && *name == *account.Name {
		return
	}
	d.mutateProviderAccount(row, func(ctx context.Context) (*c.ProviderAccountState, error) {
		return d.client.RenameHostProviderAccount(ctx, c.ExecutionHost{Kind: "local"}, c.ProviderAccountRenameInput{ProviderInstanceID: instance, AccountID: account.AccountID, Name: name})
	})
}

// providerAccountTime shows when an account can be used again: its time
// today, or its date and time later.
func providerAccountTime(at time.Time) string {
	local := at.Local()
	now := time.Now()
	if local.Year() == now.Year() && local.YearDay() == now.YearDay() {
		return local.Format("15:04")
	}
	return local.Format("01-02 15:04")
}

func (d *desktop) pollProviderAccountLogin(ctx context.Context, request c.ProviderAccountMutationInput, row *providerAccountRow) {
	tick := time.NewTicker(350 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			probe, cancel := context.WithTimeout(ctx, 2*time.Second)
			progress, err := d.client.ProviderAccountLoginProgress(probe, request)
			cancel()
			if err == nil {
				mygo.RunOnMain(func() {
					if ctx.Err() == nil {
						row.prompt, row.active, row.secret = progress.Text, progress.Active, progress.Secret
						d.window.Invalidate()
					}
				})
			}
		}
	}
}

var (
	providerLoginEscape = regexp.MustCompile(`\x1b(?:\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[@-Z\\-_])`)
	providerLoginLink   = regexp.MustCompile(`https?://[^\s"'<>]+`)
	providerLoginCode   = regexp.MustCompile(`\b[A-Z0-9]{4,}-[A-Z0-9]{4,}\b`)
)

// providerAccountLoginPrompt reads what a sign-in asks of the person from the
// Provider's output: the page to open and the one-time code to enter there.
func providerAccountLoginPrompt(text string) (output, link, code string) {
	output = strings.TrimSpace(providerLoginEscape.ReplaceAllString(text, ""))
	// The sign-in's own local server is where the page reports back, not
	// where the person goes.
	for _, found := range providerLoginLink.FindAllString(output, -1) {
		found = strings.TrimRight(found, ".,;:)")
		if address, err := url.Parse(found); err == nil && address.Hostname() != "localhost" && !net.ParseIP(address.Hostname()).IsLoopback() {
			link = found
			break
		}
	}
	code = providerLoginCode.FindString(providerLoginLink.ReplaceAllString(output, ""))
	return output, link, code
}

func (row *providerAccountRow) fail(err error) { row.err = err }

// providerAccountLoginControls lets the person finish or cancel a sign-in
// that runs on host. fail shows why an action on it failed.
func (d *desktop) providerAccountLoginControls(ctx *n.Context, kind, instance string, host c.ExecutionHost, row *providerSignIn, fail func(error)) {
	t, tr := d.theme, d.tr
	output, link, code := providerAccountLoginPrompt(row.prompt)
	// Pi asks its questions in its own words; the others only need the page.
	interactive := kind == "pi"
	working := row.active && !row.cancelling
	copyText := func(text string) {
		ctx.WriteClipboard(text)
		d.toasts.Show(u.ToastSuccess, tr.SettingsProviderAccountsLoginCopied(), u.ToastOptions{})
	}
	muted := t.Tokens.Color("muted-foreground")
	n.Column(ctx).FillWidth().Padding(12).Gap(12).Radius(u.RadiusMD).Border(1, t.Tokens.Color("edge")).Children(func() {
		n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Center).Children(func() {
			waiting := link != "" || interactive && output != ""
			n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
				n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
					if waiting && !row.cancelling {
						assets.ProviderLogo(ctx, kind, t.Tokens.Dark).Size(16, 16).Shrink(0).AccessHidden(true)
					} else {
						t.Spinner(ctx, "").AccessHidden(true).Shrink(0)
					}
					n.Text(ctx, tr.SettingsProviderAccountsLoginTitle(notificationProviderLabel(&kind, kind))).Grow(1).MinWidth(0).Wrap()
				})
				status := tr.SettingsProviderAccountsLoginStarting()
				switch {
				case row.cancelling:
					status = tr.SettingsProviderAccountsLoginCancelling()
				case interactive && waiting:
					status = tr.SettingsProviderAccountsLoginWorking()
				case waiting:
					status = tr.SettingsProviderAccountsLoginWaiting()
				}
				n.Text(ctx, status).FillWidth().Wrap().FontSize(t.CaptionFontSize()).TextColor(muted).Role(n.RoleStatus)
			})
			n.Row(ctx).Shrink(0).Gap(8).AlignItems(n.Center).Children(func() {
				if link != "" && working {
					open := tr.SettingsProviderAccountsLoginOpen()
					if t.Button(ctx, u.ButtonOptions{Label: open, Size: "sm", InlineStart: true, Children: func() {
						n.Icon(ctx, icons.Get("LinkSquare01Icon", false)).Size(14, 14).AccessHidden(true)
						n.Text(ctx, open)
					}}).Clicked() {
						if err := mygo.Shell.OpenExternal(link); err != nil {
							fail(err)
						}
					}
					if d.providerAccountLoginIcon(ctx, tr.SettingsProviderAccountsLoginCopyLink(), "Copy01Icon", u.ButtonOutline, false) {
						copyText(link)
					}
				}
				if d.providerAccountLoginIcon(ctx, tr.CommonCancel(), "Cancel01Icon", u.ButtonGhost, !working) {
					row.cancelling = true
					go func() {
						result, err := d.client.CancelHostProviderAccountLogin(context.Background(), host, c.ProviderAccountMutationInput{ProviderInstanceID: instance})
						mygo.RunOnMain(func() {
							if row.login && (err != nil || !result.Cancelled) {
								row.cancelling = false
								fail(err)
								d.window.Invalidate()
							}
						})
					}()
				}
			})
		})
		if code != "" {
			n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Center).Children(func() {
				n.Column(ctx).Grow(1).MinWidth(0).Gap(4).Children(func() {
					n.Text(ctx, tr.SettingsProviderAccountsLoginEnterCode()).FontSize(t.CaptionFontSize()).TextColor(muted)
					n.Text(ctx, code).Font(t.CodeFont).FontSize(t.UIFontSize * 1.6).FontWeight(600).FontFeatures("tnum").Selectable()
				})
				if d.providerAccountLoginIcon(ctx, tr.SettingsProviderAccountsLoginCode(), "Copy01Icon", u.ButtonOutline, false) {
					copyText(code)
				}
			})
		}
		// Codex finishes on its own once the page signs in; Claude may ask for
		// the code the page shows, and Pi for its answers.
		if working && (interactive || kind != "codex" && output != "") {
			n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
				label := tr.SettingsProviderAccountsLoginInput()
				if interactive {
					label = tr.SettingsProviderAccountsLoginAnswer()
				}
				field := t.Input(ctx, &row.input, u.FieldOptions{Label: label, Placeholder: label}).Grow(1)
				if row.secret {
					field.Password()
				}
				value := strings.TrimSpace(row.input)
				// A blank answer accepts what Pi proposes.
				answerable := value != "" || interactive && output != ""
				submit := t.Button(ctx, u.ButtonOptions{Label: tr.SettingsProviderAccountsLoginSubmit(), Variant: u.ButtonOutline, Disabled: !answerable}).Shrink(0).Clicked()
				if (submit || field.Submitted()) && answerable {
					input := c.ProviderAccountLoginInput{ProviderInstanceID: instance, Value: value}
					row.input, row.answered = "", true
					go func() {
						if err := d.client.SendHostProviderAccountLoginInput(context.Background(), host, input); err != nil {
							mygo.RunOnMain(func() {
								if row.login {
									fail(err)
									d.window.Invalidate()
								}
							})
						}
					}()
				}
			})
		}
		if output == "" {
			return
		}
		// The output only helps when there is no page to open, or to see why an
		// answer was refused.
		if !interactive && (link == "" || row.answered || row.outputOpen) {
			label := tr.SettingsProviderAccountsLoginShowOutput()
			if row.outputOpen {
				label = tr.SettingsProviderAccountsLoginHideOutput()
			}
			t.DisclosureButton(ctx, label, &row.outputOpen)
		}
		if interactive || row.outputOpen {
			n.Scroll(ctx).FillWidth().MaxHeight(160).Children(func() {
				n.Text(ctx, output).FillWidth().Wrap().Selectable().Font(t.CodeFont).FontSize(t.CaptionFontSize()).TextColor(muted)
			})
		}
	})
}

// providerAccountLoginIcon is an icon button of a sign-in.
func (d *desktop) providerAccountLoginIcon(ctx *n.Context, label, icon string, variant u.ButtonVariant, disabled bool) bool {
	button := d.theme.Button(ctx, u.ButtonOptions{Label: label, Variant: variant, Size: "icon-sm", Disabled: disabled, Children: func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(14, 14).AccessHidden(true)
	}}).Shrink(0)
	d.theme.Tooltip(ctx, button, label)
	return button.Clicked()
}

func (d *desktop) providerAccountRemoveDialog(ctx *n.Context, instance string, row *providerAccountRow) {
	if row.remove == nil {
		return
	}
	t, tr := d.theme, d.tr
	account := *row.remove
	// Name the account without the redacted email, which reads as noise in prose.
	email := providerAccountDisplayName(account)
	if email == "" && row.revealed[account.AccountID] {
		email = account.Email
	} else if email == "" {
		email = tr.SettingsProviderAccountsThisAccount()
	}
	detail := tr.SettingsProviderAccountsRemoveDescription(email)
	if account.Provider == "codex" {
		detail = tr.SettingsProviderAccountsRemoveCodexDescription(email)
	} else if c.ProviderSharesLogin(account.Provider) {
		detail = tr.SettingsProviderAccountsSharedRemoveDescription(email)
	}
	if projects := d.accountProjectNames(instance, account.AccountID); len(projects) > 0 {
		detail += "\n\n" + tr.SettingsProviderAccountsRemoveProjects(strings.Join(projects, ", "))
	}
	options := u.AlertDialogOptions{Title: tr.SettingsProviderAccountsRemoveTitle(), Description: detail}
	t.AlertDialogContent(ctx, &row.dialog, &row.removeOpen, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() {
			t.AlertDialogTitle(ctx, options.Title)
			t.AlertDialogDescription(ctx, options.Description)
		})
		t.AlertDialogFooter(ctx, options).Children(func() {
			t.AlertDialogCancel(ctx, &row.removeOpen, options, u.ButtonOptions{Label: tr.CommonCancel()})
			if t.AlertDialogAction(ctx, &row.removeOpen, options, u.ButtonOptions{Label: tr.SettingsProviderAccountsRemove(), Variant: u.ButtonDestructive, Disabled: row.busy}, true).Clicked() {
				row.removeOpen = false
				d.mutateProviderAccount(row, func(ctx context.Context) (*c.ProviderAccountState, error) {
					return d.client.RemoveProviderAccount(ctx, c.ProviderAccountTargetInput{ProviderInstanceID: instance, AccountID: account.AccountID})
				})
			}
		})
	})
}

// providerAccountDisplayName is the workspace or organization a managed
// account belongs to, or "" when the Provider reports neither.
func providerAccountDisplayName(account c.ProviderManagedAccountSummary) string {
	switch {
	case account.Name != nil && *account.Name != "":
		return *account.Name
	case account.WorkspaceName != nil && *account.WorkspaceName != "":
		return *account.WorkspaceName
	case account.OrganizationName != nil && *account.OrganizationName != "":
		return *account.OrganizationName
	case account.Email == "" && len(account.Backends) > 0:
		// A Pi account has no email; its model providers name it.
		return strings.Join(account.Backends, ", ")
	}
	return ""
}

// providerAccountName labels a managed account in account pickers without
// showing its email as text.
type providerAccountName struct {
	label  string // accessible and typeahead label
	name   string // visible workspace or organization name, if any
	masked string // redacted email, drawn blurred when the name is missing or shared
}

// providerAccountNames names accounts by workspace or organization. A missing
// name gets a numbered label, and a name shared by several accounts keeps a
// blurred email beside it so the choices stay distinguishable.
func (d *desktop) providerAccountNames(accounts []c.ProviderManagedAccountSummary) []providerAccountName {
	counts := map[string]int{}
	for _, account := range accounts {
		counts[providerAccountDisplayName(account)]++
	}
	names := make([]providerAccountName, len(accounts))
	for i, account := range accounts {
		name := providerAccountDisplayName(account)
		names[i] = providerAccountName{label: name, name: name}
		if name == "" {
			names[i].label = d.tr.SettingsProviderAccountsUnnamed(strconv.Itoa(i + 1))
		}
		if name == "" || counts[name] > 1 {
			if account.Email == "" {
				// Nothing else tells these apart, so their place does.
				names[i].label = d.tr.SettingsProviderAccountsUnnamed(strconv.Itoa(i + 1))
				if name != "" {
					names[i].label = name + " " + strconv.Itoa(i+1)
				}
				names[i].name = names[i].label
				continue
			}
			names[i].masked = redactProviderAccount(account.Email)
		}
	}
	return names
}

// providerAccountNameText draws a picker account name. Color set on the
// returned row reaches both texts through the native text tree.
func providerAccountNameText(ctx *n.Context, account providerAccountName) n.Element {
	row := n.Row(ctx).Grow(1).MinWidth(0).Gap(6).AlignItems(n.Center)
	row.Children(func() {
		if account.name != "" {
			n.Text(ctx, account.name).MinWidth(0).SingleLine()
		}
		if account.masked != "" {
			n.Text(ctx, account.masked).MinWidth(0).SingleLine().Blur(2).AccessHidden(true)
		}
	})
	return row
}

// providerAccountLabel names an account of state without showing its email:
// by the name given in Hearth, its workspace or organization, or its place.
func (d *desktop) providerAccountLabel(state c.ProviderAccountState, id *string) string {
	if id == nil {
		return d.tr.SettingsProviderAccountsSystemDefault()
	}
	index := slices.IndexFunc(state.Accounts, func(account c.ProviderManagedAccountSummary) bool { return account.AccountID == *id })
	if index < 0 {
		return d.tr.ChatComposerAccountUnavailable()
	}
	if name := state.Accounts[index].Name; name != nil {
		return *name
	}
	return d.providerAccountNames(state.Accounts)[index].label
}

// providerQuotaWidth is the width of an account's quotas, the same on every
// card so that they line up.
const providerQuotaWidth float32 = 280

// drawProviderAccountDragPreview draws an account being dragged as a short
// card, its grip where the handle was.
func (d *desktop) drawProviderAccountDragPreview(p *n.Painter, bounds n.Rect, grip float32, name string) {
	t := d.theme
	p.Shadow(bounds, u.RadiusMD, 0, 4, 12, 0, n.RGBA(0, 0, 0, 0.12))
	p.Fill(bounds, t.Tokens.Color("popover"), u.RadiusMD)
	p.Stroke(bounds, t.Tokens.Color("edge"), u.RadiusMD, 1)
	const iconSize = 16
	iconX := bounds.X + grip + (32-iconSize)/2
	p.Icon(icons.Get("DragDropVerticalIcon", false), n.Rect{X: iconX, Y: bounds.Y + (bounds.H-iconSize)/2, W: iconSize, H: iconSize}, t.Tokens.Color("muted-foreground"))
	textX := iconX + iconSize + (32-iconSize)/2 + 4
	width := bounds.X + bounds.W - 12 - textX
	if width <= 0 {
		return
	}
	label := n.Span{Text: name, Font: t.UIFont, Size: t.UIFontSize, Color: t.Tokens.Color("popover-foreground")}
	_, height := p.MeasureText(0, label)
	p.Clip(n.Rect{X: textX, Y: bounds.Y, W: width, H: bounds.H}, 0, func() {
		p.RichText(textX, bounds.Y+(bounds.H-height)/2, 0, label)
	})
}

// providerAccountQuota shows how much of each limit an account has left, so
// accounts can be compared at a glance; the reset time is on hover.
func (d *desktop) providerAccountQuota(ctx *n.Context, instance string, account *string) {
	t, tr := d.theme, d.tr
	value := d.providerUsageFor(instance, account, ctx.Now())
	if value.Session == nil && value.Weekly == nil || value.Status == "error" || value.Status == "unavailable" {
		if value.Status == "fetching" && value.Error == nil {
			t.Skeleton(ctx.Key("loading")).Width(providerQuotaWidth).Height(20).Shrink(1).AccessHidden(true)
			return
		}
		message := tr.ProviderUsageUnavailable()
		if providerUsageUnread(value) {
			message = tr.ProviderUsageNotRead()
		}
		n.Text(ctx, message).Width(providerQuotaWidth).Shrink(1).MinWidth(0).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("faint-foreground"))
		return
	}
	d.providerQuotaLines(ctx, value, "", "", providerQuotaWidth)
}

// providerQuotaLines shows one row a limit window, the longer first. subject
// tells whose limits a screen reader reads, and account whose they are on
// hover, where the place itself does not say.
func (d *desktop) providerQuotaLines(ctx *n.Context, value c.ProviderAccountUsage, subject, account string, width float32) {
	tr := d.tr
	n.Column(ctx).Width(width).Shrink(1).MinWidth(0).Gap(6).Children(func() {
		for _, entry := range []struct {
			window  *c.ProviderUsageWindow
			session bool
		}{{value.Weekly, false}, {value.Session, true}} {
			window := entry.window
			if window == nil {
				continue
			}
			var tip []string
			if account != "" {
				tip = append(tip, account)
			}
			if providerUsageNotStarted(value, window) {
				tip = append(tip, tr.ProviderUsageNotStarted())
			} else if reset := providerUsageResetAt(tr, window.ResetsAt, ctx.Now()); reset != "" {
				tip = append(tip, reset)
			}
			label := strings.TrimSpace(subject + " " + providerUsageWindowName(tr, window, entry.session))
			d.providerQuotaLine(ctx.Key(entry.session), providerUsageWindowShortName(tr, window, entry.session), label, strings.Join(tip, " · "), window)
		}
	})
}

// providerQuotaLine is a window's name, how much is left on a bar, and the
// same as a number.
func (d *desktop) providerQuotaLine(ctx *n.Context, name, label, tip string, window *c.ProviderUsageWindow) {
	t := d.theme
	line := n.Row(ctx).FillWidth().Gap(12).AlignItems(n.Center).Children(func() {
		n.Text(ctx, name).Width(48).Shrink(0).SingleLine().
			FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
		n.Box(ctx).Grow(1).MinWidth(32).Children(func() { d.providerQuotaBar(ctx, window, label) })
		tone := t.Tokens.Color("foreground")
		if window.Low() {
			tone = d.providerUsageTone(window)
		}
		n.Text(ctx, d.tr.ProviderUsageRemainingPercent(strconv.Itoa(int(math.Round(100-window.UsedPercent))))).Width(76).Shrink(0).SingleLine().TextAlign(n.End).
			FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(tone).AccessHidden(true)
	})
	if tip != "" {
		t.Tooltip(ctx, line, tip)
	}
}
