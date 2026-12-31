package main

import (
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type chatConfigurationState struct {
	planBurst     u.BubbleBurstState
	planBurstDone bool
	modelPickerState
	permissionOpen       bool
	permissionPopover    u.MorphPopoverState
	busy                 bool
	inFlight             *c.ChatThreadConfigurationInput
	saved                chan error
	selectionSequence    uint64
	desired              *c.ChatThreadConfigurationInput
	remoteCatalogRequest uint64
	remoteCatalogHost    string
	remoteCatalog        []c.ChatConfigurationProvider
	remoteCatalogLoading bool
	remoteCatalogError   error
	remoteCatalogEpoch   uint64
	// automatic is the selection a new Chat got without the person choosing it.
	automatic      *c.ChatThreadConfigurationInput
	accountHost    string
	accountLoaded  time.Time
	accountLoading bool
	accounts       []c.ProviderAccountState
}

func (d *desktop) loadChatCatalog() {
	if d.chat.catalogLoading {
		return
	}
	d.chat.catalogLoading = true
	go func() {
		entries, err := d.client.ChatConfigurationCatalog(context.Background())
		mygo.RunOnMain(func() {
			d.chat.catalogLoading = false
			d.chat.catalogFailure = err
			if err == nil {
				d.chat.catalog, d.chat.catalogLoaded = entries, true
				for _, entry := range entries {
					if entry.Enabled && entry.Snapshot != nil && entry.Snapshot.Status == "checking" {
						time.AfterFunc(500*time.Millisecond, func() {
							mygo.RunOnMain(func() {
								if !d.chat.closing {
									d.loadChatCatalog()
								}
							})
						})
						break
					}
				}
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

func chatConfigurationInput(view *chatView) c.ChatThreadConfigurationInput {
	if view.configuration.desired != nil {
		value := *view.configuration.desired
		value.ModelOptions = maps.Clone(value.ModelOptions)
		return value
	}
	thread := view.snapshot.Thread
	input := c.ChatThreadConfigurationInput{ThreadID: thread.ID, ProviderAccountID: slices.Clone(thread.ProviderAccountID), RuntimeMode: &thread.RuntimeMode, InteractionMode: &thread.InteractionMode, AutoAcceptPermissions: &thread.AutoAcceptPermissions, ModelOptions: maps.Clone(thread.ModelOptions)}
	if thread.ProviderInstanceID != nil {
		input.ProviderInstanceID = *thread.ProviderInstanceID
	}
	if thread.ModelID != nil {
		input.ModelID = *thread.ModelID
	}
	return input
}

// chatViewHost is where a Chat's Provider runs. The Composer shown before
// any Project exists has no Worktree yet; it chooses from this machine's
// Providers, where a first local Project's Chat starts.
func (d *desktop) chatViewHost(view *chatView) (c.ExecutionHost, bool) {
	if view.unbound {
		return c.ExecutionHost{Kind: "local"}, true
	}
	return d.chatWorktreeHost(view.snapshot.Thread.WorktreeID)
}

// configureChat serializes next-Turn changes and retains the latest intent while
// an earlier configuration request is in flight. Provider execution remains Runtime-owned.
func (d *desktop) configureChat(view *chatView, input c.ChatThreadConfigurationInput) {
	if view.composerHeld {
		return
	}
	if view.unbound {
		d.configureUnboundChat(view, input)
		return
	}
	input.ModelOptions = maps.Clone(input.ModelOptions)
	if view.configuration.desired == nil {
		d.chat.pendingConfigurations++
	}
	d.chat.selectionSequence++
	view.configuration.selectionSequence = d.chat.selectionSequence
	view.configuration.desired = &input
	d.flushChatConfiguration(view)
	if d.window != nil {
		d.window.Invalidate()
	}
}
func (d *desktop) flushChatConfiguration(view *chatView) {
	state := &view.configuration
	if view.sending || state.busy || state.desired == nil {
		return
	}
	input := state.desired
	sequence := state.selectionSequence
	before := view.snapshot.Thread
	state.busy = true
	state.inFlight = input
	if input.InteractionMode != nil && *input.InteractionMode != before.InteractionMode {
		state.saved = make(chan error, 1)
	}
	go func() {
		snapshot, err := d.client.ConfigureChat(context.Background(), *input)
		mygo.RunOnMain(func() {
			d.finishChatConfiguration(view, input, before, sequence, snapshot, err)
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

func (d *desktop) finishChatConfiguration(view *chatView, input *c.ChatThreadConfigurationInput, before c.ChatThread, sequence uint64, snapshot *c.ChatThreadSnapshot, err error) {
	state := &view.configuration
	state.busy = false
	if state.saved != nil {
		state.saved <- err
	}
	state.inFlight, state.saved = nil, nil
	if err != nil {
		d.showChatError(d.tr.ErrorTitlesChatSettings(), err)
	} else {
		d.acceptChat(view, snapshot)
		if host, ok := d.chatWorktreeHost(snapshot.Thread.WorktreeID); ok && input != state.automatic {
			d.rememberChatSelection(host, before, snapshot.Thread, sequence)
		}
	}
	if state.desired != input && !reflect.DeepEqual(state.desired, input) {
		d.flushChatConfiguration(view)
		return
	}
	state.desired = nil
	if view.composerMenu.opened && view.composerMenu.trigger != '@' {
		d.loadComposerSkills(view)
	}
	d.chat.pendingConfigurations--
	// Read creation defaults only after every queued selection has settled.
	if d.chat.pendingConfigurations == 0 {
		creates := d.chat.createAfterConfiguration
		d.chat.createAfterConfiguration = nil
		for _, create := range creates {
			create()
		}
	}
}

func (s *chatAreaState) afterConfiguration(create func()) {
	if s.pendingConfigurations > 0 {
		s.createAfterConfiguration = append(s.createAfterConfiguration, create)
		return
	}
	create()
}

func (d *desktop) rememberChatSelection(host c.ExecutionHost, before, after c.ChatThread, sequence uint64) {
	if d.preferences == nil || after.ProviderInstanceID == nil || after.ModelID == nil {
		return
	}
	if before.ProviderInstanceID != nil && before.ModelID != nil &&
		*before.ProviderInstanceID == *after.ProviderInstanceID && *before.ModelID == *after.ModelID &&
		reflect.DeepEqual(before.ModelOptions, after.ModelOptions) && before.RuntimeMode == after.RuntimeMode &&
		before.AutoAcceptPermissions == after.AutoAcceptPermissions {
		return
	}
	instance := *after.ProviderInstanceID
	remote := ""
	if host.ConnectionProfileID != nil {
		remote = *host.ConnectionProfileID
	}
	owner := remote + "/" + instance
	if sequence < d.chat.providerSelectionSequence[owner] {
		return
	}
	if d.chat.providerSelectionSequence == nil {
		d.chat.providerSelectionSequence = map[string]uint64{}
	}
	d.chat.providerSelectionSequence[owner] = sequence
	d.preferences.Update(func(p *app.Preferences) {
		chosen := app.ChatSelectionPreference{
			ModelID: *after.ModelID, ModelOptions: maps.Clone(after.ModelOptions),
			RuntimeMode: after.RuntimeMode, AutoAcceptPermissions: after.AutoAcceptPermissions,
		}
		if remote != "" {
			saved := p.HostChatSelections[remote]
			saved.LastProvider = instance
			saved.Selections = maps.Clone(saved.Selections)
			if saved.Selections == nil {
				saved.Selections = map[string]app.ChatSelectionPreference{}
			}
			saved.Selections[instance] = chosen
			if p.HostChatSelections == nil {
				p.HostChatSelections = map[string]app.HostChatSelections{}
			}
			p.HostChatSelections[remote] = saved
			return
		}
		if p.ChatSelections == nil {
			p.ChatSelections = map[string]app.ChatSelectionPreference{}
		}
		p.ChatSelections[instance] = chosen
		if sequence >= d.chat.lastSelectionSequence {
			p.LastChatProvider = instance
			d.chat.lastSelectionSequence = sequence
		}
	})
}

func applyNewChatSelection(input *c.ChatTabCreateInput, entries []c.ChatConfigurationProvider, provider string, saved app.ChatSelectionPreference) {
	for _, entry := range entries {
		if entry.InstanceID != provider || !entry.Enabled || entry.Snapshot == nil ||
			(entry.Snapshot.Status != "ready" && (entry.Snapshot.ModelsStale == nil || !*entry.Snapshot.ModelsStale)) {
			continue
		}
		var selected *c.ProviderModel
		for i := range entry.Snapshot.Models {
			model := &entry.Snapshot.Models[i]
			if model.Availability == "unavailable" {
				continue
			}
			if model.ID == saved.ModelID {
				selected = model
				break
			}
			if selected == nil || model.IsDefault && !selected.IsDefault {
				selected = model
			}
		}
		if selected == nil {
			return
		}
		var options map[string]any
		if selected.ID == saved.ModelID {
			options = saved.ModelOptions
		}
		selection := core.NormalizeModelSelection(c.ModelSelection{InstanceID: entry.InstanceID, Model: selected.ID, Options: options}, *selected)
		input.ProviderInstanceID, input.ModelID, input.ModelOptions = &selection.InstanceID, &selection.Model, selection.Options
		input.RuntimeMode, input.AutoAcceptPermissions = saved.RuntimeMode, saved.AutoAcceptPermissions
		return
	}
}

// applyFirstChatSelection gives a new Chat the first of the preferred
// selections its host offers, else its first ready Provider's default model.
func applyFirstChatSelection(input *c.ChatTabCreateInput, entries []c.ChatConfigurationProvider, preferred ...c.ModelSelection) {
	for _, selection := range preferred {
		if input.ProviderInstanceID == nil {
			applyNewChatSelection(input, entries, selection.InstanceID, app.ChatSelectionPreference{ModelID: selection.Model, ModelOptions: selection.Options})
		}
	}
	for _, entry := range entries {
		if input.ProviderInstanceID == nil {
			applyNewChatSelection(input, entries, entry.InstanceID, app.ChatSelectionPreference{})
		}
	}
}

// savedChatSelection is the last choice made for a Provider on a host.
func (d *desktop) savedChatSelection(host c.ExecutionHost, provider string) app.ChatSelectionPreference {
	switch {
	case d.preferences == nil:
		return app.ChatSelectionPreference{}
	case host.ConnectionProfileID != nil:
		return d.preferences.Current.HostChatSelections[*host.ConnectionProfileID].Selections[provider]
	}
	return d.preferences.Current.ChatSelections[provider]
}

// selectRemoteChatModel gives an unsent SSH Chat without a model the one a new
// Chat on its host starts with: the host's last choice, else this machine's,
// else the default in Settings. Permissions chosen for this machine stay here.
func (d *desktop) selectRemoteChatModel(view *chatView, host string, preferred *c.ModelSelection) {
	state := &view.configuration
	if !startsWithoutModel(view) {
		return
	}
	// The Chat may have moved while the host's models were read.
	if at, ok := d.chatViewHost(view); !ok || at.ConnectionProfileID == nil || *at.ConnectionProfileID != host {
		return
	}
	input := c.ChatTabCreateInput{}
	var others []c.ModelSelection
	if d.preferences != nil {
		saved := d.preferences.Current.HostChatSelections[host]
		applyNewChatSelection(&input, state.remoteCatalog, saved.LastProvider, saved.Selections[saved.LastProvider])
		last := d.preferences.Current.LastChatProvider
		here := d.preferences.Current.ChatSelections[last]
		others = append(others, c.ModelSelection{InstanceID: last, Model: here.ModelID, Options: here.ModelOptions})
	}
	if preferred != nil {
		others = append(others, *preferred)
	}
	applyFirstChatSelection(&input, state.remoteCatalog, others...)
	d.configureNewChat(view, input)
}

// selectLocalChatModel gives an unsent Chat that came here from an SSH host the
// model and permissions a new Chat on this machine starts with.
func (d *desktop) selectLocalChatModel(view *chatView) {
	if !startsWithoutModel(view) {
		return
	}
	if at, ok := d.chatViewHost(view); !ok || at.ConnectionProfileID != nil {
		return
	}
	input := c.ChatTabCreateInput{}
	if d.preferences != nil {
		last := d.preferences.Current.LastChatProvider
		applyNewChatSelection(&input, d.chat.catalog, last, d.preferences.Current.ChatSelections[last])
	}
	applyFirstChatSelection(&input, d.chat.catalog)
	d.configureNewChat(view, input)
}

func startsWithoutModel(view *chatView) bool {
	if view.snapshot == nil || view.sending || view.configuration.desired != nil {
		return false
	}
	thread := view.snapshot.Thread
	return thread.ProviderInstanceID == nil && thread.MessageCount == 0 && !thread.ConfigurationLocked
}

// configureNewChat applies a selection that the person did not make.
func (d *desktop) configureNewChat(view *chatView, input c.ChatTabCreateInput) {
	if input.ProviderInstanceID == nil {
		return
	}
	next := chatConfigurationInput(view)
	next.ProviderInstanceID, next.ModelID, next.ModelOptions = *input.ProviderInstanceID, *input.ModelID, input.ModelOptions
	if input.RuntimeMode == "" {
		input.RuntimeMode = "provider-default"
	}
	next.RuntimeMode, next.AutoAcceptPermissions = &input.RuntimeMode, &input.AutoAcceptPermissions
	d.configureChat(view, next)
	view.configuration.automatic = view.configuration.desired
}

// keepRemoteChatCatalog reads the models of the SSH host that runs a shown
// Chat, and reads them again after a failure once the host is back.
func (d *desktop) keepRemoteChatCatalog(view *chatView) {
	host, ok := d.chatViewHost(view)
	state := &view.configuration
	if ok && host.ConnectionProfileID == nil && state.remoteCatalogHost != "" {
		// Back on this machine. On a host again, it chooses a model anew.
		state.remoteCatalogRequest++
		state.remoteCatalogHost, state.remoteCatalog, state.remoteCatalogError, state.remoteCatalogLoading = "", nil, nil, false
	}
	if !ok || host.ConnectionProfileID == nil || view.snapshot.Execution == c.ChatExecutionHostHistory {
		return
	}
	if state.remoteCatalogHost != *host.ConnectionProfileID || state.remoteCatalogError != nil && state.remoteCatalogEpoch != d.connectionEpoch(*host.ConnectionProfileID) {
		d.loadWorktreeChatCatalog(view, host)
	}
}

func (d *desktop) loadWorktreeChatCatalog(view *chatView, host c.ExecutionHost) {
	if host.Kind == "local" {
		d.loadChatCatalog()
		return
	}
	state := &view.configuration
	if host.ConnectionProfileID == nil {
		return
	}
	id := *host.ConnectionProfileID
	if state.remoteCatalogHost == id && state.remoteCatalogLoading {
		return
	}
	if state.remoteCatalogHost != id {
		state.remoteCatalog = nil
	}
	state.remoteCatalogHost, state.remoteCatalogLoading, state.remoteCatalogError = id, true, nil
	state.remoteCatalogEpoch = d.connectionEpoch(id)
	state.remoteCatalogRequest++
	request := state.remoteCatalogRequest
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		entries, err := d.client.ListHostProviders(ctx, host)
		catalog := make([]c.ChatConfigurationProvider, 0, len(entries))
		for _, entry := range entries {
			catalog = append(catalog, chatConfigurationProvider(entry))
		}
		var preferred *c.ModelSelection
		if err == nil {
			if settings, err := d.client.GetProviderApplicationSettings(ctx); err == nil && settings != nil {
				preferred = settings.DefaultChatModel
			}
		}
		mygo.RunOnMain(func() {
			if state.remoteCatalogRequest != request {
				return
			}
			if err == nil {
				state.remoteCatalog = catalog
			}
			state.remoteCatalogError, state.remoteCatalogLoading = err, false
			if err == nil {
				d.selectRemoteChatModel(view, id, preferred)
			}
			d.window.Invalidate()
		})
	}()
}

func chatConfigurationProvider(entry c.ProviderSettingsEntry) c.ChatConfigurationProvider {
	cfg := entry.Config
	return c.ChatConfigurationProvider{InstanceID: cfg.InstanceID, Kind: cfg.Kind, DisplayName: cfg.DisplayName, Enabled: cfg.Enabled, Snapshot: entry.Snapshot}
}

// chatCatalogEntries lists the Providers whose models the Chat can use now.
func (d *desktop) chatCatalogEntries(view *chatView) []c.ChatConfigurationProvider {
	entries, thread := d.chatHostCatalog(view), view.snapshot.Thread
	if chatStarted(view) {
		host, _ := d.chatViewHost(view)
		if host.Kind == "ssh" || thread.IsSideChat() || d.chatMessageEditBusy(view) && !view.configuration.busy {
			// The Chat keeps its Provider here, or while something runs in it.
			entries = slices.DeleteFunc(entries, func(entry c.ChatConfigurationProvider) bool {
				return thread.ProviderInstanceID == nil || *thread.ProviderInstanceID != entry.InstanceID
			})
		}
	}
	return entries
}

// chatStarted reports a Chat whose conversation belongs to a Provider already.
func chatStarted(view *chatView) bool {
	thread := view.snapshot.Thread
	return view.sending || thread.ConfigurationLocked || thread.MessageCount > 0
}

// chatHostCatalog lists the enabled Providers of the Chat's host.
func (d *desktop) chatHostCatalog(view *chatView) []c.ChatConfigurationProvider {
	result := []c.ChatConfigurationProvider{}
	host, ok := d.chatViewHost(view)
	if !ok {
		return result
	}
	catalog := d.chat.catalog
	if host.Kind == "ssh" {
		if host.ConnectionProfileID == nil || view.configuration.remoteCatalogHost != *host.ConnectionProfileID {
			return result
		}
		catalog = view.configuration.remoteCatalog
	}
	for _, entry := range catalog {
		if entry.Enabled && entry.Snapshot != nil {
			result = append(result, entry)
		}
	}
	return result
}
func selectedChatModel(entries []c.ChatConfigurationProvider, input c.ChatThreadConfigurationInput) (*c.ChatConfigurationProvider, *c.ProviderModel) {
	for i := range entries {
		if entries[i].InstanceID != input.ProviderInstanceID || entries[i].Snapshot == nil {
			continue
		}
		for j := range entries[i].Snapshot.Models {
			if entries[i].Snapshot.Models[j].ID == input.ModelID {
				return &entries[i], &entries[i].Snapshot.Models[j]
			}
		}
	}
	return nil, nil
}
func (d *desktop) chooseChatModel(view *chatView, entry c.ChatConfigurationProvider, model c.ProviderModel) {
	input := chatConfigurationInput(view)
	selection := core.NormalizeModelSelection(c.ModelSelection{InstanceID: entry.InstanceID, Model: model.ID}, model)
	if input.ProviderInstanceID != entry.InstanceID {
		input.ProviderAccountID = nil
		saved := app.ChatSelectionPreference{}
		if host, ok := d.chatViewHost(view); ok {
			saved = d.savedChatSelection(host, entry.InstanceID)
		}
		mode := saved.RuntimeMode
		if mode == "" {
			mode = "provider-default"
		}
		input.RuntimeMode, input.AutoAcceptPermissions = &mode, &saved.AutoAcceptPermissions
		if model.ID == saved.ModelID {
			selection = core.NormalizeModelSelection(c.ModelSelection{InstanceID: entry.InstanceID, Model: model.ID, Options: saved.ModelOptions}, model)
		}
	}
	switching := input.ProviderInstanceID != entry.InstanceID && chatStarted(view)
	input.ProviderInstanceID, input.ModelID, input.ModelOptions = selection.InstanceID, selection.Model, selection.Options
	// Going back before a message was sent loses nothing.
	if last := view.snapshot.Thread.LastAcceptedProviderID; switching && (last == nil || *last != entry.InstanceID) {
		view.configuration.open = false
		d.providerSwitch = providerSwitchState{view: view, entry: entry, input: input, open: true}
		return
	}
	d.configureChat(view, input)
}

// providerSwitchState is a started Chat's change to another Provider, which
// waits for the person to agree to what it leaves behind.
type providerSwitchState struct {
	view   *chatView
	entry  c.ChatConfigurationProvider
	input  c.ChatThreadConfigurationInput
	open   bool
	dialog u.DialogState
}

func (d *desktop) providerSwitchDialog(ctx *n.Context) {
	state, t, tr := &d.providerSwitch, d.theme, d.tr
	title, description := tr.ChatProviderSwitchTitle(state.entry.DisplayName), tr.ChatProviderSwitchDescription(state.entry.DisplayName)
	t.DialogContent(ctx, &state.dialog, &state.open, u.DialogOptions{Title: title, Description: description, CloseLabel: tr.CommonClose()}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, title)
			t.DialogDescription(ctx, description)
		})
		if mode, unrestricted := d.chatAccessLabel(state.entry, state.input); mode != "" {
			value := t.Tokens.Color("foreground")
			if unrestricted {
				value = n.Oklch(.705, .213, 47.604)
			}
			n.Row(ctx).FillWidth().Gap(16).AlignItems(n.Center).Children(func() {
				n.Text(ctx, tr.ChatRuntimeMode()).Grow(1).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
				n.Text(ctx, mode).FontSize(t.UIFontSize).TextColor(value)
			})
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline}).Clicked() {
				state.open = false
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatProviderSwitchConfirm()}).Clicked() {
				state.open = false
				d.configureChat(state.view, state.input)
			}
		})
	})
}

// chatAccessLabel names what a Provider may do without asking under a
// configuration, and whether that is everything. It is empty where the
// Provider's own rules decide.
func (d *desktop) chatAccessLabel(entry c.ChatConfigurationProvider, input c.ChatThreadConfigurationInput) (string, bool) {
	if entry.Kind == "pi" {
		return d.tr.ChatPermissionPiFull(), true // Pi never asks.
	}
	if input.AutoAcceptPermissions != nil && *input.AutoAcceptPermissions && entry.Snapshot.SupportsAutoAcceptPermissions != nil && *entry.Snapshot.SupportsAutoAcceptPermissions {
		return d.tr.ChatAutoAcceptPermissions(), true
	}
	mode := ""
	if entry.Snapshot.DefaultRuntimeMode != nil {
		mode = *entry.Snapshot.DefaultRuntimeMode
	}
	if entry.Snapshot.RuntimeModes != nil && input.RuntimeMode != nil && slices.Contains(*entry.Snapshot.RuntimeModes, *input.RuntimeMode) && *input.RuntimeMode != "provider-default" {
		mode = *input.RuntimeMode
	}
	name, description := d.tr.ChatPermissionLabel(mode)
	if description == "" {
		return "", false
	}
	return name, chatUnrestrictedPermission(mode)
}

// chatConfigurationLoading reports a Chat whose model cannot be named yet:
// its host's catalog has not arrived, or its Provider is still probing. An
// empty or failed catalog is not loading; the picker then asks for a model.
func (d *desktop) chatConfigurationLoading(view *chatView) bool {
	input := chatConfigurationInput(view)
	entries := d.chatCatalogEntries(view)
	if selected, _ := selectedChatModel(entries, input); selected != nil {
		return false
	}
	state := &view.configuration
	loaded := d.chat.catalogLoaded || d.chat.catalogFailure != nil
	if host, ok := d.chatViewHost(view); ok && host.Kind == "ssh" {
		loaded = host.ConnectionProfileID != nil && state.remoteCatalogHost == *host.ConnectionProfileID && (!state.remoteCatalogLoading || state.remoteCatalogError != nil)
	}
	if !loaded {
		return true
	}
	for _, entry := range entries {
		if entry.Enabled && entry.Snapshot != nil && entry.Snapshot.Status == "checking" &&
			(input.ProviderInstanceID == "" || entry.InstanceID == input.ProviderInstanceID) {
			return true
		}
	}
	return false
}

// modelPickerState holds one model picker's popover, screen navigation, and
// option controls. Each picker owner keeps its own instance.
type modelPickerState struct {
	open                    bool
	popover                 u.MorphPopoverState
	motion                  chatPickerMotion
	cursor                  int
	screen, instance, query string
	fast                    u.FastModeState
	effort                  u.SegmentedSliderState
	variant                 u.SegmentedSliderState
	focusList               bool
	revealModelCursor       bool
}

// modelPickerOptions describes what a model picker presents and where its
// choices go. Choose receives a new provider/model; Change receives the
// current model with updated, normalized options.
type modelPickerOptions struct {
	Entries   []c.ChatConfigurationProvider
	Selection c.ModelSelection
	Disabled  bool
	Loading   bool
	Error     error
	// Outline renders the settings Select trigger, filling its owner, instead
	// of the Composer footer's ghost trigger.
	Outline bool
	// Label names the trigger for assistive technology; it defaults to
	// "Chat model".
	Label string
	// Default, when set, offers "no explicit model" above the model controls,
	// as the Chat title model does. An empty Selection means it is chosen.
	Default *modelPickerDefault
	// Narrow leaves the model's Provider out of the trigger, as a narrow
	// Composer shortens its other footer controls.
	Narrow bool
	Load   func()
	Choose func(c.ChatConfigurationProvider, c.ProviderModel)
	Change func(c.ModelSelection)
}

// modelPickerDefault describes a picker's "no explicit model" choice and the
// wording around it, which belongs to the setting that offers it.
type modelPickerDefault struct {
	Label, OtherLabel string
	// Unavailable, when set, names a saved model missing from the catalog;
	// otherwise the raw model ID is shown.
	Unavailable func(model string) string
	Select      func()
}

func (d *desktop) chatModelPicker(ctx *n.Context, view *chatView, narrow bool) {
	state := &view.configuration
	input := chatConfigurationInput(view)
	// A selection still saving stays enabled: newer choices queue behind it,
	// and disabling it for the round trip would flash the trigger.
	host, resolved := d.chatViewHost(view)
	catalogError, catalogLoading := d.chat.catalogFailure, d.chat.catalogLoading
	if host.Kind == "ssh" {
		catalogError, catalogLoading = state.remoteCatalogError, state.remoteCatalogLoading
	}
	d.modelPicker(ctx, &state.modelPickerState, modelPickerOptions{
		Entries:   d.chatCatalogEntries(view),
		Selection: c.ModelSelection{InstanceID: input.ProviderInstanceID, Model: input.ModelID, Options: input.ModelOptions},
		Disabled:  !resolved,
		Narrow:    narrow,
		Loading:   catalogLoading,
		Error:     catalogError,
		Load:      func() { d.loadWorktreeChatCatalog(view, host) },
		Choose:    func(entry c.ChatConfigurationProvider, model c.ProviderModel) { d.chooseChatModel(view, entry, model) },
		Change: func(next c.ModelSelection) {
			input := chatConfigurationInput(view)
			input.ModelOptions = next.Options
			d.configureChat(view, input)
		},
	})
}

func selectedPickerModel(entries []c.ChatConfigurationProvider, selection c.ModelSelection) (*c.ChatConfigurationProvider, *c.ProviderModel) {
	return selectedChatModel(entries, c.ChatThreadConfigurationInput{ProviderInstanceID: selection.InstanceID, ModelID: selection.Model})
}

// modelPicker is the shared provider/model/reasoning picker used by the
// Composer and by settings that choose a model.
func (d *desktop) modelPicker(ctx *n.Context, state *modelPickerState, opts modelPickerOptions) {
	t, tr := d.theme, d.tr
	entries, current := opts.Entries, opts.Selection
	selected, model := selectedPickerModel(entries, current)
	label := opts.Label
	if label == "" {
		label = tr.ChatModel()
	}
	// The trigger shows the model name and, muted, its effort or variant.
	name, effort := tr.ChatComposerSelectModel(), ""
	// An Agent serving several Providers names the model's Provider too,
	// unless the trigger is narrow.
	source := ""
	if !opts.Narrow && model != nil && selected != nil && selected.Snapshot != nil && providerModelsMixed(selected.Snapshot.Models) {
		source = providerModelSource(*model)
	}
	switch {
	case model != nil:
		name = model.Name
		if value := core.GetReasoningEffort(&current); value != "" {
			effort = tr.ReasoningEffortLabel(value)
		} else if value := core.GetModelVariant(&current); value != "" {
			effort = tr.ReasoningEffortLabel(value)
		}
	case current.Model != "" && opts.Default != nil && opts.Default.Unavailable != nil:
		name = opts.Default.Unavailable(current.Model)
	case current.Model != "":
		name = current.Model
	case opts.Default != nil:
		name = opts.Default.Label
	}
	fastOn := core.GetFastMode(&current) != ""
	change := func(key string, value any) {
		next := current
		next.Options = maps.Clone(current.Options)
		if next.Options == nil {
			next.Options = map[string]any{}
		}
		if value == nil {
			delete(next.Options, key)
		} else {
			next.Options[key] = value
		}
		opts.Change(core.NormalizeModelSelection(next, *model))
	}
	var trigger n.Element
	if opts.Outline {
		// Settings rows share the Select trigger skin, so this picker hovers,
		// opens, and turns its chevron exactly like the neighboring Selects.
		trigger = t.ButtonBase(ctx, opts.Disabled).Role(n.RolePopUpButton).HasPopup(n.PopupDialog).Expanded(state.open)
		t.SelectTrigger(ctx, trigger, u.SelectChoiceOptions{Label: label, Disabled: opts.Disabled}, state.open)
		trigger.Children(func() {
			n.Row(ctx).Grow(1).MinWidth(0).Gap(6).AlignItems(n.Center).Children(func() {
				if selected != nil {
					assets.ProviderLogo(ctx, selected.Kind, t.Tokens.Dark).Size(14, 14).Shrink(0)
				}
				text := n.Text(ctx, name).MinWidth(0).SingleLine()
				if selected == nil {
					text.TextColor(t.Tokens.Color("muted-foreground"))
				}
				if source != "" {
					n.Text(ctx, "· "+source).MinWidth(0).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
				}
				if effort != "" {
					n.Text(ctx, effort).Shrink(0).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
				}
				if fastOn {
					n.Icon(ctx, icons.Filled("ZapIcon")).Size(12, 12).Shrink(0).TextColor(t.Tokens.Color("fast"))
				}
			})
			t.SelectChevron(ctx, trigger, state.open, 0)
		})
	} else {
		if source != "" {
			name += " · " + source
		}
		if effort != "" {
			name += " " + effort
		}
		trigger = t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", MutedForeground: true, Disabled: opts.Disabled, Expanded: state.open, Popup: n.PopupDialog, Children: func() {
			if selected != nil {
				assets.ProviderLogo(ctx, selected.Kind, t.Tokens.Dark).Size(14, 14)
			}
			n.Text(ctx, name).MinWidth(0).SingleLine().FontSize(composerFooterFontSize(t)).FontWeight(400)
			if fastOn {
				n.Icon(ctx, icons.Filled("ZapIcon")).Size(12, 12).TextColor(t.Tokens.Color("fast"))
			}
			n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(14, 14)
		}}).MinWidth(0).Shrink(1).FontWeight(400) // A narrow Composer shortens the model name.
	}
	openModels := func() {
		state.query = ""
		state.focusList = true
		if len(entries) == 1 {
			state.screen = "models"
			state.instance = entries[0].InstanceID
		} else {
			state.screen = "providers"
		}
	}
	if trigger.Clicked() {
		state.open = !state.open
		state.screen = "main"
		state.motion = chatPickerMotion{}
		state.query = ""
		if current.Model == "" && opts.Default == nil && len(entries) > 0 {
			openModels() // There is nothing else to set yet.
		}
		if opts.Load != nil {
			opts.Load()
		}
	}
	t.MorphPopover(ctx, &state.popover, trigger, &state.open, 340, label, func() {
		if opts.Error != nil {
			d.errorNotice(ctx, opts.Error, "userErrors.chat")
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatComposerRetrySearch(), Variant: u.ButtonGhost}).FontSize(t.UIFontSize).FontWeight(400).Clicked() && opts.Load != nil {
				opts.Load()
			}
			return
		}
		draw := func(screen string, inert bool) {
			if screen == "models" {
				d.modelPickerList(ctx, state, opts, inert)
				return
			}
			if screen == "providers" {
				d.modelPickerProviders(ctx, state, opts)
				return
			}
			lineHeight := t.UIFontSize * 1.5
			hasFastMode := model != nil && core.ModelHasFastMode(model)
			reasoning := func() {
				if model != nil && len(model.ReasoningEfforts) > 0 {
					n.Column(ctx).FillWidth().Padding(2, 8, 4, 8).Gap(8).Children(func() {
						n.Row(ctx).FillWidth().AlignItems(n.Center).Children(func() {
							n.Text(ctx, tr.SettingsReasoningEffort()).Grow(1).FixedLineHeight(lineHeight).FontSize(t.UIFontSize).FontWeight(400)
							if model.SupportsAutoReasoning {
								auto := core.GetReasoningAuto(&current)
								n.Row(ctx).Gap(6).AlignItems(n.Center).Children(func() {
									n.Text(ctx, tr.ChatComposerAutoReasoning()).FontSize(t.UIFontSize).FontWeight(400).TextColor(t.Tokens.Color("muted-foreground"))
									if t.Switch(ctx, &auto, u.SwitchOptions{Label: tr.SettingsReasoningEffort() + " " + tr.ChatComposerAutoReasoning(), Small: true}).Changed() {
										change(core.ReasoningAutoOptionID, auto)
									}
								})
							}
						})
						choices := make([]u.SegmentedSliderStep, len(model.ReasoningEfforts))
						for i, value := range model.ReasoningEfforts {
							choices[i] = u.SegmentedSliderStep{Value: value, Label: tr.ReasoningEffortLabel(value)}
						}
						value := core.ResolveReasoningEffort(*model, core.GetReasoningEffort(&current))
						if next, changed := t.SegmentedSlider(ctx, &state.effort, choices, value, tr.SettingsReasoningEffort(), core.GetReasoningAuto(&current), fastOn, core.ReasoningEffortOff, tr.ChatComposerAutoReasoning()); changed {
							change(core.ReasoningEffortOptionID, next)
						}
					})
				}
				if model != nil && len(model.VariantOptions) > 0 {
					n.Column(ctx).FillWidth().Padding(2, 8, 4, 8).Gap(8).Children(func() {
						n.Text(ctx, tr.SettingsReasoningEffort()).FixedLineHeight(lineHeight).FontSize(t.UIFontSize).FontWeight(400)
						choices := []u.SegmentedSliderStep{{Value: "", Label: tr.ChatComposerDefaultVariant()}}
						for _, value := range model.VariantOptions {
							choices = append(choices, u.SegmentedSliderStep{Value: value, Label: tr.ReasoningEffortLabel(value)})
						}
						if next, changed := t.SegmentedSlider(ctx, &state.variant, choices, core.GetModelVariant(&current), tr.SettingsReasoningEffort(), false, fastOn, "", ""); changed {
							change(core.ModelVariantOptionID, next)
						}
					})
				}
			}
			if opts.Default != nil {
				agent := ""
				if selected != nil {
					agent = selected.DisplayName
					if source != "" {
						agent += " · " + source
					}
				}
				var options func()
				if hasFastMode || model != nil && len(model.ReasoningEfforts)+len(model.VariantOptions) > 0 {
					options = func() {
						if hasFastMode {
							n.Row(ctx).FillWidth().Padding(2, 8, 4, 8).Gap(6).AlignItems(n.Center).Children(func() {
								n.Text(ctx, tr.ChatComposerFastMode()).Grow(1).FixedLineHeight(lineHeight).FontSize(t.UIFontSize).FontWeight(500)
								on := fastOn
								toggle := t.Switch(ctx, &on, u.SwitchOptions{Label: tr.ChatComposerFastMode(), Small: true})
								t.Tooltip(ctx, toggle, tr.ChatComposerFastModeHint())
								if toggle.Changed() {
									opts.Change(core.ToggleFastModeSelection(current, *model))
								}
							})
						}
						reasoning()
					}
				}
				d.modelPickerChoices(ctx, state, opts, modelPickerChoice{Name: name, Agent: agent, Provider: selected}, openModels, options)
				return
			}
			hasModels := false
			for _, entry := range entries {
				if len(orderedProviderModels(entry.Snapshot.Models, d.preferences.Current.ProviderModels[entry.InstanceID], false)) > 0 {
					hasModels = true
					break
				}
			}
			if model == nil && !hasModels {
				// Without any model there is nothing to navigate to, so show a single status line.
				text := tr.SettingsProvidersNoModels()
				if opts.Loading {
					text = tr.ChatLoading()
				}
				n.Column(ctx).Key("model-main-screen").FillWidth().Padding(20, 16).AlignItems(n.Center).Children(func() {
					n.Text(ctx, text).FixedLineHeight(lineHeight).FontSize(t.UIFontSize).FontWeight(400).TextColor(t.Tokens.Color("muted-foreground"))
				})
				return
			}
			n.Column(ctx).Key("model-main-screen").FillWidth().Padding(12).Gap(10).Children(func() {
				modelRow := n.Row(ctx).FillWidth().AlignItems(n.Center)
				modelRow.Children(func() {
					if hasFastMode {
						if t.FastModeToggle(ctx, &state.fast, fastOn, tr.ChatComposerFastMode(), tr.ChatComposerFastModeShort(), tr.ChatComposerFastModeHint()).Absolute().Left(0).Top(0).Clicked() {
							opts.Change(core.ToggleFastModeSelection(current, *model))
						}
					}
					n.Box(ctx).Grow(1)
					var arrow n.Element
					modelButton := t.Button(ctx, u.ButtonOptions{Label: tr.ChatComposerSelectModel(), Variant: u.ButtonGhost, Children: func() {
						n.Column(ctx).MinWidth(0).Gap(2).AlignItems(n.Center).Children(func() {
							name := tr.ChatComposerSelectModel()
							if model != nil {
								name = model.Name
							}
							n.Text(ctx, name).SingleLine().MaxWidthPercent(100).FixedLineHeight(lineHeight).FontSize(t.UIFontSize).FontWeight(500)
							if selected != nil {
								n.Row(ctx).MinWidth(0).MaxWidthPercent(100).Gap(4).AlignItems(n.Center).Children(func() {
									assets.ProviderLogo(ctx, selected.Kind, t.Tokens.Dark).Size(14, 14).Shrink(0)
									agent := selected.DisplayName
									if source != "" {
										agent += " · " + source
									}
									n.Text(ctx, agent).MinWidth(0).SingleLine().FixedLineHeight(lineHeight).FontSize(t.UIFontSize).FontWeight(400).TextColor(t.Tokens.Color("muted-foreground"))
								})
							}
						})
						arrow = n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(14, 14).Shrink(0)
					}})
					height, maxWidth := 16+lineHeight, float32(280)
					if selected != nil {
						height += 2 + lineHeight
					}
					if hasFastMode {
						width := modelRow.LayoutBounds().W
						if width <= 0 {
							width = 340 - 24
							ctx.AnimationFrame()
						}
						maxWidth = max(0, width-136)
					}
					modelButton.Height(height).MinWidth(0).MaxWidth(maxWidth).Border(0, n.Transparent).Padding(8, 6, 8, 12).Radius(u.RadiusLG)
					arrowColor := t.Tokens.Color("faint-foreground")
					var arrowOffset float32
					if modelButton.Hovered() {
						arrowColor = t.Tokens.Color("muted-foreground")
						arrowOffset = 2
					}
					arrow.TextColor(arrowColor).Translate(modelButton.AnimateTo("chevron", arrowOffset, t.Tokens.Animation("motion-base", "easing-standard")), 0)
					if modelButton.Clicked() {
						openModels()
					}
					n.Box(ctx).Grow(1)
				})
				reasoning()
			})
		}
		d.chatPickerTransition(ctx, state, draw)

	}, u.MorphPopoverOptions{Radius: u.RadiusXL, CollisionPadding: 12, TrapFocus: true, Unpadded: true})
}

// modelPickerChoice is the explicit model shown beside a picker's default.
type modelPickerChoice struct {
	Name, Agent string
	Provider    *c.ChatConfigurationProvider
}

// modelPickerChoices draws the default and the explicit model as two options of
// one list. The chosen one is filled and ticked, and the model's own options
// sit inside its fill.
func (d *desktop) modelPickerChoices(ctx *n.Context, state *modelPickerState, opts modelPickerOptions, choice modelPickerChoice, openModels, options func()) {
	t := d.theme
	const padding, tickSize, gap = float32(12), float32(16), float32(8)
	lineHeight := t.UIFontSize * 1.5
	isDefault := opts.Selection.Model == ""
	// Both options reserve the tick's column so their text shares one edge.
	tick := func(selected bool) {
		n.Box(ctx).Size(tickSize, tickSize).Shrink(0).Children(func() {
			if selected {
				n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(tickSize, tickSize)
			}
		})
	}
	option := func(key, label string, children func()) n.Element {
		return t.Button(ctx.Key(key), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Children: children}).
			FillWidth().Height(lineHeight+20).Padding(0, padding).Gap(gap).Border(0, n.Transparent).Radius(u.RadiusLG).FontSize(t.UIFontSize).FontWeight(400).LetterSpacing(0)
	}
	n.Column(ctx).Key("model-choices-screen").FillWidth().Padding(8).Gap(4).Children(func() {
		row := option("default", opts.Default.Label, func() {
			tick(isDefault)
			n.Text(ctx, opts.Default.Label).Grow(1).MinWidth(0).SingleLine()
		}).Role(n.RoleToggleButton).Checked(isDefault)
		if isDefault {
			row.Background(t.Tokens.Color("state-selected"))
		}
		if row.Clicked() {
			if !isDefault {
				opts.Default.Select()
			}
			state.open = false
		}
		if isDefault {
			other := option("other", opts.Default.OtherLabel, func() {
				tick(false)
				n.Text(ctx, opts.Default.OtherLabel).Grow(1).MinWidth(0).SingleLine()
				n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon"))
			})
			if other.Clicked() {
				openModels()
			}
			return
		}
		n.Column(ctx).Key("model").FillWidth().Radius(u.RadiusLG).Background(t.Tokens.Color("state-selected")).Children(func() {
			button := option("chosen", choice.Name, func() {
				tick(true)
				n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
					n.Text(ctx, choice.Name).SingleLine().MaxWidthPercent(100).FixedLineHeight(lineHeight).FontWeight(500)
					if choice.Provider != nil {
						n.Row(ctx).MinWidth(0).MaxWidthPercent(100).Gap(4).AlignItems(n.Center).Children(func() {
							assets.ProviderLogo(ctx, choice.Provider.Kind, t.Tokens.Dark).Size(14, 14).Shrink(0)
							n.Text(ctx, choice.Agent).MinWidth(0).SingleLine().FixedLineHeight(lineHeight).TextColor(t.Tokens.Color("muted-foreground"))
						})
					}
				})
				n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon"))
			}).Description(choice.Agent).AccessSelected(true)
			if choice.Provider != nil {
				button.Height(2*lineHeight + 2 + 20)
			}
			if button.Clicked() {
				openModels()
			}
			// The options carry an 8 DIP inset of their own.
			if options != nil {
				n.Column(ctx).FillWidth().Padding(0, padding-8, 8, padding+tickSize+gap-8).Gap(6).Children(options)
			}
		})
	})
}

func (d *desktop) chatPickerHeader(ctx *n.Context, title string, back func()) {
	t := d.theme
	n.Row(ctx).FillWidth().Padding(8).Gap(6).AlignItems(n.Center).Children(func() {
		if t.Button(ctx, u.ButtonOptions{Label: d.tr.CommonBack(), Variant: u.ButtonGhost, Size: "icon-sm", Children: func() { n.Icon(ctx, icons.Get("ArrowLeft01Icon", false)).Size(16, 16) }}).Clicked() {
			back()
		}
		n.Text(ctx, title).FontSize(t.UIFontSize).FontWeight(500)
	})
}
func (d *desktop) modelPickerProviders(ctx *n.Context, state *modelPickerState, opts modelPickerOptions) {
	entries := opts.Entries
	t, tr := d.theme, d.tr
	lineHeight := t.UIFontSize * 1.5
	n.Column(ctx).Key("model-provider-screen").FillWidth().Children(func() {
		d.chatPickerHeader(ctx, tr.ChatComposerChooseProvider(), func() { state.screen = "main" })
		n.Scroll(ctx).FillWidth().MaxHeight(310).Label(tr.ChatComposerChooseProvider()).Children(func() {
			n.Column(ctx).FillWidth().Padding(8).Children(func() {
				for _, entry := range entries {
					count := len(orderedProviderModels(entry.Snapshot.Models, d.preferences.Current.ProviderModels[entry.InstanceID], false))
					row := t.Button(ctx.Key(entry.InstanceID), u.ButtonOptions{Label: entry.DisplayName, Variant: u.ButtonGhost, Children: func() {
						assets.ProviderLogo(ctx, entry.Kind, t.Tokens.Dark).Size(16, 16).Shrink(0)
						n.Text(ctx, entry.DisplayName).Grow(1).MinWidth(0).SingleLine().FixedLineHeight(lineHeight)
						n.Text(ctx, tr.ChatComposerModelCount(count)).Shrink(0).FixedLineHeight(lineHeight).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
						n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(14, 14).Shrink(0).TextColor(t.Tokens.Color("icon"))
					}}).FillWidth().Height(lineHeight+20).Padding(10, 12).Border(0, n.Transparent).Gap(8).Radius(u.RadiusLG).FontWeight(400).LetterSpacing(0)
					if entry.InstanceID == opts.Selection.InstanceID {
						row.Background(t.Tokens.Color("state-selected"))
					}
					if row.Clicked() {
						state.instance = entry.InstanceID
						state.screen = "models"
						state.query = ""
						state.focusList = true
					}
				}
				if len(entries) == 0 {
					n.Text(ctx, tr.SettingsProvidersNoModels()).Padding(16).TextColor(t.Tokens.Color("muted-foreground"))
				}
			})
		})
	})
}
func (d *desktop) modelPickerList(ctx *n.Context, state *modelPickerState, opts modelPickerOptions, inert bool) {
	entries, current := opts.Entries, opts.Selection
	choose := func(entry c.ChatConfigurationProvider, model c.ProviderModel) {
		opts.Choose(entry, model)
		state.screen = "main"
	}
	t, tr := d.theme, d.tr
	var entry *c.ChatConfigurationProvider
	for i := range entries {
		if entries[i].InstanceID == state.instance {
			entry = &entries[i]
			break
		}
	}
	n.Column(ctx).Key("model-list-screen").FillWidth().MaxHeight(360).Children(func() {
		d.chatPickerHeader(ctx, tr.ChatComposerSelectModel(), func() {
			state.screen = "main"
			if len(entries) > 1 {
				state.screen = "providers"
			}
		})
		if entry == nil {
			return
		}
		models := orderedProviderModels(entry.Snapshot.Models, d.preferences.Current.ProviderModels[entry.InstanceID], false)
		var search n.Element
		if len(models) > 10 {
			search = t.Input(ctx, &state.query, u.FieldOptions{Label: tr.ChatComposerSearchModels(), Placeholder: tr.ChatComposerSearchModels(), Bare: true}).FillWidth().Padding(8, 12).FontSize(t.UIFontSize).FontWeight(400).FixedLineHeight(t.UIFontSize * 1.5)
			if !inert && search.Changed() {
				state.cursor = 0
				state.revealModelCursor = true
			}
		}
		// Models of several Providers are grouped under each Provider's name,
		// since the same model may come from more than one.
		groups := groupProviderModels(rankedChatModels(models, state.query, entry.DisplayName))
		visible := flattenProviderModelGroups(groups)
		cursor := max(0, min(len(visible)-1, state.cursor))
		if !inert && state.cursor != cursor {
			state.cursor = cursor
			state.revealModelCursor = true
		}
		list := n.Scroll(ctx).Key("model-list").FillWidth().MaxHeight(280).Role(n.RoleListBox).Label(tr.ChatComposerSelectModel()).Focusable()
		if !inert && state.focusList {
			state.focusList = false
			state.revealModelCursor = true
			cursor = 0
			for i, m := range visible {
				if entry.InstanceID == current.InstanceID && m.ID == current.Model {
					cursor = i
					break
				}
			}
			state.cursor = cursor
			if len(models) > 10 {
				search.AutoFocus()
			} else {
				list.AutoFocus()
			}
		}
		navigate := func(key n.Key) bool {
			if inert || len(visible) == 0 {
				return false
			}
			switch key {
			case n.KeyDown:
				state.cursor = (state.cursor + 1) % len(visible)
			case n.KeyUp:
				state.cursor = (state.cursor - 1 + len(visible)) % len(visible)
			case n.KeyHome:
				state.cursor = 0
			case n.KeyEnd:
				state.cursor = len(visible) - 1
			case n.KeyEnter:
				choose(*entry, visible[state.cursor])
				return true
			default:
				return false
			}
			state.revealModelCursor = true
			return true
		}
		if len(models) > 10 {
			search.OnTextKey(func(key n.TextKey) bool {
				// TextInput retains IME ownership; ordinary Home/End still edit the query.
				if key.Mods != 0 || key.Key == n.KeyHome || key.Key == n.KeyEnd {
					return false
				}
				return navigate(key.Key)
			})
		}
		list.HandleInput(func(ev n.InputEvent) bool {
			return ev.Kind == n.InputKeyDown && ev.Mods == 0 && navigate(ev.Key)
		})
		keyboardFocus := !inert && (list.FocusWithin() || len(models) > 10 && search.Focused())
		// A reveal on every frame would pull the list back during manual scrolling.
		revealCursor := !inert && state.revealModelCursor
		if revealCursor {
			state.revealModelCursor = false
		}
		list.Children(func() {
			n.Column(ctx).FillWidth().Padding(8).Gap(2).Children(func() {
				lineHeight := t.UIFontSize * 1.5
				i := -1
				for _, group := range groups {
					if group.name != "" {
						n.Text(ctx.Key("group:"+group.id), group.name).Role(n.RoleHeading).Padding(8, 12, 4).FontSize(t.CaptionFontSize()).FixedLineHeight(t.UIFontSize + 2).FontWeight(500).TextColor(t.Tokens.Color("muted-foreground"))
					}
					for _, model := range group.models {
						i++
						selected := entry.InstanceID == current.InstanceID && model.ID == current.Model
						row := t.Button(ctx.Key(model.ID), u.ButtonOptions{Label: model.Name, Variant: u.ButtonGhost, Children: func() {
							n.Text(ctx, model.Name).Grow(1).MinWidth(0).SingleLine().FixedLineHeight(lineHeight)
							if selected {
								n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(16, 16).Shrink(0)
							}
						}}).Role(n.RoleOption).AccessSelected(selected).TabStop(false).FillWidth().Height(lineHeight+20).Padding(10, 12).Radius(u.RadiusLG).FontSize(t.UIFontSize).FontWeight(400).LetterSpacing(0).FocusRingOffset(-2)
						hovered := !inert && row.Hovered()
						wasHovered := n.Local(row, "picker-hover", func() bool { return false })
						if hovered && !*wasHovered && state.cursor != i {
							// Pointer navigation updates the active option without scrolling it.
							state.cursor = i
							ctx.AnimationFrame()
						}
						*wasHovered = hovered
						active := keyboardFocus && cursor == i
						switch {
						case selected && (active || hovered):
							row.Background(t.Tokens.Color("state-active"))
						case selected:
							row.Background(t.Tokens.Color("state-selected"))
						case active:
							row.Background(t.Tokens.Color("state-hover"))
						}
						if cursor == i && keyboardFocus {
							list.ActiveDescendant(row)
							if len(models) > 10 {
								search.ActiveDescendant(row)
							}
						}
						if cursor == i && revealCursor {
							row.ScrollIntoView()
						}
						if row.Clicked() {
							choose(*entry, model)
						}
					}
				}
				if len(visible) == 0 {
					label := tr.SettingsProvidersNoModels()
					if strings.TrimSpace(state.query) != "" {
						label = tr.ChatComposerNoMatchingModels()
					}
					n.Text(ctx, label).Padding(16).FontSize(t.UIFontSize).FontWeight(400).TextColor(t.Tokens.Color("muted-foreground"))
				}
			})
		})

	})
}

func chatPermissionIcon(mode string) string {
	switch mode {
	case "codex-full-access", "claude-bypass", "grok-always-approve":
		return "ShieldOffIcon"
	case "codex-auto-review", "claude-auto", "antigravity-auto", "grok-auto":
		return "ShieldCheckIcon"
	case "claude-accept-edits", "antigravity-accept-edits":
		return "ShieldPlusIcon"
	default:
		return "ShieldQuestionMarkIcon"
	}
}

func chatUnrestrictedPermission(mode string) bool {
	return mode == "codex-full-access" || mode == "claude-bypass" || mode == "grok-always-approve"
}

func (d *desktop) chatAutoAcceptPermissions(ctx *n.Context, view *chatView) {
	t, tr := d.theme, d.tr
	input := chatConfigurationInput(view)
	entry, _ := selectedChatModel(d.chatCatalogEntries(view), input)
	if entry == nil || entry.Snapshot.SupportsAutoAcceptPermissions == nil || !*entry.Snapshot.SupportsAutoAcceptPermissions {
		return
	}
	enabled := input.AutoAcceptPermissions != nil && *input.AutoAcceptPermissions
	label := tr.ChatAutoAcceptPermissions()
	button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Children: func() {
		n.Icon(ctx, icons.Get("ShieldCheckIcon", false)).Size(16, 16)
	}}).Role(n.RoleToggleButton).Checked(enabled).TextColor(t.Tokens.Color("muted-foreground"))
	if enabled {
		green := n.Oklch(.596, .145, 163.225)
		if t.Tokens.Dark {
			green = n.Oklch(.765, .177, 163.223)
		}
		button.Background(t.Tokens.Color("muted")).TextColor(green)
	}
	t.Tooltip(ctx, button, label+"\n"+tr.ChatPermissionOpenCodeDescription())
	if button.Clicked() {
		next := !enabled
		input.AutoAcceptPermissions = &next
		d.configureChat(view, input)
	}
}

func (d *desktop) chatModePicker(ctx *n.Context, view *chatView, compact bool) {
	t, tr := d.theme, d.tr
	state := &view.configuration
	input := chatConfigurationInput(view)
	entry, _ := selectedChatModel(d.chatCatalogEntries(view), input)
	if entry == nil {
		state.permissionOpen = false
		return
	}
	snapshot := entry.Snapshot
	if snapshot.RuntimeModes == nil || (entry.Kind != "codex" && entry.Kind != "claude" && entry.Kind != "antigravity" && entry.Kind != "grok") {
		state.permissionOpen = false
		return
	}
	modes := make([]string, 0, len(*snapshot.RuntimeModes))
	for _, mode := range *snapshot.RuntimeModes {
		_, description := tr.ChatPermissionLabel(mode)
		if description != "" && strings.HasPrefix(mode, entry.Kind+"-") {
			modes = append(modes, mode)
		}
	}
	if len(modes) == 0 {
		state.permissionOpen = false
		return
	}
	mode := modes[0]
	if input.RuntimeMode != nil && slices.Contains(modes, *input.RuntimeMode) {
		mode = *input.RuntimeMode
	} else if snapshot.DefaultRuntimeMode != nil && slices.Contains(modes, *snapshot.DefaultRuntimeMode) {
		mode = *snapshot.DefaultRuntimeMode
	}
	name, _ := tr.ChatPermissionLabel(mode)
	if !compact {
		// The full-width Composer uses the shared ghost Select. Its icon-only
		// MorphPopover is used below 620 DIP.
		state.permissionOpen = false
		options := make([]u.SelectOption, 0, len(modes))
		for _, option := range modes {
			title, description := tr.ChatPermissionLabel(option)
			foreground, detail := t.Tokens.Color("foreground"), t.Tokens.Color("muted-foreground")
			if chatUnrestrictedPermission(option) {
				foreground = n.Oklch(.705, .213, 47.604)
				detail = foreground.Alpha(.8)
			}
			options = append(options, u.SelectOption{Value: option, Label: title, Foreground: foreground, Render: func(ctx *n.Context, item n.Element) {
				item.Padding(10, 12).AlignItems(n.Start)
				n.Icon(ctx, icons.Get(chatPermissionIcon(option), false)).Size(18, 18).Margin((t.UIFontSize*1.5-18)/2, 0, 0, 0).TextColor(foreground) // In the middle of the title's line.
				n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Margin(0, 0, 0, 2).Children(func() {
					n.Text(ctx, title).FillWidth().FontSize(t.UIFontSize).FontWeight(400).TextColor(foreground)
					n.Text(ctx, description).FillWidth().FontSize(t.UIFontSize).FontWeight(400).FixedLineHeight(max(16, t.UIFontSize*16/14)).TextColor(detail)
				})
			}})
		}
		before := mode
		hoverFill := n.Transparent
		if chatUnrestrictedPermission(mode) {
			hoverFill = n.Oklch(.705, .213, 47.604).Alpha(.15)
		}
		trigger := t.SelectChoiceWithOptions(ctx, &mode, options, u.SelectChoiceOptions{Label: tr.ChatRuntimeMode(), Ghost: true, Small: true, HoverFill: hoverFill, Inline: true, PanelWidth: 360, ChevronSize: 14, RenderValue: func(ctx *n.Context, text string) {
			n.Row(ctx).Grow(1).MinWidth(0).Gap(6).AlignItems(n.Center).Children(func() {
				n.Icon(ctx, icons.Get(chatPermissionIcon(mode), false)).Size(14, 14)
				label := n.Text(ctx, text).Grow(1).MinWidth(0).SingleLine().FontSize(composerFooterFontSize(t)).FontWeight(400)
				if chatUnrestrictedPermission(mode) {
					label.TextColor(n.Oklch(.705, .213, 47.604))
				}
			})
		}})
		trigger.PaddingX(10).FontSize(composerFooterFontSize(t)).FontWeight(400).
			TextColor(composerFooterForeground(t, trigger.Hovered() || trigger.FocusVisible()))
		if chatUnrestrictedPermission(before) {
			orange := n.Oklch(.705, .213, 47.604)
			trigger.TextColor(orange)
		}
		if mode != before {
			next := mode
			input.RuntimeMode = &next
			d.configureChat(view, input)
		}
		return
	}
	anchor := t.Button(ctx, u.ButtonOptions{Label: tr.ChatRuntimeMode(), Variant: u.ButtonGhost, Size: "icon-sm", Expanded: state.permissionOpen, Popup: n.PopupDialog, Children: func() { n.Icon(ctx, icons.Get(chatPermissionIcon(mode), false)).Size(16, 16) }}).Description(name)
	if chatUnrestrictedPermission(mode) {
		anchor.TextColor(n.Oklch(.705, .213, 47.604))
	}
	t.Tooltip(ctx, anchor, name)
	if anchor.Clicked() {
		state.permissionOpen = !state.permissionOpen
	}
	t.MorphPopover(ctx, &state.permissionPopover, anchor, &state.permissionOpen, 256, tr.ChatRuntimeMode(), func() {
		n.Column(ctx).FillWidth().Padding(6).Gap(2).Children(func() {
			n.Text(ctx, tr.ChatRuntimeMode()).Padding(8, 10).FontSize(t.UIFontSize).FontWeight(400).TextColor(t.Tokens.Color("muted-foreground"))
			for _, option := range modes {
				title, _ := tr.ChatPermissionLabel(option)
				row := t.PopoverOption(ctx, option, title, option == mode, false, func() {
					n.Icon(ctx, icons.Get(chatPermissionIcon(option), false)).Size(16, 16)
				}).Role(n.RoleToggleButton).Checked(option == mode).Padding(8, 10).Gap(10).FontWeight(400)
				if option == mode {
					row.Background(t.Tokens.Color("state-selected"))
				}
				if chatUnrestrictedPermission(option) {
					row.TextColor(n.Oklch(.705, .213, 47.604))
				}
				if row.Clicked() {
					next := option
					input.RuntimeMode = &next
					d.configureChat(view, input)
					state.permissionOpen = false
				}
			}
		})
	}, u.MorphPopoverOptions{Radius: u.RadiusXL, CollisionPadding: 12, TrapFocus: true, Unpadded: true})
}

// chatPickerMotion retains the outgoing screen without its input or focus owner.
// Position/height use the source spring; opacity uses its independent 120ms fade.
type chatPickerMotion struct {
	current, previous string
	changed           time.Time
	direction         float32
	height            float32
}

func (d *desktop) chatPickerTransition(ctx *n.Context, state *modelPickerState, draw func(string, bool)) {
	motion := &state.motion
	key := state.screen
	if key == "" {
		key = "main"
	}
	first := motion.current == ""
	changed := !first && motion.current != key
	if first {
		motion.current = key
	}
	if changed {
		depth := func(value string) int {
			switch value {
			case "models":
				return 2
			case "providers":
				return 1
			default:
				return 0
			}
		}
		motion.direction = 1
		if depth(key) < depth(motion.current) {
			motion.direction = -1
		}
		motion.previous, motion.current, motion.changed = motion.current, key, ctx.Now()
	}
	if ctx.Preferences().ReduceMotion {
		motion.previous = ""
	}
	elapsed := ctx.Now().Sub(motion.changed)
	fade := float32(1)
	if motion.previous != "" {
		fade = min(1, max(0, float32(elapsed)/float32(120*time.Millisecond)))
		if fade >= 1 {
			motion.previous = ""
		} else {
			ctx.AnimationFrame()
		}
	}
	frame := n.Box(ctx).Key("picker-screen-motion").FillWidth().Clip()
	spring := n.Animation{Spring: n.SpringOptions{Stiffness: 360, Damping: 32, Mass: .6}}
	if ctx.Preferences().ReduceMotion {
		spring = n.Animation{Duration: -1}
	}
	if changed {
		frame.Jump("enter-x", 16*motion.direction)
		frame.Jump("exit-x", 0)
	}
	x := float32(0)
	if !first {
		x = frame.AnimateTo("enter-x", 0, spring)
	}
	frame.Children(func() {
		if motion.previous != "" {
			old := n.Column(ctx).Key("exit:"+motion.previous).Absolute().Left(0).Top(0).FillWidth().IgnoreInput(true).AccessHidden(true).Opacity(1-fade).Translate(frame.AnimateTo("exit-x", -16*motion.direction, spring), 0)
			old.Children(func() { draw(motion.previous, true) })
		}
		current := n.Column(ctx).Key("active:"+key).FillWidth().Shrink(0).Opacity(fade).Translate(x, 0)
		current.Children(func() { draw(key, false) })
		if height := current.Bounds().H; height > 0 {
			if first || motion.height == 0 {
				frame.Jump("height", height)
			}
			motion.height = height
		} else {
			ctx.AnimationFrame()
		}
	})
	if motion.height > 0 {
		frame.Height(frame.AnimateTo("height", motion.height, spring))
	}
}

func (d *desktop) toggleChatPlan(view *chatView) bool {
	if view.configuration.busy {
		return false
	}
	input := chatConfigurationInput(view)
	mode := "plan"
	if input.InteractionMode != nil && *input.InteractionMode == "plan" {
		mode = "default"
	}
	return d.setChatPlanMode(view, mode)
}
func (d *desktop) setChatPlanMode(view *chatView, mode string) bool {
	input := chatConfigurationInput(view)
	if mode == "plan" {
		entry, _ := selectedChatModel(d.chatCatalogEntries(view), input)
		if entry == nil || entry.Snapshot.SupportsPlan == nil || !*entry.Snapshot.SupportsPlan {
			return false
		}
	}
	input.InteractionMode = &mode
	d.configureChat(view, input)
	return true
}
func (d *desktop) chatPlanBadge(ctx *n.Context, view *chatView) {
	state := &view.configuration
	input := chatConfigurationInput(view)
	if input.InteractionMode == nil || *input.InteractionMode != "plan" {
		state.planBurst.Reset()
		return
	}
	if state.planBurst.Active() && !state.busy && state.planBurstDone {
		state.planBurst.Reset()
		state.planBurstDone = false
	}
	color := n.RGB(96, 165, 250)
	if !d.theme.Tokens.Dark {
		color = n.RGB(37, 99, 235)
	}
	d.theme.BubbleBurst(ctx, &state.planBurst, color, state.busy, func() { state.planBurstDone = true; d.setChatPlanMode(view, "default") }, func(burst func(), bursting bool) {
		button := d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.ChatComposerExitPlanModeLabel(), Variant: u.ButtonSecondary, Size: "icon-sm", Disabled: state.busy || bursting, Children: func() { n.Icon(ctx, icons.Get("Task01Icon", false)).Size(16, 16) }}).Role(n.RoleToggleButton).Checked(true).TextColor(color).Background(d.theme.Tokens.Color("muted"))
		d.theme.Tooltip(ctx, button, d.tr.ChatComposerExitPlanMode())
		if button.Hovered() || button.FocusVisible() {
			button.Children(func() {
				n.Box(ctx).Absolute().Left(0).Top(0).Fill().Radius(u.RadiusLG).Background(d.theme.Tokens.Color("background")).Center().IgnoreInput(true).AccessHidden(true).Children(func() {
					n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(16, 16).TextColor(d.theme.Tokens.Color("foreground"))
				})
			})
		}
		if button.Clicked() {
			burst()
		}
	})
}

// rankedChatModels mirrors the shared picker ranking while retaining catalog order for ties.
func rankedChatModels(models []c.ProviderModel, query, provider string) []c.ProviderModel {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return slices.Clone(models)
	}
	type match struct {
		model c.ProviderModel
		score int
	}
	matches := []match{}
	for _, model := range models {
		score := 1000
		for i, field := range []string{model.Name, model.ID, provider, providerModelSource(model)} {
			field = strings.ToLower(field)
			switch {
			case field == query:
				score = min(score, i)
			case strings.HasPrefix(field, query):
				score = min(score, i+4)
			case strings.Contains(field, query):
				score = min(score, i+8)
			}
		}
		if score < 1000 {
			matches = append(matches, match{model, score})
		}
	}
	slices.SortStableFunc(matches, func(a, b match) int { return a.score - b.score })
	result := make([]c.ProviderModel, len(matches))
	for i, item := range matches {
		result[i] = item.model
	}
	return result
}

// chatHostAccounts returns an instance's accounts on the Chat's execution
// host, and whether they are known. It reads them again once they are older
// than fresh; zero keeps what was read.
func (d *desktop) chatHostAccounts(view *chatView, instance string, fresh time.Duration) (c.ProviderAccountState, bool) {
	host, ok := d.chatViewHost(view)
	if !ok {
		return c.ProviderAccountState{}, false
	}
	key := host.Kind
	if host.ConnectionProfileID != nil {
		key += ":" + *host.ConnectionProfileID
	}
	state := &view.configuration
	if !state.accountLoading && (state.accountHost != key || fresh > 0 && time.Since(state.accountLoaded) > fresh) {
		state.accountLoading = true
		go func() {
			req, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			defer cancel()
			accounts, err := d.client.ListHostProviderAccounts(req, host)
			mygo.RunOnMain(func() {
				state.accountLoading = false
				state.accountHost, state.accountLoaded = key, time.Now()
				if err == nil {
					state.accounts = accounts
				} else {
					state.accounts = nil
				}
				d.window.Invalidate()
			})
		}()
	}
	if state.accountHost != key {
		return c.ProviderAccountState{}, false
	}
	i := slices.IndexFunc(state.accounts, func(a c.ProviderAccountState) bool { return a.ProviderInstanceID == instance })
	if i < 0 {
		return c.ProviderAccountState{}, false
	}
	return state.accounts[i], true
}

// chatDetailsAccount shows the account the Chat runs on, from the account
// catalog of its worktree's execution host.
func (d *desktop) chatDetailsAccount(ctx *n.Context, view *chatView) bool {
	input := chatConfigurationInput(view)
	if input.ProviderInstanceID == "" || d.data == nil || view.snapshot.Thread.SideMode == c.ChatSideModeReadOnly || d.chatConfigurationLoading(view) {
		return false
	}
	accounts, ok := d.chatHostAccounts(view, input.ProviderInstanceID, 30*time.Second)
	if !ok {
		return false
	}
	thread := view.snapshot.Thread
	locked := thread.ConfigurationLocked || thread.MessageCount > 0
	var value *string
	if len(input.ProviderAccountID) > 0 && string(input.ProviderAccountID) != "null" {
		var id string
		if json.Unmarshal(input.ProviderAccountID, &id) == nil {
			value = &id
		}
	} else if len(input.ProviderAccountID) == 0 && !locked {
		value = accounts.NewWorkAccount(d.accountProject(thread.WorktreeID))
	}
	// A started Chat can move to another account of its instance: its next
	// Turn continues there.
	disabled := thread.ArchivedAt != nil || view.composerHeld
	return d.detailsAccountChoice(ctx, accounts, thread.WorktreeID, value, disabled, "", func(next *string) {
		input := chatConfigurationInput(view)
		if input.ProviderInstanceID != accounts.ProviderInstanceID {
			return
		}
		input.ProviderAccountID = json.RawMessage("null")
		if next != nil {
			input.ProviderAccountID, _ = json.Marshal(*next)
		}
		d.configureChat(view, input)
	})
}

// detailsAccountChoice is the details card's row for the account an agent
// runs on, nil for the system's own sign-in, and the choice of another. It
// shows only where the instance has accounts of Hearth's, or runs on one
// that is gone, and not where all agents share one sign-in. Its last item makes
// the account the one new work of the Worktree's Project starts on, or undoes it.
func (d *desktop) detailsAccountChoice(ctx *n.Context, accounts c.ProviderAccountState, worktree string, current *string, disabled bool, disabledReason string, choose func(*string)) bool {
	// projectDefault is the value of the item that sets or clears the
	// Project's account; accounts are UUIDs, so none can equal it.
	const projectDefault = "project-default"
	value := providerAccountOption(current)
	missing := current != nil && !slices.ContainsFunc(accounts.Accounts, func(a c.ProviderManagedAccountSummary) bool { return a.AccountID == *current })
	if len(accounts.Accounts) == 0 && !missing || c.ProviderSharesLogin(accounts.Provider) {
		return false
	}
	t, tr := d.theme, d.tr
	project := d.accountProject(worktree)
	projectAccount, projectSet := accounts.ProjectAccount(project)
	isProjectDefault := projectSet && core.SameValue(projectAccount, current)
	options, names := d.providerAccountOptions(accounts, func(id *string) string {
		if projectSet && core.SameValue(projectAccount, id) {
			return tr.SettingsProviderAccountsProjectDefault()
		}
		return ""
	})
	if project != "" && !missing {
		label := tr.SettingsProviderAccountsSetProjectDefault()
		if isProjectDefault {
			label = tr.SettingsProviderAccountsClearProjectDefault()
		}
		options = append(options, u.SelectOption{Value: projectDefault, Label: label, SeparatorBefore: true})
	}
	label := names[value]
	if missing {
		label = providerAccountName{label: tr.ChatComposerAccountUnavailable(), name: tr.ChatComposerAccountUnavailable()}
	}
	choice := t.SelectChoiceWithOptions(ctx.Key("details-account"), &value, options, u.SelectChoiceOptions{
		Label: tr.ChatComposerAccount(), Ghost: true, MatchTriggerWidth: true, Disabled: disabled, Controlled: true,
		RenderValue: func(c *n.Context, _ string) {
			// The gap of the card's other rows, so the icons share one column.
			n.Row(c).Grow(1).MinWidth(0).Gap(6).AlignItems(n.Center).Children(func() {
				n.Icon(c, icons.Get("UserCircleIcon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
				providerAccountNameText(c, label).FontWeight(400)
			})
		},
		OnValueChange: func(next []string) {
			if len(next) != 1 || next[0] == value {
				return
			}
			if next[0] == projectDefault {
				input := c.ProviderAccountProjectInput{ProviderInstanceID: accounts.ProviderInstanceID, ProjectID: project, FollowDefault: isProjectDefault}
				if !isProjectDefault {
					input.AccountID = current
				}
				d.setProjectAccount(input)
				return
			}
			choose(providerAccountFromOption(next[0]))
		},
	})
	if disabled && disabledReason != "" {
		t.Tooltip(ctx, choice, disabledReason)
	}
	return true
}

// configureUnboundChat applies a choice made before any Chat exists. There is
// nothing to save it to yet, so it becomes what a new Chat starts with.
func (d *desktop) configureUnboundChat(view *chatView, input c.ChatThreadConfigurationInput) {
	before := view.snapshot.Thread
	thread := before
	if input.ProviderInstanceID != "" {
		provider := input.ProviderInstanceID
		thread.ProviderInstanceID = &provider
	}
	if input.ModelID != "" {
		model := input.ModelID
		thread.ModelID = &model
	}
	thread.ModelOptions = maps.Clone(input.ModelOptions)
	if input.RuntimeMode != nil {
		thread.RuntimeMode = *input.RuntimeMode
	}
	if input.AutoAcceptPermissions != nil {
		thread.AutoAcceptPermissions = *input.AutoAcceptPermissions
	}
	if input.InteractionMode != nil {
		thread.InteractionMode = *input.InteractionMode
	}
	view.snapshot.Thread = thread
	d.chat.selectionSequence++
	d.rememberChatSelection(c.ExecutionHost{Kind: "local"}, before, thread, d.chat.selectionSequence)
	if d.window != nil {
		d.window.Invalidate()
	}
}
