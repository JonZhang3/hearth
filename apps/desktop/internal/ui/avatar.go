package ui

import (
	n "github.com/egoist/mygo/ui"
	"time"
)

type AvatarSize string

const (
	AvatarDefault AvatarSize = "default"
	AvatarSmall   AvatarSize = "sm"
	AvatarXSmall  AvatarSize = "xs"
	AvatarLarge   AvatarSize = "lg"
)

func avatarSize(size AvatarSize) float32 {
	switch size {
	case AvatarXSmall:
		return 16
	case AvatarSmall:
		return 24
	case AvatarLarge:
		return 40
	default:
		return 32
	}
}

// AvatarOptions accepts the image resource from its caller, which owns loading,
// cancellation and stale-response rejection. A nil image displays the original fallback.
type AvatarOptions struct {
	Size                   AvatarSize
	Image                  n.ImageSource
	Alt, Fallback          string
	FallbackContent, Badge func()
	FallbackDelay          time.Duration
}

// Avatar clips only the image/fallback; its status badge remains outside that clip.
func (t *Theme) Avatar(ctx *n.Context, o AvatarOptions) n.Element {
	size := avatarSize(o.Size)
	root := n.Box(ctx).Size(size, size).Shrink(0).Radius(size / 2).Unselectable()
	born := n.Local(root, "fallback-origin", func() time.Time { return ctx.Now() })
	root.Children(func() {
		image := n.Box(ctx).Fill().Radius(size / 2).Clip()
		image.Children(func() {
			if o.Image != nil {
				t.AvatarImage(ctx, o.Image, o.Alt)
				return
			}
			if ctx.Now().Sub(*born) >= o.FallbackDelay {
				fallback := o.Fallback
				if o.FallbackContent != nil {
					fallback = ""
				}
				t.AvatarFallback(ctx, o.Size, fallback).Children(func() {
					if o.FallbackContent != nil {
						o.FallbackContent()
					}
				})
			} else {
				ctx.AnimationFrame()
			}
		})
		n.Box(ctx).Absolute().Fill().Radius(size/2).Border(1, t.Tokens.Color("edge")).IgnoreInput(true).AccessHidden(true)
		if o.Badge != nil {
			t.AvatarBadge(ctx, o.Size).Children(func() {
				if o.Size != AvatarSmall && o.Size != AvatarXSmall {
					o.Badge()
				}
			})
		}
	})
	return root
}
func (t *Theme) AvatarImage(ctx *n.Context, source n.ImageSource, alt string) n.Element {
	return n.Image(ctx, source).Fill().Fit(n.Cover).Role(n.RoleImage).Label(alt)
}
func (t *Theme) AvatarFallback(ctx *n.Context, size AvatarSize, text string) n.Element {
	font := t.UIFontSize
	switch size {
	case AvatarSmall:
		font -= 2
	case AvatarXSmall:
		font = max(8, font-5)
	}
	return n.Box(ctx).Fill().Radius(avatarSize(size) / 2).Background(t.Tokens.Color("sunken")).TextColor(t.Tokens.Color("muted-foreground")).FontSize(font).Center().Children(func() {
		if text != "" {
			n.Text(ctx, text)
		}
	})
}
func (t *Theme) AvatarBadge(ctx *n.Context, size AvatarSize) n.Element {
	diameter := float32(10)
	switch size {
	case AvatarXSmall:
		diameter = 6
	case AvatarSmall:
		diameter = 8
	case AvatarLarge:
		diameter = 12
	}
	badge := n.Box(ctx).Absolute().Right(0).Bottom(0).ZIndex(1).Size(diameter, diameter).Radius(diameter / 2).Background(t.Tokens.Color("primary")).TextColor(t.Tokens.Color("primary-foreground")).Center()
	return outerBorder(badge, diameter/2, 2, t.Tokens.Color("background"))
}

type AvatarGroupContent struct {
	ctx          *n.Context
	theme        *Theme
	count        int
	large, small bool
	counts       []n.Element
}

func (t *Theme) AvatarGroup(ctx *n.Context, content func(*AvatarGroupContent)) n.Element {
	root := n.Row(ctx).AlignItems(n.Center)
	root.Children(func() {
		g := &AvatarGroupContent{ctx: ctx, theme: t}
		content(g)
		size := AvatarDefault
		if g.large {
			size = AvatarLarge
		}
		if g.small {
			size = AvatarSmall
		}
		for _, e := range g.counts {
			diameter := avatarSize(size)
			e.Size(diameter, diameter).Radius(diameter / 2)
			outerBorder(e, diameter/2, 2, t.Tokens.Color("background"))
		}
	})
	return root
}
func (g *AvatarGroupContent) Avatar(o AvatarOptions) n.Element {
	e := g.theme.Avatar(g.ctx, o)
	if g.count > 0 {
		e.MarginStart(-8)
	}
	g.count++
	g.large = g.large || o.Size == AvatarLarge
	g.small = g.small || o.Size == AvatarSmall
	return outerBorder(e, avatarSize(o.Size)/2, 2, g.theme.Tokens.Color("background"))
}
func (g *AvatarGroupContent) Count(text string) n.Element {
	e := g.theme.AvatarGroupCount(g.ctx, text, AvatarDefault)
	if g.count > 0 {
		e.MarginStart(-8)
	}
	g.count++
	g.counts = append(g.counts, e)
	return e
}
func (t *Theme) AvatarGroupCount(ctx *n.Context, text string, size AvatarSize) n.Element {
	diameter := avatarSize(size)
	count := n.Box(ctx).Size(diameter, diameter).Shrink(0).Radius(diameter / 2).Background(t.Tokens.Color("sunken")).TextColor(t.Tokens.Color("muted-foreground")).FontSize(t.UIFontSize).Center().Children(func() { n.Text(ctx, text) })
	return outerBorder(count, diameter/2, 2, t.Tokens.Color("background"))
}
