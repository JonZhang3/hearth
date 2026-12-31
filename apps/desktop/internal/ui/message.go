package ui

import (
	n "github.com/egoist/mygo/ui"
)

type MessageFrom string
type MessageSide string

const (
	MessageUser      MessageFrom = "user"
	MessageAssistant MessageFrom = "assistant"
	MessageStart     MessageSide = "start"
	MessageEnd       MessageSide = "end"
)

// MessageContext is passed lexically instead of using an ambient mutable Go
// global. Nested messages can never leak their side into another message row.
type MessageContext struct {
	From MessageFrom
	Side MessageSide
}

type MessageOptions struct {
	From      MessageFrom
	Label     string
	AnimateIn bool
}

// Message ports the shared article, alignment context and trailing-edge entrance.
func (t *Theme) Message(ctx *n.Context, o MessageOptions, content func(n.Element, MessageContext)) n.Element {
	scope := MessageContext{From: o.From, Side: MessageStart}
	if scope.From == "" {
		scope.From = MessageAssistant
	}
	root := n.Row(ctx).FillWidth().AlignItems(n.Start).Gap(8).Role(n.RoleArticle).Label(o.Label)
	if scope.From == MessageUser {
		scope.Side = MessageEnd
		root.Reverse().TransformOrigin(1, 1)
	} else {
		root.TransformOrigin(0, 1)
	}
	initial := n.Local(root, "message-entrance", func() bool { return false })
	if !*initial {
		if o.AnimateIn && !ctx.Preferences().ReduceMotion {
			root.Jump("opacity", 0)
			root.Jump("y", 8)
			root.Jump("scale", .95)
		}
		*initial = true
	}
	if o.AnimateIn {
		animation := n.Animation{Spring: n.SpringOptions{Stiffness: 480, Damping: 32, Mass: .62}}
		root.Opacity(root.AnimateTo("opacity", 1, animation)).Translate(0, root.AnimateTo("y", 0, animation))
		scale := root.AnimateTo("scale", 1, animation)
		root.Scale(scale, scale)
	}
	root.Children(func() { content(root, scope) })
	return root
}

func (t *Theme) MessageContent(ctx *n.Context, scope MessageContext) n.Element {
	e := n.Column(ctx).Grow(1).MinWidth(0).Gap(6).AlignItems(n.Start)
	if scope.From == MessageUser {
		e.AlignItems(n.End)
	}
	return e
}
func (t *Theme) MessageHeader(ctx *n.Context, scope MessageContext) n.Element {
	e := n.Row(ctx).AlignItems(n.Center).Gap(6).PaddingX(4).FontSize((t.UIFontSize - 3)).LineHeight(1).TextColor(t.Tokens.Color("muted-foreground"))
	if scope.From == MessageUser {
		e.Justify(n.End)
	}
	return e
}
func (t *Theme) MessageFooter(ctx *n.Context, scope MessageContext) n.Element {
	return t.MessageHeader(ctx, scope).MinHeight(20).Gap(4).LineHeight(1.5)
}
