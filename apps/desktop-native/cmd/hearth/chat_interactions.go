package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"slices"
	"strings"
	"time"
)

type chatAnswer struct {
	Selected []string `json:"selected"`
	Custom   string   `json:"custom,omitempty"`
}
type chatQuestionState struct {
	Step      int                   `json:"step"`
	Answers   map[string]chatAnswer `json:"answers"`
	custom    map[string]*string
	shownStep int
	pageShown bool
}
type chatQuestion struct {
	ID          string              `json:"id"`
	Question    string              `json:"question"`
	Header      string              `json:"header"`
	Options     []c.UserInputOption `json:"options"`
	IsOther     *bool               `json:"isOther"`
	AllowCustom *bool               `json:"allowCustom"`
	IsSecret    bool                `json:"isSecret"`
	Multiple    bool                `json:"multiple"`
	MultiSelect bool                `json:"multiSelect"`
	Required    bool                `json:"required"`
	Multiline   bool                `json:"multiline"`
	Prefill     string              `json:"prefill"`
}

func (d *desktop) respondInteraction(view *chatView, activity c.ChatActivity, decision string, state *chatQuestionState) {
	current, _ := pendingChatInteraction(view)
	if view.interactionBusy || current == nil || current.ID != activity.ID || current.RequestID != activity.RequestID {
		return
	}
	view.interactionBusy = true
	id := view.snapshot.Thread.ID
	// Copy UI-owned answers before crossing the goroutine boundary.
	answers := map[string][]string{}
	details := map[string]chatAnswer{}
	if state != nil {
		for key, value := range state.Answers {
			value.Selected = slices.Clone(value.Selected)
			details[key] = value
			if strings.TrimSpace(value.Custom) != "" {
				answers[key] = []string{strings.TrimSpace(value.Custom)}
			} else {
				answers[key] = slices.Clone(value.Selected)
			}
		}
	}
	go func() {
		var snapshot *c.ChatThreadSnapshot
		var err error
		if activity.Kind == "approval" {
			snapshot, err = d.client.RespondChatApproval(context.Background(), id, activity.RequestID, decision)
		} else {
			snapshot, err = d.client.RespondChatQuestions(context.Background(), id, activity.RequestID, answers, details)
		}
		mygo.RunOnMain(func() {
			view.interactionBusy = false
			view.failure = err
			if err == nil {
				delete(view.questions, activity.ID)
				d.acceptChat(view, snapshot)
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) saveQuestions(view *chatView, activity c.ChatActivity, state *chatQuestionState, questions []chatQuestion) {
	document := map[string]json.RawMessage{}
	_ = json.Unmarshal(view.draft.Snapshot().Document, &document)
	if document["version"] == nil {
		document["version"] = json.RawMessage(`1`)
		document["contexts"] = json.RawMessage(`[]`)
		document["images"] = json.RawMessage(`[]`)
	}
	var interactions map[string]json.RawMessage
	_ = json.Unmarshal(document["interactions"], &interactions)
	if interactions == nil {
		interactions = make(map[string]json.RawMessage)
	}
	safe := chatQuestionState{Step: state.Step, Answers: map[string]chatAnswer{}}
	for _, q := range questions {
		if !q.IsSecret {
			if answer, ok := state.Answers[q.ID]; ok {
				safe.Answers[q.ID] = answer
			}
		}
	}
	interactions[activity.ID], _ = json.Marshal(safe)
	document["interactions"], _ = json.Marshal(interactions)
	raw, _ := json.Marshal(document)
	view.draft.Set(view.input, raw)
	d.flushChat(view)
}
func (d *desktop) chatInteraction(ctx *n.Context, view *chatView, activity *c.ChatActivity, count int, interactive, focus bool) {
	busy := view.interactionBusy || !interactive
	focusButton := func(button n.Element, disabled bool) {
		if focus && !disabled {
			focus = false
			button.Focus()
		}
	}
	t, tr := d.theme, d.tr
	panel := n.Column(ctx).Key(activity.ID).FillWidth().Gap(8).Padding(12).Radius(22).Border(1, t.Tokens.Color("edge-strong")).Background(t.Tokens.Color("card"))
	t.Tokens.Elevate(panel, "raised")
	panel.Children(func() {
		if activity.Kind == "approval" {
			title := tr.ChatResponseApproval()
			if count > 1 {
				title += fmt.Sprintf(" · 1 / %d", count)
			}
			n.Text(ctx, title).FontSize(t.UIFontSize).FontWeight(500).FixedLineHeight(20)
			description := []string{}
			for _, key := range []string{"command", "path", "reason", "message"} {
				if text, ok := activity.Payload[key].(string); ok && text != "" {
					description = append(description, text)
				}
			}
			if rules, _ := activity.Payload["alwaysPatterns"].(string); rules != "" {
				description = append(description, tr.ChatPermissionOpenCodeRules(), rules)
			}
			n.Scroll(ctx).FillWidth().MaxHeight(192).Children(func() {
				n.Text(ctx, strings.Join(description, "\n")).FillWidth().Font(t.CodeFont).FontSize(t.CodeFontSize).FontWeight(400)
			})
			if activity.Payload["provider"] == "opencode" {
				n.Text(ctx, tr.ChatPermissionOpenCodeScope()).FillWidth().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
			}
			choices, ok := activity.Payload["availableDecisions"].([]any)
			if !ok {
				choices = []any{"accept", "acceptForSession", "decline", "cancel"}
			}
			n.Row(ctx).FillWidth().Gap(8).Children(func() {
				for index, choice := range choices {
					id, label := fmt.Sprintf("option:%d", index), tr.ChatResponseAccept()
					if value, ok := choice.(string); ok {
						id = value
						label = value
					} else if value, ok := choice.(map[string]any); ok {
						if text, ok := value["label"].(string); ok {
							label = text
						}
						if _, ok := value["acceptWithExecpolicyAmendment"]; ok {
							label = tr.ChatResponseAllowRule()
						}
						if _, ok := value["applyNetworkPolicyAmendment"]; ok {
							label = tr.ChatResponseAllowNetwork()
						}
						if _, ok := value["acceptWithNetworkPolicyAmendment"]; ok {
							label = tr.ChatResponseAllowNetwork()
						}
					}
					switch id {
					case "accept":
						label = tr.ChatResponseAccept()
						if activity.Payload["provider"] == "opencode" {
							label = tr.ChatPermissionOpenCodeOnce()
						}
					case "acceptForSession":
						label = tr.ChatResponseAcceptForSession()
					case "acceptAlways":
						label = tr.ChatResponseAcceptAlways()
					case "decline":
						label = tr.ChatResponseDecline()
					case "cancel":
						label = tr.ChatResponseCancel()
					}
					variant := u.ButtonOutline
					if id == "accept" {
						variant = u.ButtonDefault
					}
					button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: variant, Size: "sm", Disabled: busy})
					focusButton(button, busy)
					if button.Clicked() {
						d.respondInteraction(view, *activity, id, nil)
					}
				}
			})
			return
		}
		questions := chatActivityQuestions(*activity)
		if len(questions) == 0 {
			return
		}
		if view.questions == nil {
			view.questions = map[string]*chatQuestionState{}
		}
		state := view.questions[activity.ID]
		if state == nil {
			state = &chatQuestionState{Answers: map[string]chatAnswer{}, custom: map[string]*string{}}
			var doc struct {
				Interactions map[string]json.RawMessage `json:"interactions"`
			}
			_ = json.Unmarshal(view.draft.Snapshot().Document, &doc)
			_ = json.Unmarshal(doc.Interactions[activity.ID], state)
			if state.Answers == nil {
				state.Answers = map[string]chatAnswer{}
			}
			for _, q := range questions {
				answer, exists := state.Answers[q.ID]
				if !exists {
					answer.Custom = q.Prefill
					state.Answers[q.ID] = answer
				}
				text := answer.Custom
				state.custom[q.ID] = &text
			}
			view.questions[activity.ID] = state
		}
		state.Step = max(0, min(state.Step, len(questions)-1))
		q := questions[state.Step]
		advance := func() {
			if state.Step < len(questions)-1 {
				state.Step++
			} else {
				for index, q := range questions {
					a := state.Answers[q.ID]
					if q.Required && len(a.Selected) == 0 && strings.TrimSpace(a.Custom) == "" {
						state.Step = index
						d.saveQuestions(view, *activity, state, questions)
						return
					}
				}
				d.respondInteraction(view, *activity, "", state)
			}
			d.saveQuestions(view, *activity, state, questions)
		}
		n.Row(ctx).FillWidth().AlignItems(n.Center).Gap(2).Children(func() {
			n.Text(ctx, q.Question).Grow(1).MinWidth(0).FontSize(t.UIFontSize).FontWeight(500).FixedLineHeight(20)
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatResponsePrevious(), Variant: u.ButtonGhost, Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get("ArrowLeft01Icon", false)).Size(14, 14) }, Disabled: busy || state.Step == 0}).Clicked() {
				state.Step--
				d.saveQuestions(view, *activity, state, questions)
			}
			n.Text(ctx, fmt.Sprintf("%d / %d", state.Step+1, len(questions))).FontSize(t.UIFontSize - 2).FontWeight(400).FontFeatures("tnum")
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatResponseNext(), Variant: u.ButtonGhost, Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(14, 14) }, Disabled: busy || state.Step == len(questions)-1}).Clicked() {
				state.Step++
				d.saveQuestions(view, *activity, state, questions)
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatStop(), Variant: u.ButtonGhost, Size: "icon-xs", Disabled: busy, Children: func() { n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(14, 14) }}).Clicked() {
				d.stopChatFromComposer(view)
			}
		})
		answerActions := func() {
			if !q.Required && t.Button(ctx, u.ButtonOptions{Label: tr.ChatResponseSkip(), Variant: u.ButtonGhost, Size: "sm", Disabled: busy}).FontWeight(400).Clicked() {
				state.Answers[q.ID] = chatAnswer{Selected: []string{}}
				*state.custom[q.ID] = ""
				advance()
			}
			answer := state.Answers[q.ID]
			explicit := q.Multiple || q.MultiSelect || len(q.Options) == 0 || strings.TrimSpace(answer.Custom) != ""
			if explicit {
				label := tr.ChatResponseConfirm()
				if state.Step == len(questions)-1 {
					label = tr.ChatResponseSubmit()
				}
				if t.Button(ctx, u.ButtonOptions{Label: label, Size: "sm", Disabled: busy || q.Required && len(answer.Selected) == 0 && strings.TrimSpace(answer.Custom) == ""}).FontWeight(400).Clicked() {
					advance()
				}
			}
		}
		page := n.Column(ctx.Key("question-page")).FillWidth().Gap(6)
		if !state.pageShown {
			state.shownStep, state.pageShown = state.Step, true
			page.Jump("x", 0)
			page.Jump("opacity", 1)
		} else if state.shownStep != state.Step {
			direction := float32(4)
			if state.Step < state.shownStep {
				direction = -direction
			}
			page.Jump("x", direction)
			page.Jump("opacity", 0)
			state.shownStep = state.Step
		}
		timing := n.Animation{Duration: 150 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)}
		if ctx.Preferences().ReduceMotion {
			page.Jump("x", 0)
			page.Jump("opacity", 1)
		}
		page.Translate(page.AnimateTo("x", 0, timing), 0).Opacity(page.AnimateTo("opacity", 1, timing))
		page.Children(func() {
			if q.Header != "" {
				n.Text(ctx, q.Header).FontSize(t.UIFontSize).FontWeight(400).TextColor(t.Tokens.Color("muted-foreground"))
			}
			allowCustom := (q.IsOther == nil || *q.IsOther) && (q.AllowCustom == nil || *q.AllowCustom)
			n.Scroll(ctx.Key(q.ID + "-options")).Column().FillWidth().MaxHeight(192).Gap(2).Children(func() {
				for index, option := range q.Options {
					answer := state.Answers[q.ID]
					value := option.Value
					if value == "" {
						value = option.Label
					}
					selected := slices.Contains(answer.Selected, value)
					label := chatQuestionOptionLabel(d, option.Label)
					button := n.ButtonBase(ctx.Key(value)).Label(label).Description(option.Description).Role(n.RoleRadio).Checked(selected).Disabled(busy).Row().FillWidth().Shrink(0).AlignItems(n.Start).Gap(8).Padding(6, 10).Radius(8)
					multiple := q.Multiple || q.MultiSelect
					if multiple {
						button.Role(n.RoleCheckBox)
					}
					highlight := t.Tokens.Color("state-hover")
					// Always read hover during paint, including for checked or focused rows.
					button.Draw(func(p *n.Painter, bounds n.Rect) {
						if button.Hovered() || selected || button.FocusVisible() {
							p.Fill(bounds, highlight, 8)
						}
					})
					button.Children(func() {
						badge := n.Box(ctx).Size(24, 24).Shrink(0).Radius(999).Center().AccessHidden(true).Border(1, t.Tokens.Color("border")).Background(t.Tokens.Color("background"))
						if multiple {
							badge.Size(18, 18).Radius(4)
						}
						if selected {
							badge.Background(t.Tokens.Color("primary"))
						}
						badge.Children(func() {
							if selected {
								n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(14, 14).TextColor(t.Tokens.Color("primary-foreground"))
							} else if !multiple {
								n.Text(ctx, fmt.Sprint(index+1)).FontSize(t.UIFontSize - 2).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
							}
						})
						n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
							n.Text(ctx, label).FillWidth().FontWeight(500)
							if option.Description != "" {
								n.Text(ctx, option.Description).FillWidth().TextColor(t.Tokens.Color("muted-foreground"))
							}
						})
					})
					if !allowCustom {
						focusButton(button, busy)
					}
					if button.Clicked() {
						if q.Multiple || q.MultiSelect {
							if selected {
								answer.Selected = slices.DeleteFunc(answer.Selected, func(v string) bool { return v == value })
							} else {
								answer.Selected = append(answer.Selected, value)
							}
						} else {
							answer.Selected = []string{value}
						}
						answer.Custom = ""
						*state.custom[q.ID] = ""
						state.Answers[q.ID] = answer
						d.saveQuestions(view, *activity, state, questions)
						if !q.Multiple && !q.MultiSelect {
							advance()
						}
					}
				}
			})
			if allowCustom {
				n.Row(ctx).FillWidth().MinWidth(0).AlignItems(n.End).Gap(8).Padding(6, 10).Radius(12).Background(t.Tokens.Color("sunken")).Children(func() {
					n.Box(ctx).Size(24, 24).Shrink(0).AlignSelf(n.Start).Margin(4, 0, 0, 0).Center().Radius(999).Border(1, t.Tokens.Color("border")).Background(t.Tokens.Color("background")).AccessHidden(true).Children(func() {
						n.Icon(ctx, icons.Get("Edit02Icon", false)).Size(14, 14).TextColor(t.Tokens.Color("muted-foreground"))
					})
					custom := state.custom[q.ID]
					editor := t.Textarea(ctx.Key(q.ID), custom, u.FieldOptions{Label: tr.ChatResponseCustomAnswer(), Placeholder: tr.ChatResponseCustomAnswer(), Bare: true, ReadOnly: busy}).Width(0).Grow(1).MinWidth(0).MinHeight(32).MaxHeight(192).Padding(6, 4).FontSize(t.UIFontSize).FontWeight(400).FixedLineHeight(t.UIFontSize + 6)
					if q.Multiline {
						editor.MinHeight(72)
					}
					focusButton(editor, busy)
					if q.IsSecret {
						editor.Password()
					}
					updateCustom := func(text string) {
						if text == state.Answers[q.ID].Custom {
							return
						}
						*custom = text
						state.Answers[q.ID] = chatAnswer{Selected: []string{}, Custom: text}
						d.saveQuestions(view, *activity, state, questions)
					}
					if interactive && !editor.Composing() {
						updateCustom(*custom)
					}
					editor.OnTextKey(func(key n.TextKey) bool {
						if key.Key == n.KeyEnter && key.Composing() {
							return true
						}
						if key.Key != n.KeyEnter || !q.IsSecret && (key.Mods&n.Shift != 0 || q.Multiline && key.Mods&(n.Super|n.Ctrl) == 0) {
							return false
						}
						current, _ := pendingChatInteraction(view)
						if busy || view.interactionBusy || !sameComposerSurface(current, activity) {
							return true
						}
						updateCustom(key.Text())
						answer := state.Answers[q.ID]
						explicit := q.Multiple || q.MultiSelect || len(q.Options) == 0 || strings.TrimSpace(answer.Custom) != ""
						valid := !q.Required || len(answer.Selected) != 0 || strings.TrimSpace(answer.Custom) != ""
						if explicit && valid {
							advance()
						}
						return true
					})
					answerActions()
				})
			} else {
				n.Row(ctx).FillWidth().Justify(n.End).Gap(6).Children(answerActions)

			}
		})

	})
}

func pendingChatInteraction(view *chatView) (*c.ChatActivity, int) {
	if view.snapshot == nil {
		return nil, 0
	}
	activities := view.snapshot.PendingInteractions
	if activities == nil && view.snapshot.Thread.Status == "running" {
		activities = view.snapshot.Activities
	}
	var first *c.ChatActivity
	count := 0
	for i := range activities {
		activity := &activities[i]
		if activity.Status == "pending" && (activity.Kind == "approval" || activity.Kind == "user-input") {
			if first == nil {
				first = activity
			}
			count++
		}
	}
	return first, count
}

func chatActivityQuestions(activity c.ChatActivity) []chatQuestion {
	var normalized struct{ Questions []c.ChatQuestion }
	_ = json.Unmarshal(activity.Interaction, &normalized)
	items := make([]chatQuestion, 0, len(normalized.Questions))
	for _, q := range normalized.Questions {
		items = append(items, chatQuestion{ID: q.ID, Question: q.Title, Header: q.Description, Options: q.Options, AllowCustom: &q.AllowCustom, IsSecret: q.Secret, Multiple: q.Multiple, Required: q.Required, Prefill: q.Prefill, Multiline: q.Multiline})
	}
	return items
}

func chatQuestionOptionLabel(d *desktop, label string) string {
	switch label {
	case "confirm":
		return d.tr.ChatResponseConfirm()
	case "decline":
		return d.tr.ChatResponseDecline()
	}
	return label
}

func (d *desktop) chatQuestionHistory(ctx *n.Context, view *chatView, activity c.ChatActivity) {
	t, tr := d.theme, d.tr
	questions := chatActivityQuestions(activity)
	var answers map[string][]string
	var details map[string]c.ChatQuestionAnswer
	raw, _ := json.Marshal(activity.Payload["answers"])
	_ = json.Unmarshal(raw, &answers)
	_ = json.Unmarshal(activity.AnswerDetails, &details)
	label := tr.ChatResponseAskedQuestions(len(questions))
	root := n.Column(ctx.Key(activity.ID)).FillWidth().Gap(6).PaddingY(8)
	disclosure := n.Local(root, "questions", func() u.AgentDisclosureState { return u.AgentDisclosureState{} })
	root.Children(func() {
		line := func(icon, label string) {
			n.Row(ctx).Gap(8).AlignItems(n.Center).Children(func() {
				n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).TextColor(t.Tokens.Color("muted-foreground"))
				n.Text(ctx, label).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
			})
		}
		if activity.Status == "pending" || activity.Status == "running" {
			line("HelpCircleIcon", tr.ChatResponseAskingQuestionsWaiting(len(questions)))
			return
		}
		if answers == nil {
			line("HelpCircleIcon", tr.ChatResponseAskingQuestions(len(questions)))
			line("Task01Icon", tr.ChatResponseInterrupted())
			return
		}
		open := view.expanded[activity.ID]
		if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Children: func() {
			n.Row(ctx).Gap(6).AlignItems(n.Center).Children(func() {
				n.Icon(ctx, icons.Get("HelpCircleIcon", false)).Size(16, 16)
				n.Text(ctx, label).FontSize(t.UIFontSize).FontWeight(400)
				icon := "ArrowRight01Icon"
				if open {
					icon = "ArrowDown01Icon"
				}
				n.Icon(ctx, icons.Get(icon, false)).Size(14, 14)
			})
		}}).Expanded(open).Clicked() {
			view.expanded[activity.ID] = !open
		}
		t.AgentDisclosure(ctx, disclosure, open, func() {
			n.Column(ctx).FillWidth().Padding(8, 4, 0, 22).Gap(12).Children(func() {
				for _, q := range questions {
					n.Column(ctx.Key(q.ID)).FillWidth().Gap(4).Children(func() {
						n.Text(ctx, q.Question).FontSize(t.UIFontSize).FontWeight(500).FillWidth()
						if q.IsSecret {
							n.Text(ctx, tr.ChatResponsePrivateAnswer()).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
							return
						}
						values := answers[q.ID]
						if len(values) == 0 {
							values = []string{tr.ChatResponseNoAnswerProvided()}
						}
						for _, value := range values {
							title, description := value, ""
							if details[q.ID].Custom == "" {
								for _, option := range q.Options {
									if option.Value == value || option.Value == "" && option.Label == value {
										title, description = chatQuestionOptionLabel(d, option.Label), option.Description
										break
									}
								}
							}
							n.Text(ctx, title).FontSize(t.UIFontSize).FillWidth()
							if description != "" {
								n.Text(ctx, description).FillWidth().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
							}
						}
					})
				}
			})
		})
	})
}
