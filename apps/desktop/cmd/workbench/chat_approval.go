package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type chatApprovalOption struct{ ID, Label, Scope, Host string }

// chatApprovalText is what an approval asks: the request in words, and the details
// it is about, such as a command. Either can be empty.
func chatApprovalText(tr i18n.Translator, activity c.ChatActivity) (request, details string) {
	var approval struct {
		Request, Details, Description string
		Permission                    *c.ChatPermissionRequest
	}
	_ = json.Unmarshal(activity.Interaction, &approval)
	request, details = approval.Request, approval.Details
	if request == "" && details == "" {
		details = approval.Description
	}
	if approval.Permission != nil && approval.Permission.Directory != "" {
		details = approval.Permission.Directory + "\n" + details
	}
	if details == "" && request == "" {
		details = activity.Detail
	}
	if details == "" && request == "" && activity.Title != "approval" {
		request = activity.Title
	}
	details = chatNamedToolLabel(details)
	if activity.Payload["provider"] != "opencode" { // There it can be a command.
		request = chatApprovalRequestLabel(request)
	}
	var work struct{ Name, Title, RuntimeMode string }
	raw, _ := json.Marshal(activity.Payload["agentRequest"])
	if _ = json.Unmarshal(raw, &work); work.Name != "" {
		if work.RuntimeMode == "provider-default" {
			request = tr.ChatResponseAgentRequestOwnRules(work.Name, work.Title)
		} else {
			permission, _ := tr.ChatPermissionLabel(work.RuntimeMode)
			request = tr.ChatResponseAgentRequest(work.Name, work.Title, permission)
		}
	}
	return request, details
}

// chatApprovalCard fills panel with a request for approval. inline is one of
// several in the timeline, so no key answers it.
func (d *desktop) chatApprovalCard(ctx *n.Context, panel n.Element, activity c.ChatActivity, count int, submitting, disabled, focus, inline bool, respond func(string)) {
	t, tr := d.theme, d.tr
	var approval struct {
		URL     string
		Options []chatApprovalOption
	}
	_ = json.Unmarshal(activity.Interaction, &approval)
	menu := n.Local(panel, "decisions", func() u.ContextMenuState { return u.ContextMenuState{AlignEnd: true, FitContent: true} })
	expanded := n.Local(panel, "details", func() bool { return false })
	header, icon := tr.ChatResponseApproval(), "ShieldQuestionMarkIcon"
	if activity.EventType == "item/commandExecution/requestApproval" {
		header, icon = tr.TerminalName(), "ComputerTerminal01Icon"
	}
	// Under its row a child says itself what it wants.
	if command, _ := activity.Payload["command"].(string); inline && (command != "" || activity.EventType == "item/commandExecution/requestApproval") {
		header = tr.ChatResponseApprovalCommand()
	}
	n.Row(ctx).FillWidth().AlignItems(n.Center).Gap(6).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
		if inline {
			n.Text(ctx, header).FontSize(t.UIFontSize).FontWeight(500).TextColor(t.Tokens.Color("foreground")).Grow(1)
		} else {
			n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).AccessHidden(true)
			n.Text(ctx, header).FontSize(t.SmallFontSize()).Grow(1)
		}
		if submitting {
			t.Spinner(ctx, tr.ChatResponseSubmitting())
		}
		if count > 1 {
			n.Text(ctx, fmt.Sprintf("1 / %d", count)).FontSize(t.SmallFontSize()).FontFeatures("tnum")
		}
	})
	request, details := chatApprovalText(tr, activity)
	if request != "" {
		n.Scroll(ctx).FillWidth().MaxHeight(96).Children(func() { n.Text(ctx, request).FillWidth().Wrap().Selectable().FontSize(t.UIFontSize) })
	}
	if rules, _ := activity.Payload["alwaysPatterns"].(string); rules != "" {
		details = strings.TrimSpace(details + "\n" + tr.ChatPermissionOpenCodeRules() + "\n" + rules)
	}
	if details != "" {
		box := n.Column(ctx).FillWidth().MinWidth(0).Padding(8, 10).Radius(u.RadiusLG).Background(t.Tokens.Color("sunken"))
		box.Children(func() {
			line := t.CodeFontSize * 1.5
			text := func() n.Element {
				return n.Text(ctx, details).FillWidth().Wrap().Selectable().Font(t.CodeFont).FontSize(t.CodeFontSize).FixedLineHeight(line).TextColor(t.Tokens.Color("muted-foreground"))
			}
			if *expanded {
				n.Scroll(ctx).FillWidth().MaxHeight(180).Children(func() { text() })
			} else {
				text().MaxLines(3)
			}
			width := box.LayoutBounds().W - 20
			long := strings.Count(details, "\n") >= 3 || len(details) > 512
			if !long && width > 0 {
				_, h := ctx.MeasureText(width, n.Span{Text: details, Font: t.CodeFont, Size: t.CodeFontSize})
				_, singleLine := ctx.MeasureText(width, n.Span{Text: "M", Font: t.CodeFont, Size: t.CodeFontSize})
				long = h > 3*singleLine+0.5
			}
			if *expanded || long {
				label := tr.ChatShowFullMessage()
				if *expanded {
					label = tr.ChatShowLess()
				}
				t.DisclosureButton(ctx, label, expanded).AlignSelf(n.End).MarginStart(0).MarginEnd(-5)
			}
		})
	}
	if validBrowserURL(approval.URL) && approval.URL != blankBrowserPage && t.Button(ctx, u.ButtonOptions{Label: approval.URL, Variant: u.ButtonLink, Disabled: disabled}).Clicked() {
		if err := mygo.Shell.OpenExternal(approval.URL); err != nil {
			d.showChatError(d.tr.ErrorTitlesOpenLink(), err)
		}
	}
	if activity.Payload["provider"] == "opencode" && slices.ContainsFunc(approval.Options, func(choice chatApprovalOption) bool { return choice.ID == "acceptAlways" }) {
		n.Text(ctx, tr.ChatPermissionOpenCodeScope()).FillWidth().Wrap().FontSize(t.SmallFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
	}

	var allow, deny chatApprovalOption
	var actions []u.ContextMenuAction
	for _, choice := range approval.Options {
		switch choice.ID {
		case "":
			continue
		case "accept":
			allow = choice
		case "decline":
			deny = choice
		default:
			label := d.chatApprovalLabel(choice.Label)
			if choice.Host != "" {
				label += " · " + choice.Host
			}
			opt := u.ContextMenuAction{ID: choice.ID, Label: label, Disabled: disabled}
			scope := choice.Scope
			if scope == "" && choice.ID == "acceptAlways" {
				scope, _ = activity.Payload["alwaysPatterns"].(string)
			}
			if scope != "" {
				opt.RenderIcon = func(ctx *n.Context) {
					info := n.Icon(ctx, icons.Get("InformationCircleIcon", false)).Size(16, 16)
					t.Tooltip(ctx, info, scope)
				}
			}
			actions = append(actions, opt)
		}
	}
	wasOpen := menu.Open
	n.Row(ctx).FillWidth().Justify(n.End).AlignItems(n.Center).Wrap().Gap(6).Children(func() {
		decision := func(choice chatApprovalOption, hint string, variant u.ButtonVariant) n.Element {
			label := d.chatApprovalLabel(choice.Label)
			if choice.ID == "accept" && activity.Payload["provider"] == "opencode" {
				label = tr.ChatPermissionOpenCodeOnce()
			} else if choice.ID == "accept" && activity.Payload["agentRequest"] != nil {
				// Hearth asks once per Chat whether an agent may work for it.
				label = tr.ChatResponseAcceptForSession()
			}
			if inline {
				return t.Button(ctx.Key(choice.ID), u.ButtonOptions{Label: label, Variant: variant, Size: "sm", Disabled: disabled})
			}
			return t.Button(ctx.Key(choice.ID), u.ButtonOptions{Label: label, Variant: variant, Size: "sm", Disabled: disabled, Children: func() {
				n.Text(ctx, label).SingleLine()
				t.Kbd(ctx, hint, false).AccessHidden(true)
			}}).PaddingEnd(4) // As much as above and below the key.
		}
		if deny.ID != "" {
			button := decision(deny, "Esc", u.ButtonOutline)
			if focus && allow.ID == "" && !disabled {
				button.Focus()
			}
			if button.Clicked() {
				respond(deny.ID)
			}
		}
		n.Row(ctx).Gap(0).AlignItems(n.Center).Children(func() {
			if allow.ID != "" {
				button := decision(allow, "↵", u.ButtonDefault)
				if len(actions) > 0 {
					button.Radius(u.RadiusLG, 0, 0, u.RadiusLG)
				}
				if focus && !disabled {
					button.Focus()
				}
				if button.Clicked() {
					respond(allow.ID)
				}
			}
			if len(actions) > 0 {
				variant := u.ButtonOutline
				if allow.ID != "" {
					variant = u.ButtonDefault
				}
				trigger := t.Button(ctx.Key("more"), u.ButtonOptions{Label: tr.CommonMoreActions(), Variant: variant, Size: "icon-sm", Popup: n.PopupMenu, Expanded: menu.Open, Disabled: disabled, Children: func() { n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(14, 14) }})
				if allow.ID != "" {
					trigger.Radius(0, u.RadiusLG, u.RadiusLG, 0)
				} else if deny.ID == "" && focus && !disabled {
					trigger.Focus()
				}
				if id := t.ContextMenu(ctx, menu, trigger, actions); id != "" && !disabled {
					respond(id)
				}
			}
		})
	})
	// Escape in the choices menu closes the menu without answering the request.
	if !inline && !disabled && !wasOpen && !menu.Open && deny.ID != "" && panel.Shortcut(0, n.KeyEscape) && !ctx.ShortcutRepeated() {
		respond(deny.ID)
	}
}
