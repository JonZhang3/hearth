package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

func (d *desktop) sentAnnotations(ctx *n.Context, view *chatView, message c.ChatMessage, group *annotationAttachmentGroup) {
	d.annotationChip(ctx.Key(message.ID), view, message.ThreadID, group, false, func(item c.ChatFileContext) {
		if view.sentAnnotationOpen[message.ID] == item.ID {
			delete(view.sentAnnotationOpen, message.ID)
		} else {
			if view.sentAnnotationOpen == nil {
				view.sentAnnotationOpen = make(map[string]string)
			}
			view.sentAnnotationOpen[message.ID] = item.ID
		}
		ctx.Invalidate()
	})
	if id := view.sentAnnotationOpen[message.ID]; id != "" {
		for _, item := range group.items {
			if item.ID == id {
				t := d.theme
				n.Column(ctx.Key(item.ID)).Width(368).MaxWidthPercent(82).MinWidth(0).Radius(u.RadiusLG).
					Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("well")).Children(func() {
					d.sentAnnotationDetails(ctx, item)
				})
				break
			}
		}
	}
}

func (d *desktop) sentAnnotationDetails(ctx *n.Context, item c.ChatFileContext) {
	t, a := d.theme, item.BrowserAnnotation
	n.Column(ctx).FillWidth().MinWidth(0).Gap(4).Padding(6, 8).Children(func() {
		if comment := strings.TrimSpace(a.Comment); comment != "" {
			n.Text(ctx, comment).Wrap()
		}
		if page := annotationPageURL(a.PageURL); page != "" {
			n.Text(ctx, page).Wrap().TextColor(t.Tokens.Color("muted-foreground"))
		}
		if a.Version < 2 {
			if a.BaseText != "" {
				n.Text(ctx, a.BaseText).Wrap().TextColor(t.Tokens.Color("muted-foreground"))
			} else if a.Version == 0 && item.Text != "" {
				n.Text(ctx, item.Text).Wrap().TextColor(t.Tokens.Color("muted-foreground"))
			}
			return
		}
		var targets []c.BrowserAnnotationTarget
		_ = json.Unmarshal(a.Selection, &targets)
		for i, target := range targets {
			var fields []string
			for _, value := range []string{target.Tag, target.Type, target.Role, target.Name, target.Quote, annotationPageURL(target.FrameURL)} {
				if value != "" && !slices.Contains(fields, value) {
					fields = append(fields, value)
				}
			}
			if len(fields) > 0 {
				n.Text(ctx, strings.Join(fields, " · ")).Wrap()
			}
			if target.Selector != "" {
				path := append(append([]string(nil), target.Path...), target.Selector)
				n.Text(ctx, strings.Join(path, " › ")).Font(t.UIMonospaceFont).Wrap().
					TextColor(t.Tokens.Color("muted-foreground"))
			}
			for _, source := range a.Sources {
				if source.Target == i+1 {
					n.Text(ctx, fmt.Sprintf("%s:%d", source.Path, source.Line)).Wrap()
				}
			}
			for _, change := range a.Changes {
				if change.Target == i+1 {
					n.Text(ctx, fmt.Sprintf("%s · %s → %s", change.Property, change.Before, change.After)).Wrap()
				}
			}
		}
		for _, label := range a.DrawingLabels {
			n.Text(ctx, label).Wrap()
		}
	})
}
