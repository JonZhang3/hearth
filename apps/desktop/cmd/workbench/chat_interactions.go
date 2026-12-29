package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type chatAnswer struct {
	Selected []string `json:"selected"`
	Custom   string   `json:"custom,omitempty"`
}
type chatQuestionState struct {
	Step    int                   `json:"step"`
	Answers map[string]chatAnswer `json:"answers"`
	custom  map[string]*string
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
	ExactText   bool
	Placeholder string
	Prefill     string `json:"prefill"`
}

func (d *desktop) chatApprovalLabel(value string) string {
	tr := d.tr
	switch value {
	case "acceptForTurn":
		return tr.ToolAllowForTurn()
	case "accept":
		return tr.ChatResponseAccept()
	case "decline":
		return tr.ChatResponseDecline()
	case "cancel":
		return tr.ChatResponseCancel()
	case "acceptAlways":
		return tr.ChatResponseAcceptAlways()
	case "acceptForSession":
		return tr.ChatResponseAcceptForSession()
	case "acceptEditsForSession":
		return tr.ChatResponseAcceptEditsForSession()
	case "allowRule":
		return tr.ChatResponseAllowRule()
	case "denyNetwork":
		return tr.ChatResponseDenyNetwork()
	case "allowNetwork":
		return tr.ChatResponseAllowNetwork()
	default:
		return value
	}
}

func (d *desktop) respondInteraction(view *chatView, activity c.ChatActivity, decision string, state *chatQuestionState) {
	current, _ := pendingChatInteraction(view)
	if activity.RequestID == "" || view.interactionBusy || current == nil || current.ID != activity.ID || current.RequestID != activity.RequestID {
		return
	}
	view.interactionBusy = true
	id := view.snapshot.Thread.ID
	// Copy UI-owned answers before crossing the goroutine boundary.
	answers := map[string][]string{}
	details := map[string]chatAnswer{}
	if state != nil {
		for _, q := range chatActivityQuestions(activity) {
			key := q.ID
			value, exists := state.Answers[key]
			if !exists && !q.ExactText {
				continue
			}
			value.Selected = slices.Clone(value.Selected)
			details[key] = value
			if q.ExactText {
				answers[key] = []string{value.Custom}
			} else if strings.TrimSpace(value.Custom) != "" {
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
		} else if decision != "" {
			snapshot, err = d.client.DecideChatQuestions(context.Background(), id, activity.RequestID, decision)
		} else {
			snapshot, err = d.client.RespondChatQuestions(context.Background(), id, activity.RequestID, answers, details)
		}
		mygo.RunOnMain(func() {
			view.interactionBusy = false
			d.showChatError(d.tr.ErrorTitlesSendAnswer(), err)
			if err == nil {
				delete(view.questions, activity.ID)
				if view.agentRequest != "" {
					view.snapshot.PendingInteractions = []c.ChatActivity{}
				} else {
					d.acceptChat(view, snapshot)
				}
			}
			d.window.Invalidate()
		})
	}()
}

// saveQuestions keeps answers in the Chat's draft. What a child asks has none:
// its answers stay in memory until they are sent.
func (d *desktop) saveQuestions(view *chatView, activity c.ChatActivity, state *chatQuestionState, questions []chatQuestion) {
	if view.draft == nil {
		return
	}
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

// chatInteraction shows what an agent asks: as a card in the Composer's place,
// or without a frame under the row of the child that asks.
func (d *desktop) chatInteraction(ctx *n.Context, view *chatView, activity *c.ChatActivity, count int, interactive, focus bool) {
	busy := view.interactionBusy || !interactive
	focusButton := func(button n.Element, disabled bool) {
		if focus && !disabled {
			focus = false
			button.Focus()
		}
	}
	t, tr := d.theme, d.tr
	inline := view.agentRequest != ""
	panel := n.Column(ctx).Key(activity.ID).FillWidth().Gap(8)
	if !inline {
		panel.Padding(12).Radius(u.Radius3XL).Border(1, t.Tokens.Color("edge-strong")).Background(t.Tokens.Color("card"))
	}
	panel.Children(func() {
		if activity.Kind == "approval" {
			d.chatApprovalCard(ctx, panel, *activity, count, view.interactionBusy, busy || activity.RequestID == "", focus, inline, func(id string) {
				d.respondInteraction(view, *activity, id, nil)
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
			if view.draft != nil {
				_ = json.Unmarshal(view.draft.Snapshot().Document, &doc)
			}
			_ = json.Unmarshal(doc.Interactions[activity.ID], state)
			if state.Answers == nil {
				state.Answers = map[string]chatAnswer{}
			}
			for _, q := range questions {
				answer, exists := state.Answers[q.ID]
				if q.IsSecret {
					// A private answer belongs only to this live question.
					answer = chatAnswer{}
					state.Answers[q.ID] = answer
				} else if !exists {
					answer.Custom = q.Prefill
					state.Answers[q.ID] = answer
				}
				text := answer.Custom
				state.custom[q.ID] = &text
			}
			view.questions[activity.ID] = state
		}
		state.Step = max(0, min(state.Step, len(questions)-1))
		step := state.Step
		q := questions[step]
		// The title and answer area move together, while the card and pager stay put.
		type questionMotion struct {
			step   int
			offset float32
		}
		motion := n.Local(panel, "question-motion", func() questionMotion { return questionMotion{step: step} })
		if step != motion.step {
			motion.offset = 12
			if step < motion.step {
				motion.offset = -motion.offset
			}
			motion.step = step
			panel.Jump("question-progress", 0)
		}
		progress := panel.AnimateTo("question-progress", 1, t.Tokens.Animation("motion-slow", "easing-emphasized"))
		x, opacity := motion.offset*(1-progress), .45+.55*progress
		if until, ok := activity.Payload["expiresAt"].(float64); ok && interactive {
			remains := time.Until(time.UnixMilli(int64(until)))
			if remains <= 0 {
				busy = true
			} else {
				ctx.After(min(time.Second, remains))
			}
			n.Text(ctx, chatTurnDuration(max(0, remains.Round(time.Second)), false)).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
		}
		advance := func() {
			if state.Step < len(questions)-1 {
				state.Step++
			} else {
				for index, q := range questions {
					a := state.Answers[q.ID]
					if q.Required && !q.ExactText && len(a.Selected) == 0 && strings.TrimSpace(a.Custom) == "" {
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
			n.Column(ctx).Grow(1).MinWidth(0).Clip().Children(func() {
				n.Text(ctx, q.Question).FillWidth().Wrap().FontSize(t.UIFontSize).FontWeight(500).Translate(x, 0).Opacity(opacity)
			})
			if !inline || len(questions) > 1 {
				if t.Button(ctx, u.ButtonOptions{Label: tr.ChatResponsePrevious(), Variant: u.ButtonGhost, Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get("ArrowLeft01Icon", false)).Size(14, 14) }, Disabled: busy || step == 0}).Clicked() {
					state.Step--
					d.saveQuestions(view, *activity, state, questions)
				}
				n.Text(ctx, fmt.Sprintf("%d / %d", step+1, len(questions))).FontSize(t.CaptionFontSize()).FontWeight(400).FontFeatures("tnum")
				if t.Button(ctx, u.ButtonOptions{Label: tr.ChatResponseNext(), Variant: u.ButtonGhost, Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(14, 14) }, Disabled: busy || step == len(questions)-1}).Clicked() {
					state.Step++
					d.saveQuestions(view, *activity, state, questions)
				}
			}
			// A child is stopped from its own menu.
			if !inline && t.Button(ctx, u.ButtonOptions{Label: tr.ChatStop(), Variant: u.ButtonGhost, Size: "icon-xs", Disabled: busy, Children: func() { n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(14, 14) }}).Clicked() {
				d.stopChatFromComposer(view)
			}
		})
		answerActions := func() {
			if activity.Payload["canCancel"] == true && t.Button(ctx, u.ButtonOptions{Label: tr.ChatResponseCancel(), Variant: u.ButtonGhost, Size: "sm", Disabled: busy}).Clicked() {
				d.respondInteraction(view, *activity, "cancel", nil)
			}

			if activity.Payload["canDecline"] == true && t.Button(ctx, u.ButtonOptions{Label: tr.ChatResponseDecline(), Variant: u.ButtonGhost, Size: "sm", Disabled: busy}).Clicked() {
				d.respondInteraction(view, *activity, "decline", nil)
			}
			if !q.Required && t.Button(ctx, u.ButtonOptions{Label: tr.ChatResponseSkip(), Variant: u.ButtonGhost, Size: "sm", Disabled: busy}).FontWeight(400).Clicked() {
				state.Answers[q.ID] = chatAnswer{Selected: []string{}}
				*state.custom[q.ID] = ""
				advance()
			}
			answer := state.Answers[q.ID]
			explicit := q.Multiple || q.MultiSelect || len(q.Options) == 0 || strings.TrimSpace(answer.Custom) != ""
			if explicit {
				label := tr.ChatResponseConfirm()
				if step == len(questions)-1 {
					label = tr.ChatResponseSubmit()
				}
				if t.Button(ctx, u.ButtonOptions{Label: label, Size: "sm", Disabled: busy || q.Required && !q.ExactText && len(answer.Selected) == 0 && strings.TrimSpace(answer.Custom) == ""}).FontWeight(400).Clicked() {
					advance()
				}
			}
		}
		page := n.Column(ctx.Key("question-page")).FillWidth().Gap(6).Translate(x, 0).Opacity(opacity)
		page.Children(func() {
			// The Agent's task above a child's question already says what it is about.
			if q.Header != "" && !inline {
				n.Text(ctx, q.Header).FillWidth().Wrap().FontSize(t.UIFontSize).FontWeight(400).TextColor(t.Tokens.Color("muted-foreground"))
			}
			allowCustom := (q.IsOther == nil || *q.IsOther) && (q.AllowCustom == nil || *q.AllowCustom)
			// Under a child's row, a few short answers stand side by side.
			compact := inline && !q.Multiple && !q.MultiSelect && len(q.Options) <= 4 && !slices.ContainsFunc(q.Options, func(option c.UserInputOption) bool {
				return option.Description != "" || utf8.RuneCountInString(option.Label) > 24
			})
			options := func(content func()) {
				if compact {
					content()
					return
				}
				n.Scroll(ctx.Key(q.ID + "-options")).Column().FillWidth().MaxHeight(192).Gap(2).Children(content)
			}
			answers := n.Column(ctx.Key("answers")).FillWidth().Gap(6)
			if compact {
				answers.Row().Wrap().AlignItems(n.Center)
			}
			answers.Children(func() {
				options(func() {
					for index, option := range q.Options {
						answer := state.Answers[q.ID]
						value := option.Value
						if value == "" {
							value = option.Label
						}
						selected := slices.Contains(answer.Selected, value)
						label := chatQuestionOptionLabel(d, option.Label)
						var button n.Element
						if compact {
							button = t.Button(ctx.Key(value), u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Size: "sm", Disabled: busy})
						} else {
							button = d.theme.ButtonBase(ctx.Key(value), busy).Label(label).Description(option.Description).Role(n.RoleRadio).Checked(selected).Row().FillWidth().Shrink(0).AlignItems(n.Start).Gap(8).Padding(6, 10).Radius(u.RadiusMD)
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
								badge := n.Box(ctx).Size(24, 24).Shrink(0).Radius(24/2.0).Center().AccessHidden(true).Border(1, t.Tokens.Color("border")).Background(t.Tokens.Color("background"))
								if multiple {
									badge.Size(18, 18).Radius(u.RadiusXS)
								}
								if selected {
									badge.Background(t.Tokens.Color("primary"))
								}
								badge.Children(func() {
									if selected {
										n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(14, 14).TextColor(t.Tokens.Color("primary-foreground"))
									} else if !multiple {
										n.Text(ctx, fmt.Sprint(index+1)).FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("muted-foreground"))
									}
								})
								n.Column(ctx).Grow(1).MinWidth(0).Gap(4).Children(func() {
									n.Text(ctx, label).FillWidth().FontWeight(500)
									if option.Description != "" {
										n.Text(ctx, option.Description).FillWidth().TextColor(t.Tokens.Color("muted-foreground"))
									}
								})
							})
						}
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
					field := n.Row(ctx.Key("custom")).AlignItems(n.End).Gap(8)
					if compact {
						field.Grow(1).Basis(180).MinWidth(0).AlignItems(n.Center)
					} else {
						field.FillWidth().MinWidth(0).Padding(6, 10).Radius(u.RadiusXL).Background(t.Tokens.Color("sunken"))
					}
					field.Children(func() {
						if !compact {
							n.Box(ctx).Size(24, 24).Shrink(0).AlignSelf(n.Start).Margin(4, 0, 0, 0).Center().Radius(24/2.0).Border(1, t.Tokens.Color("border")).Background(t.Tokens.Color("background")).AccessHidden(true).Children(func() {
								n.Icon(ctx, icons.Get("Edit02Icon", false)).Size(14, 14).TextColor(t.Tokens.Color("icon"))
							})
						}
						custom := state.custom[q.ID]
						field := u.FieldOptions{Label: tr.ChatResponseCustomAnswer(), Placeholder: toolText(q.Placeholder, tr.ChatResponseCustomAnswer()), Bare: true, ReadOnly: busy}
						var editor n.Element
						if q.IsSecret {
							// MyGo masks only single-line text inputs.
							editor = t.Input(ctx.Key(q.ID), custom, field).Password()
						} else {
							editor = t.Textarea(ctx.Key(q.ID), custom, field).MinHeight(32).MaxHeight(192)
							if q.Multiline {
								editor.MinHeight(72)
							}
						}
						editor.Width(0).Grow(1).MinWidth(0).Padding(6, 4).FontSize(t.UIFontSize).FontWeight(400).FixedLineHeight(t.UIFontSize + 6)
						focusButton(editor, busy)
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
							valid := !q.Required || q.ExactText || len(answer.Selected) != 0 || strings.TrimSpace(answer.Custom) != ""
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
		if state.Step != step {
			ctx.Invalidate()
		}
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
		items = append(items, chatQuestion{ID: q.ID, Question: q.Title, Header: q.Description, Options: q.Options, AllowCustom: &q.AllowCustom, IsSecret: q.Secret, Multiple: q.Multiple, Required: q.Required, Prefill: q.Prefill, Multiline: q.Multiline, ExactText: q.ExactText, Placeholder: q.Placeholder})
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
				n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).TextColor(t.Tokens.Color("icon"))
				n.Text(ctx, label).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
			})
		}
		if activity.Status == "pending" || activity.Status == "running" {
			line("HelpCircleIcon", tr.ChatResponseAskingQuestionsWaiting(len(questions)))
			return
		}
		if activity.Payload["expired"] == true {
			line("HelpCircleIcon", label+" · "+tr.ChatResponseRequestExpired())
			return
		}
		if activity.Payload["decision"] == "cancel" {
			line("HelpCircleIcon", label+" · "+tr.ChatResponseCancel())
			return
		}
		if activity.Payload["decision"] == "decline" {
			line("HelpCircleIcon", label+" · "+tr.ChatResponseRequestDeclined())
			return
		}
		if answers == nil && activity.Status != "unknown" {
			line("HelpCircleIcon", tr.ChatResponseAskingQuestions(len(questions)))
			line("Task01Icon", tr.ChatResponseInterrupted())
			return
		}
		open := view.expanded[activity.ID]
		if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Expanded: open, MutedForeground: true, Children: func() {
			n.Icon(ctx, icons.Get("HelpCircleIcon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
			n.Text(ctx, label).MinWidth(0).SingleLine().FontSize(t.UIFontSize).FontWeight(400).FontFeatures("tnum")
			d.sourceRowChevron(ctx, open, 14)
		}}).AlignSelf(n.Start).MaxWidthPercent(100).PaddingX(8).Gap(6).Expanded(open).Clicked() {
			view.expanded[activity.ID] = !open
			ctx.Invalidate()
		}
		t.AgentDisclosure(ctx, disclosure, open, func() {
			muted := t.Tokens.Color("muted-foreground")
			const answerIconSize, answerGap = 14, 8
			answerLine := t.UIFontSize + 6
			n.Column(ctx).FillWidth().Padding(4, 8, 0, 8).Gap(14).Children(func() {
				for _, q := range questions {
					n.Column(ctx.Key(q.ID)).FillWidth().Gap(6).Children(func() {
						n.Text(ctx, q.Question).FillWidth().Wrap().FontSize(t.UIFontSize).FontWeight(500)
						status := func(text string) {
							n.Text(ctx, text).FillWidth().PaddingStart(answerIconSize + answerGap).Wrap().FontSize(t.UIFontSize).TextColor(muted)
						}
						if q.IsSecret {
							status(tr.ChatResponsePrivateAnswer())
							return
						}
						values := answers[q.ID]
						if custom := details[q.ID].Custom; strings.TrimSpace(custom) != "" {
							values = []string{custom}
						}
						if len(values) == 1 && values[0] == "" && q.ExactText {
							values = []string{`""`}
						}
						if len(values) == 0 {
							status(tr.ChatResponseNoAnswerProvided())
							return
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
							n.Row(ctx).FillWidth().Gap(answerGap).AlignItems(n.Start).FixedLineHeight(answerLine).Children(func() {
								n.Icon(ctx, icons.Get("Tick02Icon", false)).Size(answerIconSize, answerIconSize).Shrink(0).Margin((answerLine-answerIconSize)/2, 0, 0, 0).AccessHidden(true).TextColor(t.Tokens.Color("icon"))
								n.Column(ctx).Grow(1).MinWidth(0).Gap(4).Children(func() {
									n.Text(ctx, title).FillWidth().Wrap().FontSize(t.UIFontSize)
									if description != "" {
										n.Text(ctx, description).FillWidth().Wrap().FontSize(t.UIFontSize).TextColor(muted)
									}
								})
							})
						}
					})
				}
			})
		})
	})
}
