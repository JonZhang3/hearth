package main

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type nativeProviderHistoryDialog struct {
	dialog                               u.DialogState
	open, loading, previewing, importing bool
	focusSearch                          bool
	importingKey                         string
	previews                             map[string]c.ProviderHistoryPreview
	worktree, group, query, filter       string
	list                                 c.ProviderHistoryList
	selected                             *c.ProviderHistorySession
	preview                              *c.ProviderHistoryPreview
	err, previewErr                      error
	cancelList, cancelPreview            context.CancelFunc
	listRequest, previewRequest          context.Context
}

// canBrowseWorktreeHistory reports a local Worktree, whose Provider sessions
// live on this computer.
func (d *desktop) canBrowseWorktreeHistory(id string) bool {
	project, worktree := d.worktreeByID(id)
	if worktree == nil {
		return false
	}
	binding := worktreeBinding(*project, *worktree)
	return binding == nil || binding.Host.Kind == "local"
}

// openProviderHistoryIn lists the Provider sessions that can resume in a
// Worktree; an imported one opens there as its own Chat.
func (d *desktop) openProviderHistoryIn(worktree, group string) {
	if !d.canBrowseWorktreeHistory(worktree) || !d.worktreeAvailable(worktree) {
		return
	}
	state := &d.providerHistoryDialog
	state.open, state.loading, state.previewing = true, false, false
	state.worktree, state.group = worktree, group
	state.query, state.filter = "", "all"
	state.focusSearch = true
	d.loadChatCatalog()
	state.list = c.ProviderHistoryList{}
	state.err, state.previewErr = nil, nil
	d.loadProviderHistoryList()
}

func (d *desktop) cancelProviderHistoryReads() {
	state := &d.providerHistoryDialog
	if state.cancelList != nil {
		state.cancelList()
		state.cancelList, state.listRequest = nil, nil
	}
	if state.cancelPreview != nil {
		state.cancelPreview()
		state.cancelPreview, state.previewRequest = nil, nil
	}
}

func (d *desktop) loadProviderHistoryList() {
	state := &d.providerHistoryDialog
	d.cancelProviderHistoryReads()
	state.selected, state.preview, state.previewErr, state.previewing = nil, nil, nil, false
	state.previews = make(map[string]c.ProviderHistoryPreview)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	state.cancelList, state.listRequest = cancel, ctx
	state.loading, state.err = true, nil
	input := c.ProviderHistoryRequest{WorktreeID: state.worktree}
	go func() {
		var result c.ProviderHistoryList
		err := d.client.Request(ctx, "chat.providerHistory.list", input, &result)
		mygo.RunOnMain(func() {
			if state.listRequest != ctx || !state.open {
				return
			}
			cancel()
			state.cancelList, state.listRequest = nil, nil
			state.loading, state.err = false, err
			if err == nil {
				result.Sessions = slices.DeleteFunc(result.Sessions, func(row c.ProviderHistorySession) bool {
					return row.ImportedThreadID != ""
				})
				if state.filter != "all" && !slices.ContainsFunc(result.Sessions, func(row c.ProviderHistorySession) bool {
					return row.ProviderInstanceID == state.filter
				}) {
					state.filter = "all"
				}
				state.list = result
			}
			d.window.Invalidate()
		})
	}()
}

func providerHistoryUIKey(row c.ProviderHistorySession) string {
	return row.ProviderInstanceID + ":" + row.SessionKey
}

func (d *desktop) toggleProviderHistoryPreview(row c.ProviderHistorySession) {
	state := &d.providerHistoryDialog
	key := providerHistoryUIKey(row)
	if state.selected != nil && providerHistoryUIKey(*state.selected) == key {
		if state.cancelPreview != nil {
			state.cancelPreview()
			state.cancelPreview, state.previewRequest = nil, nil
		}
		state.selected, state.preview, state.previewErr = nil, nil, nil
		state.previewing = false
		return
	}
	if cached, ok := state.previews[key]; ok {
		if state.cancelPreview != nil {
			state.cancelPreview()
			state.cancelPreview, state.previewRequest = nil, nil
		}
		state.selected, state.preview, state.previewErr = &row, &cached, nil
		state.previewing = false
		return
	}
	d.loadProviderHistoryPreview(row)
}

func (d *desktop) loadProviderHistoryPreview(row c.ProviderHistorySession) {
	state := &d.providerHistoryDialog
	if state.cancelPreview != nil {
		state.cancelPreview()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	state.cancelPreview, state.previewRequest = cancel, ctx
	state.selected, state.preview = &row, nil
	state.previewing, state.previewErr = true, nil
	input := c.ProviderHistoryRequest{WorktreeID: state.worktree, ProviderInstanceID: row.ProviderInstanceID, SessionKey: row.SessionKey}
	go func() {
		var result c.ProviderHistoryPreview
		err := d.client.Request(ctx, "chat.providerHistory.preview", input, &result)
		mygo.RunOnMain(func() {
			if state.previewRequest != ctx || !state.open {
				return
			}
			cancel()
			state.cancelPreview, state.previewRequest = nil, nil
			state.previewing, state.previewErr = false, err
			if err == nil {
				state.preview = &result
				state.previews[providerHistoryUIKey(row)] = result
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) importSelectedProviderHistory(row c.ProviderHistorySession) {
	state := &d.providerHistoryDialog
	if state.importing || d.worktreeBusy(state.worktree) {
		return
	}
	state.importing, state.importingKey, state.err = true, providerHistoryUIKey(row), nil
	input := c.ProviderHistoryRequest{WorktreeID: state.worktree, ProviderInstanceID: row.ProviderInstanceID,
		SessionKey: row.SessionKey, TargetGroupID: state.group, TabID: uuid.NewString()}
	var result c.ChatTabCreateResult
	d.enqueueWorktreeOperation(state.worktree, func(ctx context.Context) (*c.WorktreeSession, error) {
		// The import creates a Chat. A local timeout bounds only dispatch, so a
		// slow import that commits is still presented instead of reported failed.
		ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
		defer cancel()
		err := d.client.RequestWrite(ctx, "chat.providerHistory.import", input, &result)
		return result.WorktreeSession, err
	}, func(err error) {
		state.importing, state.importingKey, state.err = false, "", err
		if err == nil {
			state.open = false
			view := d.chat.views[result.Snapshot.Thread.ID]
			if view == nil {
				view = &chatView{}
				d.chat.views[result.Snapshot.Thread.ID] = view
			}
			d.acceptChat(view, result.Snapshot)
			// Resumed from a Project's menu, the Chat may belong to a
			// Worktree that is not shown yet.
			if current := d.presentedWorktreeSession(); current == nil || current.WorktreeID != input.WorktreeID {
				d.selectWorktree(input.WorktreeID)
			}
		}
	})
}

func (d *desktop) renderProviderHistoryDialog(ctx *n.Context) {
	state, t, tr := &d.providerHistoryDialog, d.theme, d.tr
	if !state.open && (state.cancelList != nil || state.cancelPreview != nil) {
		d.cancelProviderHistoryReads()
	}
	t.DialogContent(ctx, &state.dialog, &state.open, u.DialogOptions{Title: tr.ProviderHistoryTitle(),
		Description: tr.ProviderHistoryDescription(), CloseLabel: tr.CommonClose(), Width: 768, FlushBody: true,
		AllowDismiss: func(u.DialogDismissReason) bool { return !state.importing }}, func(panel n.Element) {
		panel.Padding(0).Clip()
		n.Column(ctx).FillWidth().Shrink(0).Gap(16).Children(func() {
			t.DialogHeader(ctx).Padding(20, 48, 0, 20).Children(func() {
				t.DialogTitle(ctx, tr.ProviderHistoryTitle())
				t.DialogDescription(ctx, tr.ProviderHistoryDescription()).Wrap()
			})
			d.providerHistoryControls(ctx, state)
		})
		d.providerHistoryRows(ctx, state)
	})
}

func (d *desktop) providerHistoryControls(ctx *n.Context, state *nativeProviderHistoryDialog) {
	t, tr := d.theme, d.tr
	n.Row(ctx).FillWidth().MinWidth(0).PaddingX(20).Gap(8).AlignItems(n.Center).Children(func() {
		n.Box(ctx).Grow(1).MinWidth(0).Children(func() {
			input := t.Input(ctx, &state.query, u.FieldOptions{Label: tr.ProviderHistorySearch(), Placeholder: tr.ProviderHistorySearch()}).Padding(4, 12, 4, 36)
			if state.focusSearch && state.open {
				input.Focus()
				state.focusSearch = false
			}
			n.Box(ctx).Absolute().Left(12).Top(8).IgnoreInput(true).Children(func() {
				n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16).TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
			})
		})
		options := []u.SelectOption{{Value: "all", Label: tr.ProviderHistoryAllAgents()}}
		seen := map[string]bool{}
		for _, row := range state.list.Sessions {
			if seen[row.ProviderInstanceID] {
				continue
			}
			seen[row.ProviderInstanceID] = true
			options = append(options, u.SelectOption{Value: row.ProviderInstanceID, Label: row.ProviderName, Render: func(c *n.Context, item n.Element) {
				item.Justify(n.Start).Gap(8)
				assets.ProviderLogo(c, row.ProviderKind, t.Tokens.Dark).Size(16, 16).Shrink(0).AccessHidden(true)
				n.Text(c, row.ProviderName).Grow(1).MinWidth(0).SingleLine()
			}})
		}
		n.Box(ctx).Width(176).Shrink(0).Children(func() {
			t.SelectChoiceWithOptions(ctx, &state.filter, options, u.SelectChoiceOptions{Label: tr.ProviderHistoryAgentFilter(), MatchTriggerWidth: true})
		})
		button := t.Button(ctx, u.ButtonOptions{Label: tr.ProviderHistoryRefresh(), Size: "icon", Variant: u.ButtonOutline, Disabled: state.loading || state.importing, Children: func() {
			t.RefreshIcon(ctx, state.loading)
		}}).Busy(state.loading).Shrink(0)
		if t.Tooltip(ctx, button, tr.ProviderHistoryRefresh()).Clicked() {
			d.loadProviderHistoryList()
		}
	})
}

func (d *desktop) providerHistoryRows(ctx *n.Context, state *nativeProviderHistoryDialog) {
	t, tr := d.theme, d.tr
	_, height := ctx.Size()
	// Leave room for the filters and the inset window controls when a long
	// history fills the dialog at minimum window height.
	t.DialogScrollBody(ctx, u.DialogScrollBodyOptions{Unpadded: true}).MinHeight(192).MaxHeight(min(520, max(192, height-212))).PaddingX(8).Children(func() {
		if state.loading {
			d.providerHistoryListStatus(ctx, tr.ProviderHistoryLoading(), true)
			return
		}
		query := strings.ToLower(strings.TrimSpace(state.query))
		count := 0
		for _, row := range state.list.Sessions {
			if state.filter != "all" && row.ProviderInstanceID != state.filter {
				continue
			}
			modelID := row.ModelID
			if preview := state.previews[providerHistoryUIKey(row)]; preview.ModelID != "" {
				modelID = preview.ModelID
			}
			modelName := modelID
			if modelID != "" {
				_, model := selectedChatModel(d.chat.catalog, c.ChatThreadConfigurationInput{ProviderInstanceID: row.ProviderInstanceID, ModelID: modelID})
				if model != nil && model.Name != "" {
					modelName = model.Name
				}
			}
			if query != "" && !strings.Contains(strings.ToLower(row.Title+" "+row.ProviderName+" "+modelName+" "+modelID), query) {
				continue
			}
			if count > 0 {
				n.Box(ctx.Key(providerHistoryUIKey(row) + "-separator")).FillWidth().Height(1).Background(t.Tokens.Color("edge")).AccessHidden(true)
			}
			d.providerHistoryRow(ctx.Key(providerHistoryUIKey(row)), state, row, modelName, modelID)
			count++
		}
		if count == 0 {
			d.providerHistoryListStatus(ctx, tr.ProviderHistoryEmpty(), false)
		}
		if state.err != nil || len(state.list.Failures) > 0 {
			n.Column(ctx).FillWidth().Margin(8, 12, 0, 12).Padding(8, 12).Gap(4).Radius(u.RadiusMD).
				Border(1, t.Tokens.Color("destructive").Alpha(.3)).Background(t.Tokens.Color("destructive").Alpha(.05)).Role(n.RoleStatus).Children(func() {
				if state.err != nil {
					n.Text(ctx, tr.UserError(state.err, "userErrors.chat")).Wrap().TextColor(t.Tokens.Color("destructive"))
				}
				for _, failure := range state.list.Failures {
					n.Text(ctx, failure.ProviderName+" · "+failure.Message).Wrap().TextColor(t.Tokens.Color("destructive"))
				}
			})
		}
	})
}

func (d *desktop) providerHistoryListStatus(ctx *n.Context, label string, loading bool) {
	t := d.theme
	group := n.Column(ctx).FillWidth().Height(160).Center().Gap(8).Role(n.RoleStatus)
	if loading {
		group.Row()
	}
	group.Children(func() {
		if loading {
			t.Spinner(ctx, label).Size(16, 16).AccessHidden(true)
		} else {
			n.Icon(ctx, icons.Get("Chat01Icon", false)).Size(20, 20).TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
		}
		n.Text(ctx, label).TextColor(t.Tokens.Color("muted-foreground"))
	})
}

func (d *desktop) providerHistoryRow(ctx *n.Context, state *nativeProviderHistoryDialog, row c.ProviderHistorySession, modelName, modelID string) {
	t, tr := d.theme, d.tr
	key := providerHistoryUIKey(row)
	expanded := state.selected != nil && providerHistoryUIKey(*state.selected) == key
	count := row.MessageCount
	if preview, ok := state.previews[key]; ok {
		count = &preview.MessageCount
	}
	n.Column(ctx).FillWidth().MinWidth(0).Children(func() {
		frame := n.Row(ctx).FillWidth().MinWidth(0).Margin(4, 0).AlignItems(n.Center).Radius(u.RadiusMD)
		if expanded {
			frame.Background(t.Tokens.Color("state-selected"))
		} else if frame.Hovered() {
			frame.Background(t.Tokens.Color("state-hover"))
		}
		frame.Children(func() {
			toggle := t.Button(ctx.Key("expand"), u.ButtonOptions{Label: row.Title, Variant: u.ButtonGhost, Expanded: expanded, Children: func() {
				assets.ProviderLogo(ctx, row.ProviderKind, t.Tokens.Dark).Size(16, 16).Shrink(0).AccessHidden(true)
				n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
					n.Text(ctx, row.Title).FillWidth().SingleLine().FontWeight(500)
					n.Row(ctx).FillWidth().MinWidth(0).Gap(6).AlignItems(n.Center).Children(func() {
						tone := t.Tokens.Color("muted-foreground")
						detail := func(value string) n.Element {
							return n.Text(ctx, value).MinWidth(0).SingleLine().FontWeight(400).FontSize(t.CaptionFontSize()).TextColor(tone)
						}
						detail(row.ProviderName).Shrink(0)
						if count != nil {
							detail("·").AccessHidden(true)
							detail(tr.ProviderHistoryMessageCount(*count)).Shrink(0)
						}
						if stamp, err := time.Parse(time.RFC3339, row.UpdatedAt); err == nil {
							detail("·").AccessHidden(true)
							t.Tooltip(ctx, detail(d.sidebarChatRelativeTime(stamp, ctx.Now())).Shrink(0), stamp.Local().Format("2006-01-02 15:04:05"))
						}
						if modelID != "" {
							detail("·").AccessHidden(true)
							t.Tooltip(ctx, detail(modelName), modelID)
						}
					})
				})
				angle := float32(0)
				if expanded {
					angle = 90
				}
				arrow := n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("muted-foreground")).AccessHidden(true)
				arrow.Rotate(arrow.AnimateTo("disclosure", angle, t.Tokens.Animation("motion-fast", "easing-standard")))
			}}).Expanded(expanded).Grow(1).MinWidth(0).Height(t.UIFontSize*2 + 34).Padding(12).Gap(12).Radius(u.RadiusMD).Justify(n.Start).Background(n.Transparent)
			if toggle.Clicked() {
				d.toggleProviderHistoryPreview(row)
			}
			d.providerHistoryRestoreButton(ctx.Key("restore"), state, row, true).Margin(0, 8, 0, 0)
		})
		if expanded {
			d.providerHistoryPreview(ctx.Key("preview"), state, row)
		}
	})
}

func (d *desktop) providerHistoryRestoreButton(ctx *n.Context, state *nativeProviderHistoryDialog, row c.ProviderHistorySession, compact bool) n.Element {
	t, tr := d.theme, d.tr
	label := tr.ProviderHistoryRestore()
	options := u.ButtonOptions{Label: label, Variant: u.ButtonSecondary, Size: "sm", Disabled: state.importing || state.group == "", Children: func() {
		if state.importingKey == providerHistoryUIKey(row) {
			t.Spinner(ctx, tr.ProviderHistoryImporting()).Size(16, 16).AccessHidden(true)
		} else {
			n.Icon(ctx, icons.Get("PlayIcon", false)).Size(16, 16).AccessHidden(true)
		}
		if !compact {
			n.Text(ctx, label)
		}
	}}
	if compact {
		options.Variant, options.Size = u.ButtonGhost, "icon-sm"
	}
	button := t.Button(ctx, options).Shrink(0)
	if compact {
		t.Tooltip(ctx, button, label)
	}
	if button.Clicked() {
		d.importSelectedProviderHistory(row)
	}
	return button
}

func (d *desktop) providerHistoryPreview(ctx *n.Context, state *nativeProviderHistoryDialog, row c.ProviderHistorySession) {
	t, tr := d.theme, d.tr
	n.Column(ctx).AlignSelf(n.Stretch).MinWidth(0).Margin(0, 40, 12, 40).Padding(12, 0, 0, 0).Gap(12).Children(func() {
		switch {
		case state.previewErr != nil:
			n.Column(ctx).FillWidth().MinHeight(80).Center().Gap(8).Children(func() {
				t.FieldError(ctx, tr.UserError(state.previewErr, "userErrors.chat"))
				if t.Button(ctx, u.ButtonOptions{Label: tr.ProviderHistoryRetry(), Variant: u.ButtonOutline, Size: "xs"}).Clicked() {
					d.loadProviderHistoryPreview(row)
				}
			})
		case state.previewing || state.preview == nil:
			n.Row(ctx).FillWidth().MinHeight(80).Center().Gap(8).Role(n.RoleStatus).Children(func() {
				t.Spinner(ctx, tr.ProviderHistoryPreviewLoading()).Size(14, 14).AccessHidden(true)
				n.Text(ctx, tr.ProviderHistoryPreviewLoading()).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			})
		default:
			preview := state.preview
			if preview.FirstPrompt != nil {
				d.providerHistoryPreviewSection(ctx.Key("first-prompt"), tr.ProviderHistoryFirstPrompt(), []c.ProviderHistoryPreviewMessage{*preview.FirstPrompt})
			}
			if len(preview.RecentMessages) > 0 {
				d.providerHistoryPreviewSection(ctx.Key("recent"), tr.ProviderHistoryRecentMessages(), preview.RecentMessages)
			} else {
				n.Text(ctx, tr.ProviderHistoryNoPreview()).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			}
			n.Row(ctx).FillWidth().Justify(n.End).Children(func() { d.providerHistoryRestoreButton(ctx.Key("restore"), state, row, false) })
		}
	})
}

func (d *desktop) providerHistoryPreviewSection(ctx *n.Context, label string, messages []c.ProviderHistoryPreviewMessage) {
	t, tr := d.theme, d.tr
	n.Column(ctx).FillWidth().MinWidth(0).Gap(4).Children(func() {
		n.Text(ctx, label).FontWeight(500).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
		for i, message := range messages {
			if i > 0 {
				n.Box(ctx).FillWidth().Height(1).Background(t.Tokens.Color("edge")).AccessHidden(true)
			}
			role := tr.ProviderHistoryAgentRole()
			if message.Role == "user" {
				role = tr.ProviderHistoryUserRole()
			}
			var top, bottom float32
			if i > 0 {
				top = 4
			}
			if i < len(messages)-1 {
				bottom = 4
			}
			n.Column(ctx.Key(i)).FillWidth().Gap(2).Padding(top, 0, bottom, 0).Children(func() {
				n.Text(ctx, role).FontWeight(500).FontSize(t.UIFontSize - 3).TextColor(t.Tokens.Color("muted-foreground"))
				n.Text(ctx, message.Content).FillWidth().MinWidth(0).FontSize(t.CaptionFontSize()).FixedLineHeight(t.UIFontSize + 4).Wrap().MaxLines(4)
			})
		}
	})
}
