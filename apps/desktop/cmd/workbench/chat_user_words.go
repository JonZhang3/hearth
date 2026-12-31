package main

import (
	"bytes"
	"encoding/json"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// userWords lists what the user wrote in the main chat that went to a child with a
// message, which itself holds only the task. It is empty for any other message.
func (view *chatView) userWords(message c.ChatMessage) []c.AgentUserMessage {
	if message.Role != "user" || !bytes.Contains(message.Document, []byte(`"userMessages"`)) {
		return nil
	}
	if words, ok := view.sentWords[message.ID]; ok {
		return words
	}
	var document struct{ UserMessages c.AgentUserMessages }
	_ = json.Unmarshal(message.Document, &document)
	if view.sentWords == nil {
		view.sentWords = map[string][]c.AgentUserMessage{}
	}
	view.sentWords[message.ID] = document.UserMessages.Items
	return document.UserMessages.Items
}

// chatUserWords says under a child's task how much of the user's own words went with
// it, and unfolds them. The attachments are at the top of the message like any other's.
func (d *desktop) chatUserWords(ctx *n.Context, view *chatView, message c.ChatMessage) {
	words := view.userWords(message)
	if len(words) == 0 {
		return
	}
	t, id := d.theme, "words:"+message.ID
	open, muted := view.expanded[id], t.Tokens.Color("muted-foreground")
	label := d.tr.ChatAgentsUserWords(len(words))
	n.Column(ctx.Key(id)).FillWidth().AlignItems(n.End).Gap(4).Children(func() {
		trigger := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Children: func() {
			n.Text(ctx, label).SingleLine().FontSize(t.UIFontSize - 1).FontWeight(400)
			icon := "ArrowRight01Icon"
			if open {
				icon = "ArrowDown01Icon"
			}
			n.Icon(ctx, icons.Get(icon, false)).Size(14, 14)
		}}).Expanded(open).TextColor(muted).PaddingX(8).MarginEnd(-8)
		if trigger.Clicked() {
			view.holdChatTitle(trigger)
			if view.expanded == nil {
				view.expanded = map[string]bool{}
			}
			view.expanded[id] = !open
			ctx.AnimationFrame()
		}
		if !open {
			return
		}
		list := n.Column(ctx).MaxWidth(chatUserWordsWidth).Gap(10).Padding(2, 0, 4, 14)
		list.Draw(func(p *n.Painter, r n.Rect) {
			p.Fill(n.Rect{X: r.X, Y: r.Y, W: 1, H: r.H}, t.Tokens.Color("border"), 0)
		})
		list.Children(func() {
			for _, word := range words {
				n.Column(ctx.Key(word.ID)).Gap(2).Children(func() {
					line := func(text string, color n.Color) {
						if text != "" {
							n.Text(ctx, text).Wrap().Selectable().FontSize(t.UIFontSize).TextColor(color)
						}
					}
					line(word.Question, muted)
					line(word.Text, t.Tokens.Color("foreground"))
					for _, name := range word.Attachments {
						line(name, muted)
					}
				})
			}
		})
	})
}

// chatUserWordsWidth keeps the unfolded words as narrow as a message.
const chatUserWordsWidth float32 = 560
