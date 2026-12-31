package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"golang.org/x/text/unicode/norm"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

var chatPlanHeading = regexp.MustCompile(`(?m)^[ \t]{0,3}#{1,6}[ \t]+([^\r\n]+)`)

// Match the portable Markdown filename offered by the desktop Plan card.
func chatPlanFilename(title string) string {
	var name strings.Builder
	units := 0
	for _, r := range norm.NFKC.String(title) {
		if unicode.IsSpace(r) || r < 32 || strings.ContainsRune(`/\:*?"<>|-`, r) {
			r = '-'
			if name.Len() == 0 || strings.HasSuffix(name.String(), "-") {
				continue
			}
		}
		units += utf16.RuneLen(r)
		if units > 80 {
			break
		}
		name.WriteRune(r)
	}
	base := strings.TrimRight(name.String(), "-")
	if base == "" {
		base = "plan"
	}
	return base + ".md"
}

// Stage the export beside its destination so a failed write preserves an existing file.
func writeChatPlan(path, document string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".hearth-plan-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.WriteString(document)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func activeChatPlan(view *chatView) (c.ChatPlanRequest, *c.ChatMessage) {
	var request c.ChatPlanRequest
	if view.snapshot == nil || view.snapshot.Thread.Status == "running" || len(view.snapshot.Thread.PlanExecution) != 0 ||
		json.Unmarshal(view.snapshot.Thread.PendingPlanRequest, &request) != nil || request.ID == "" ||
		view.snapshot.ActivePlan == nil || view.snapshot.ActivePlan.ID != request.MessageID {
		return request, nil
	}
	return request, view.snapshot.ActivePlan
}

type chatPlanDisclosure struct {
	expanded bool
	// height is the plan body's last measured height, and body the text it measured; zero until it is drawn.
	height  float32
	body    string
	reading chatPlanReadingPosition
}

type chatPlanCopyFeedback struct {
	until time.Time
	error string
}

func (d *desktop) chatPlanMessage(ctx *n.Context, view *chatView, message c.ChatMessage, footer *chatResponseFooter) bool {
	if message.Role != "assistant" || message.Stream == "reasoning" {
		return false
	}
	before, document, after, complete := core.ProposedPlan(message.Content)
	if message.ProposedPlan {
		before, document, after, complete = "", strings.TrimSpace(message.Content), "", true
	}
	streaming := message.Status == "streaming" || message.Status == "running"
	if document == "" && (!streaming || !message.ProposedPlan) || !complete && !streaming {
		return false
	}
	title, body := "", document
	if match := chatPlanHeading.FindStringSubmatchIndex(body); match != nil {
		title = strings.TrimSpace(body[match[2]:match[3]])
		body = strings.TrimSpace(strings.TrimSpace(body[:match[0]]) + "\n\n" + strings.TrimSpace(body[match[1]:]))
	}
	if view.planDisclosures == nil {
		view.planDisclosures = make(map[string]*chatPlanDisclosure)
	}
	state := view.planDisclosures[message.ID]
	if state == nil {
		state = &chatPlanDisclosure{}
		view.planDisclosures[message.ID] = state
	}
	t := d.theme
	collapse := t.Tokens.Animation("motion-base", "easing-emphasized")
	// Sixteen lines of chat Markdown body text.
	const previewHeight = 16 * 24
	// A streaming or unmeasured plan stops at its preview height, so it settles closed without moving.
	long := streaming || state.height == 0 || state.height > previewHeight
	open := state.expanded || !long
	markdown := func(key, text string) {
		if text != "" {
			copy := message
			copy.ID, copy.Content = message.ID+":"+key, text
			if streaming {
				copy.Status = "streaming"
				if key == "before" {
					copy.Status = "done"
				}
			}
			d.chatMarkdown(ctx.Key(key), view, copy)
		}
	}
	const radius = 24
	padding := float32(16)
	if width, _ := ctx.Size(); width >= 640 {
		padding = 20
	}
	surface := t.Tokens.Color("raised")
	root := n.Column(ctx.Key(message.ID)).FillWidth().Gap(12)
	root.Children(func() {
		markdown("before", before)
		card := n.Column(ctx.Key("card")).FillWidth().Clip().Radius(radius).Border(1, t.Tokens.Color("edge-strong")).Background(surface).Padding(0, 0, padding, 0)
		copyFeedback := n.Local(card, "copy-feedback", func() chatPlanCopyFeedback { return chatPlanCopyFeedback{} })
		card.Children(func() {
			header := n.Row(ctx.Key("header")).Sticky().Top(0).AlignItems(n.Center).Gap(12).FillWidth().Padding(padding, padding, 16, padding)
			header.Draw(func(p *n.Painter, bounds n.Rect) {
				if bounds.Y > card.Bounds().Y+1.5 {
					u.PaintGlass(p, bounds, 0, [4]float32{}, 12, surface, .95)
					p.Fill(n.Rect{X: bounds.X, Y: bounds.Y + bounds.H - 1, W: bounds.W, H: 1}, t.Tokens.Color("edge"), 0)
				}
			})
			header.Children(func() {
				n.Row(ctx).Grow(1).MinWidth(0).AlignItems(n.Center).Gap(8).Children(func() {
					t.Badge(ctx, u.BadgeOptions{Label: d.tr.PlanUiLabel(), Variant: u.ButtonSecondary}).Shrink(0)
					n.Text(ctx, toolText(title, d.tr.PlanUiLabel())).Role(n.RoleHeading).Level(3).MinWidth(0).FontSize(t.UIFontSize).FontWeight(500).SingleLine()
					if streaming {
						t.Spinner(ctx, d.tr.ChatResponsePlanGenerating()).Size(14, 14).Shrink(0)
					}
				})
				n.Row(ctx.Key("actions")).Gap(4).Shrink(0).AlignItems(n.Center).Children(func() {
					d.chatPlanExportActions(ctx, copyFeedback, title, strings.TrimRightFunc(document, unicode.IsSpace)+"\n", message.Status == "done" && !message.Interrupted)
					if streaming || state.height <= previewHeight {
						return
					}
					label, angle := d.tr.ChatResponseExpandPlan(), float32(0)
					if open {
						label, angle = d.tr.ChatResponseCollapsePlan(), 180
					}
					trigger := t.Button(ctx, u.ButtonOptions{Label: label, Size: "icon-xs", Variant: u.ButtonGhost, Children: func() {
						icon := n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(16, 16)
						icon.Rotate(icon.AnimateTo("rotation", angle, t.Tokens.Animation("motion-base", "easing-standard")))
					}}).Expanded(open)
					if trigger.Clicked() {
						if open {
							view.settleChatPlan(ctx, state.reading, collapse)
							state.reading = chatPlanReadingPosition{}
						} else {
							state.reading = view.chatPlanReadingPosition()
							// An already pinned header moves independently of its list row.
							view.holdChatTitle(card)
						}
						state.expanded = !open
						ctx.Invalidate()
					}
				})
			})
			pane := n.Column(ctx.Key("body")).FillWidth().Clip().PaddingX(padding)
			pane.Children(func() {
				// Short plans stay measured so a narrower width can still give them a preview.
				measured := &state.height
				target := *measured
				if !open {
					target = min(target, previewHeight)
					if target == 0 {
						// A virtual row must start inside its preview before the first measurement.
						pane.MaxHeight(previewHeight)
					}
				}
				if target > 0 {
					height := target
					if streaming || !long {
						pane.Jump("height", height)
					} else {
						motion := collapse
						if open {
							motion = t.Tokens.Animation("motion-slow", "easing-emphasized")
						}
						height = pane.AnimateTo("height", target, motion)
					}
					if !open || height != target {
						pane.Height(height)
					}
					if !open && *measured > height+1 {
						pane.MaskLinearGradient(n.LinearGradient{Angle: 180, Stops: []n.GradientStop{
							{Color: n.RGB(0, 0, 0), At: max(0, 1-96/height)}, {Color: n.Transparent, At: 1},
						}})
					}
				}
				n.Column(ctx).FillWidth().Shrink(0).Draw(func(_ *n.Painter, bounds n.Rect) {
					if *measured != bounds.H {
						// A plan shown whole stays open when a narrower width rewraps it past its preview.
						if !streaming && !state.expanded && state.body == body && *measured > 0 && *measured <= previewHeight && bounds.H > previewHeight {
							state.expanded = true
						}
						*measured = bounds.H
						ctx.Invalidate()
					}
					state.body = body
				}).Children(func() { markdown("body-text", body) })
			})
			if copyFeedback.error != "" {
				n.Text(ctx, copyFeedback.error).FillWidth().Padding(8, padding, 0, padding).Wrap().Role(n.RoleStatus).TextColor(t.Tokens.Color("muted-foreground"))
			}
		})
		markdown("after", after)
		d.chatAssistantImages(ctx, view, message)
		if footer != nil {
			d.chatMessageFooter(ctx, view, root, *footer.message, footer.completedAt)
		}
	})
	return true
}

func (d *desktop) chatPlanExportActions(ctx *n.Context, copied *chatPlanCopyFeedback, title, document string, exportable bool) {
	t := d.theme
	label := d.tr.ChatResponseDownload()
	download := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs", Disabled: !exportable, Children: func() {
		n.Icon(ctx, icons.Get("Download01Icon", false)).Size(16, 16)
	}})
	if t.Tooltip(ctx, download, label).Clicked() {
		options := mygo.SaveDialogOptions{Parent: d.window, DefaultPath: chatPlanFilename(title), Title: label, CreateDirectories: true}
		d.runCloseWork(func() {
			if home, err := os.UserHomeDir(); err == nil {
				dir := filepath.Join(home, "Downloads")
				if info, err := os.Stat(dir); err == nil && info.IsDir() {
					options.DefaultPath = filepath.Join(dir, options.DefaultPath)
				}
			}
			path, err := mygo.Dialog.Save(options)
			if err == nil && path != "" {
				err = writeChatPlan(path, document)
			}
			if err != nil {
				mygo.RunOnMain(func() {
					d.toastError(label, err, "userErrors.files")
				})
			}
		})
	}
	copyLabel := d.tr.ChatResponseCopy()
	copyButton := t.Button(ctx, u.ButtonOptions{Label: copyLabel, Variant: u.ButtonGhost, Size: "icon-xs", Disabled: !exportable, Children: func() {
		if remaining := copied.until.Sub(ctx.Now()); remaining > 0 {
			n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(16, 16).TextColor(t.Tokens.Color("success"))
			ctx.After(remaining)
		} else {
			n.Icon(ctx, icons.Get("Copy01Icon", false)).Size(16, 16)
		}
	}})
	if t.Tooltip(ctx, copyButton, copyLabel).Clicked() {
		*copied = chatPlanCopyFeedback{}
		if err := mygo.Clipboard.Write(transfer.TextData(document)); err != nil {
			copied.error = d.tr.UserError(err, "userErrors.copy")
		} else {
			copied.until = ctx.Now().Add(1600 * time.Millisecond)
		}
		ctx.Invalidate()
	}
}

// chatPlanDecision asks what to do with a finished plan. The keys choose an option while
// the text box, which has the focus, is empty.
func (d *desktop) chatPlanDecision(ctx *n.Context, view *chatView, activity *c.ChatActivity, interactive, focus bool) {
	t, tr := d.theme, d.tr
	busy := !interactive || view.planBusy || view.sending
	request, _ := activeChatPlan(view)
	if request.ID != activity.RequestID {
		// The card is on its way out.
		request = c.ChatPlanRequest{ID: activity.RequestID}
		if view.planChoice.request == activity.RequestID {
			request.Unfinished = view.planChoice.unfinished
		}
	}
	state := &view.planChoice
	if state.request != request.ID {
		*state = planChoiceState{request: request.ID, unfinished: request.Unfinished}
	}
	var choices []planChoice
	switch state.page {
	case planPageOptions:
		choices = d.planOptions(view, request)
	case planPageAgents:
		choices = d.planAgentChoices(view, request.ID)
	case planPageModels:
		choices = d.planModelChoices(view, request.ID)
	}
	back := func() { d.showPlanPage(view, state.page-1, state.left[state.page-1]) }
	root := n.Column(ctx).FillWidth().Radius(u.Radius2XL).Border(1, t.Tokens.Color("edge-strong")).Background(t.Tokens.Color("raised")).Padding(12).Gap(0)
	root.Children(func() {
		d.planCardHeader(ctx, view, request, busy, back)
		n.Box(ctx).Height(8)
		if state.page != planPageOptions {
			d.planChoiceList(ctx, view, choices, busy, focus, back)
			return
		}
		if unfinished := request.Unfinished; unfinished != nil && !unfinished.Started {
			n.Text(ctx, tr.PlanUiNotStarted(unfinished.Agent, unfinished.Reason)).FillWidth().Wrap().MaxLines(4).Margin(0, 0, 8, 0).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("destructive")).Role(n.RoleStatus)
		}
		for i, choice := range choices {
			if i > 0 {
				n.Box(ctx).Height(4)
			}
			row := t.Button(ctx.Key(choice.id), u.ButtonOptions{Label: choice.label, Variant: u.ButtonGhost, Disabled: busy, Children: func() {
				n.Row(ctx).FillWidth().Gap(8).AlignItems(n.Center).Children(func() {
					n.Row(ctx).Size(24, 24).Shrink(0).AlignItems(n.Center).Justify(n.Center).Radius(24/2.0).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("canvas")).Children(func() {
						n.Text(ctx, strconv.Itoa(i+1)).FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
					})
					n.Text(ctx, choice.label).Grow(1).MinWidth(0).SingleLine().FontSize(t.UIFontSize)
					if choice.open != nil {
						n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(14, 14).Shrink(0).AccessHidden(true).TextColor(t.Tokens.Color("icon"))
					}
				})
			}}).FillWidth().MinHeight(36).Padding(6, 10).Radius(u.RadiusXL).FontWeight(400)
			if !busy && view.input == "" {
				d.planChoiceCursor(ctx, state, row, i, choice)
			}
			if row.Clicked() {
				choice.take()
			}
		}
		if interactive && !view.composing {
			view.input = view.draft.Snapshot().Text
		}
		n.Box(ctx).Height(8)
		n.Row(ctx).FillWidth().AlignItems(n.End).Padding(6, 10).Gap(8).Radius(u.RadiusXL).Background(t.Tokens.Color("sunken")).Children(func() {
			n.Column(ctx).AlignSelf(n.Start).Padding(4, 0, 0, 0).Children(func() {
				n.Row(ctx).Size(24, 24).AlignItems(n.Center).Justify(n.Center).Radius(24/2.0).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("canvas")).Children(func() {
					n.Icon(ctx, icons.Get("Edit02Icon", false)).Size(14, 14).TextColor(t.Tokens.Color("icon"))
				})
			})
			placeholder := tr.PlanUiFeedbackPlaceholder()
			if request.Unfinished != nil && request.Unfinished.Started {
				placeholder = tr.PlanUiUnfinishedPlaceholder()
			}
			input := t.Textarea(ctx.Key("feedback"), &view.input, u.FieldOptions{Label: placeholder, Placeholder: placeholder, Bare: true, ReadOnly: busy}).Grow(1).MinWidth(0).MinHeight(32).Lines(1, 8).Padding(6, 4).FontSize(t.UIFontSize)
			if (focus || state.focus) && !busy {
				input.Focus()
				state.focus = false
			}
			if interactive {
				view.composing = input.Composing()
				if !view.composing {
					d.captureChatComposerDraft(view)
				}
			}
			send := func() {
				if !busy && strings.TrimSpace(view.input) != "" {
					d.sendChat(view)
				}
			}
			input.OnTextKey(func(key n.TextKey) bool {
				if key.Mods == 0 && !key.Composing() && !busy && key.Text() == "" && state.planKey(key.Key, choices, back) {
					d.window.Invalidate()
					return true
				}
				if key.Key != n.KeyEnter || key.Mods&n.Shift != 0 {
					return false
				}
				if !key.Composing() && !busy {
					view.input = key.Text()
					d.captureChatComposerDraft(view)
					send()
				}
				return true
			})
			if strings.TrimSpace(view.input) == "" {
				if t.Button(ctx, u.ButtonOptions{Label: tr.PlanUiSkip(), Size: "sm", Variant: u.ButtonGhost, Disabled: busy}).Shrink(0).FontWeight(400).Clicked() {
					d.submitChatPlan(view, activity.RequestID, "dismiss", nil)
				}
			} else if t.Button(ctx, u.ButtonOptions{Label: tr.ChatSend(), Size: "icon", Disabled: busy, Children: func() { n.Icon(ctx, chatSendGlyph).Size(16, 16) }}).Size(32, 32).Shrink(0).Clicked() {
				send()
			}
		})
	})
	if interactive {
		n.Row(ctx.Key("plan-model")).FillWidth().Padding(6, 4, 0, 4).Children(func() {
			d.chatModelPicker(ctx, view, false)
		})
	}
}

func (d *desktop) focusFailedPlanSource(source c.ChatThread, target string) {
	worktree := d.presentedChatView()
	if worktree == nil || worktree.ActiveTabID == nil || worktree.WorktreeID != source.WorktreeID {
		return
	}
	var sourceTab string
	var targetActive bool
	for _, item := range worktree.Tabs {
		if tab, ok := item.(*c.ChatTab); ok {
			if tab.ThreadID == source.ID {
				sourceTab = tab.ID
			}
			if tab.ThreadID == target && tab.ID == *worktree.ActiveTabID {
				targetActive = true
			}
		}
	}
	if targetActive && sourceTab != "" {
		d.activateChatTab(sourceTab)
	}
}

// submitChatPlan carries out the user's decision about a plan: to implement it in this
// Chat ("current") or a new one ("new"), to give it to an agent ("handOff", which needs
// handOff), or to leave it ("dismiss").
func (d *desktop) submitChatPlan(view *chatView, requestID, action string, handOff *c.ChatPlanHandOffInput) {
	request, plan := activeChatPlan(view)
	if plan == nil || request.ID != requestID || view.planBusy {
		return
	}
	thread := view.snapshot.Thread
	worktree := d.data.Session
	if d.worktreeBusy(thread.WorktreeID) || action == "new" && (worktree == nil || worktree.WorktreeID != thread.WorktreeID) {
		return
	}
	view.planBusy = true
	var source, next *c.ChatThreadSnapshot
	var dispatchErr error
	target := thread.ID
	d.enqueueWorktreeOperation(thread.WorktreeID, func(ctx context.Context) (*c.ChatView, error) {
		var err error
		var saved *c.ChatView
		if action != "dismiss" {
			saved, err = d.persistWorktreeChange(ctx, thread.WorktreeID, func(current *c.ChatView) (*c.ChatView, error) {
				for _, item := range current.Tabs {
					if tab, ok := item.(*c.ChatTab); ok && tab.ThreadID == thread.ID {
						return core.PinViewTab(current, tab.ID)
					}
				}
				return current, nil
			})
			if err != nil {
				return nil, err
			}
		}
		var created *c.ChatTabCreateResult
		if action == "new" {
			created, err = d.client.CreateChatTab(ctx, c.ChatTabCreateInput{WorktreeID: thread.WorktreeID, TargetGroupID: worktree.FocusedGroupID, TabID: uuid.NewString(), OpenMode: "pinned", ProviderInstanceID: thread.ProviderInstanceID, ProviderAccountID: thread.ProviderAccountID, ModelID: thread.ModelID, ModelOptions: thread.ModelOptions, RuntimeMode: thread.RuntimeMode, InteractionMode: "default"})
			if err == nil {
				target = created.Snapshot.Thread.ID
				saved = created.ChatView
			}
		}
		if err == nil && action == "dismiss" {
			err = d.client.Request(ctx, "chat.plan.dismiss", map[string]string{"threadId": thread.ID, "requestId": requestID}, nil)
		} else if err == nil && handOff != nil {
			err = d.client.Request(ctx, c.ChatPlanHandOffMethod, handOff, nil)
		} else if err == nil {
			document, _ := json.Marshal(map[string]any{"version": 1, "contexts": []any{}, "images": []any{}, "sourcePlan": map[string]string{"threadId": thread.ID, "messageId": plan.ID, "requestId": requestID}})
			var result *c.ChatTurnStartResult
			result, err = d.client.StartChatTurn(ctx, c.ChatSendInput{ThreadID: target, CommandID: uuid.NewString(), MessageID: uuid.NewString(), Content: "Proceed with the plan above.", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Document: document})
			if err == nil && result.Disposition == "rejected" {
				err = fmt.Errorf("plan implementation rejected: %s", result.Error)
			}
		}
		source, _ = d.client.ReadChat(ctx, thread.ID)
		if created != nil && err == nil {
			next, err = d.client.ReadChat(ctx, target)
			if err != nil {
				next = nil
			}
		}
		// A created tab is already durable, even if starting its turn failed.
		dispatchErr = err
		return saved, nil
	}, func(err error) {
		if err == nil {
			err = dispatchErr
		}
		view.planBusy = false
		if err != nil {
			d.toastError(d.tr.PlanUiImplementationFailed(), err, "userErrors.chatSend")
		}
		if target != thread.ID && err != nil && source != nil && source.ActivePlan != nil && len(source.Thread.PlanExecution) == 0 {
			d.focusFailedPlanSource(thread, target)
		}
		if source != nil {
			d.acceptChat(view, source)
		}
		if next != nil && err == nil {
			targetView := d.chat.views[target]
			if targetView == nil {
				targetView = &chatView{}
				d.chat.views[target] = targetView
			}
			d.acceptChat(targetView, next)
		}
	})
}

func chatTaskItems(activity c.ChatActivity) []c.ChatTaskStep {
	var steps []c.ChatTaskStep
	_ = json.Unmarshal(activity.Steps, &steps)
	return steps
}

// Resolve turn identity for modern and older activity rows, including rows that
// carry only a provider turn ID.
func activeChatTaskTurn(thread c.ChatThread) string {
	if len(thread.AgentTurn) > 0 {
		var agent struct {
			LogicalTurnID string `json:"logicalTurnId"`
		}
		if json.Unmarshal(thread.AgentTurn, &agent) == nil && agent.LogicalTurnID != "" {
			return agent.LogicalTurnID
		}
	}
	if thread.ActiveTurnID != nil && *thread.ActiveTurnID != "" {
		return *thread.ActiveTurnID
	}
	if thread.LatestTurn != nil && thread.LatestTurn.State == "running" {
		return thread.LatestTurn.TurnID
	}
	return ""
}

func (d *desktop) chatDockedTasks(ctx *n.Context, view *chatView) {
	activeTurn := activeChatTaskTurn(view.snapshot.Thread)
	if activeTurn == "" {
		return
	}
	for i := range view.snapshot.Activities {
		activity := &view.snapshot.Activities[i]
		if activity.Kind == "plan" && (chatTimelineEntry{activity: activity}).turnID() == activeTurn {
			d.chatTaskList(ctx, view, *activity, true)
		}
	}
}

func (d *desktop) chatTaskList(ctx *n.Context, view *chatView, activity c.ChatActivity, docked bool) {
	steps := chatTaskItems(activity)
	if len(steps) == 0 {
		return
	}
	if view.taskOpen == nil {
		view.taskOpen = map[string]bool{}
	}
	completed := 0
	for _, step := range steps {
		if step.Status == "completed" {
			completed++
		}
	}
	open, explicit := view.taskOpen[activity.ID]
	if !explicit {
		open = docked || completed < len(steps)
	}
	t, tr := d.theme, d.tr
	key := ctx.Key(activity.ID)
	list := n.Column(key).FillWidth().MinWidth(0).Clip().Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Role(n.RoleRegion).Label(tr.ChatResponseTasks())
	if docked {
		list.Background(t.Tokens.Color("popover")).BorderColor(t.Tokens.Color("edge-strong")).Padding(0, 0, 16, 0)
		t.Tokens.Elevate(list, "floating")
	}
	panel := n.Local(list, "tasks", func() u.AgentDisclosureState { return u.AgentDisclosureState{} })
	list.Children(func() {
		label := fmt.Sprintf("%s · %s: %d/%d", tr.ChatResponseTasks(), tr.ChatResponseDone(), completed, len(steps))
		header := d.theme.ButtonBase(key, false).Label(label).Expanded(open).FillWidth().MinHeight(40).
			Padding(8, 16).Gap(12).AlignItems(n.Center).Radius(u.RadiusLG).
			FocusRing(true).FocusRingOffset(-2).FocusRingColor(t.Tokens.Color("ring"))
		ink := t.Tokens.Color("muted-foreground")
		if header.Hovered() || header.FocusVisible() {
			ink = t.Tokens.Color("foreground")
		}
		header.TextColor(ink).Children(func() {
			n.Text(ctx, tr.ChatResponseTasks()).Grow(1).FontSize(t.UIFontSize).FontWeight(500)
			n.Text(ctx, fmt.Sprintf("%d/%d", completed, len(steps))).FontSize(t.UIFontSize).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
			chevron := n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(16, 16)
			angle := float32(0)
			if open {
				angle = 180
			}
			chevron.Rotate(chevron.AnimateTo("rotate", angle, t.Tokens.Animation("motion-slow", "easing-standard")))
		})
		if header.Clicked() {
			if !docked {
				view.holdChatTitle(header)
			}
			view.taskOpen[activity.ID] = !open
		}
		motion := "motion-slow"
		if open {
			motion = "motion-emphasis"
		}
		transition := t.Tokens.Animation(motion, "easing-standard")
		t.AgentDisclosureWithOptions(ctx, panel, open, u.AgentDisclosureOptions{Transition: &transition}, func() {
			n.Column(ctx).FillWidth().Padding(0, 8, 8, 8).Gap(2).Role(n.RoleList).Children(func() {
				for _, step := range steps {
					color := t.Tokens.Color("foreground")
					status := tr.ChatResponseTaskPending()
					running := docked && step.Status == "in-progress"
					switch step.Status {
					case "in-progress":
						status = tr.ChatResponseTaskInProgress()
					case "completed":
						status, color = tr.ChatResponseDone(), t.Tokens.Color("muted-foreground")
					case "cancelled":
						status, color = tr.ChatResponseTaskCancelled(), t.Tokens.Color("muted-foreground")
					}
					row := n.Row(ctx.Key(step.ID)).FillWidth().Gap(10).Padding(6, 8).Radius(u.RadiusLG).
						AlignItems(n.Start).Role(n.RoleListItem).Label(status + ": " + step.Title)
					if running {
						row.Background(t.Tokens.Color("state-selected"))
					}
					row.Children(func() {
						d.chatTaskStatusIcon(ctx, step.Status, running)
						text := n.Text(ctx, step.Title).Grow(1).MinWidth(0).FontSize(t.UIFontSize).FontWeight(400).TextColor(color)
						if step.Status == "cancelled" {
							text.Strikethrough()
						}
					})
				}
			})
		})
	})
}

func (d *desktop) chatTaskStatusIcon(ctx *n.Context, status string, running bool) {
	t := d.theme
	color := t.Tokens.Color("muted-foreground")
	size := t.UIFontSize * 1.2
	element := n.Row(ctx).Size(size, size).Shrink(0).AlignItems(n.Center).Justify(n.Center).AccessHidden(true)
	switch status {
	case "in-progress":
		animate := running && !ctx.Preferences().ReduceMotion
		element.Draw(func(p *n.Painter, r n.Rect) {
			for i := 0; i < 8; i++ {
				angle := float64(i) * math.Pi / 4
				opacity := float32(1)
				if animate {
					phase := (p.Now().UnixMilli() + 800 - int64(i*100)) % 800
					opacity = 1 - .8*float32(phase)/800
				}
				x, y := r.X+r.W/2+float32(math.Sin(angle))*r.W*.375, r.Y+r.H/2-float32(math.Cos(angle))*r.H*.375
				p.FillPath(new(n.Path).Circle(x, y, r.W/12), t.Tokens.Color("foreground").Alpha(opacity))
			}
			if animate {
				p.AnimationFrameRate(30)
			}
		})
	case "completed":
		element.Radius(size / 2).Background(color).Children(func() {
			n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(size*.72, size*.72).TextColor(t.Tokens.Color("background"))
		})
	case "cancelled":
		element.Children(func() {
			n.Icon(ctx, icons.Get("CancelCircleIcon", false)).Size(size, size).TextColor(color)
		})
	default:
		element.Draw(func(p *n.Painter, r n.Rect) {
			circle := new(n.Path).Circle(r.X+r.W/2, r.Y+r.H/2, r.W*.42).Dash(0, 2, 2)
			p.StrokePath(circle, 1.1, color)
		})
	}
}
