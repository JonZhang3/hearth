package main

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	n "github.com/egoist/mygo/ui"
	rt "github.com/egoist/mygo/ui/richtext"
	"github.com/google/uuid"
)

type chatComposerRich struct {
	editor composerEditor
	input  n.Element
}

func (d *desktop) saveComposerDocument(view *chatView, text string, raw json.RawMessage) {
	prior := view.draft.ViewSnapshot()
	if prior.Text == text && bytes.Equal(prior.Document, raw) {
		return
	}
	view.input = text
	view.draft.Set(text, raw)
	d.scheduleChatComposerSave(view)
}

func (d *desktop) replaceComposerSuggestion(view *chatView, text string, file *c.ChatPathMatch, skill, command string) {
	menu := &view.composerMenu
	editor := &view.composerRich.editor
	if editor.doc == nil {
		return
	}
	start, end := menu.caret, menu.selectionEnd
	if menu.trigger != 0 {
		start, end = menu.start, menu.end
	} else if text == "" {
		menu.close()
		return
	}
	current := editor.doc.Text()
	if start < 0 || end < start || end > current.Len() {
		menu.close()
		return
	}
	draft := view.draft.Snapshot()
	ref := composerReference{}
	if file != nil {
		refs := core.ReadChatDocument(draft.Text, draft.Document)
		if core.UTF16Length(file.Path) > 512 || len(refs.Contexts) >= 100 {
			return
		}
		label := "File: "
		if file.Kind == "directory" {
			label = "Directory: "
		}
		ref.file = c.ChatFileContext{ID: uuid.NewString(), Kind: "file", Label: file.Path, Text: label + file.Path, PathKind: file.Kind}
		ref.token = "@" + file.Path
	} else if skill != "" {
		if core.UTF16Length(skill) > 256 {
			return
		}
		ref.token, ref.skill = "/"+skill, skill
	}
	insert := rt.NewText(text)
	if ref.token != "" {
		insert = rt.TextOf(rt.Paragraph{Runs: []rt.Run{
			{Text: string(rt.ObjectReplacement), Attributes: rt.Attributes{Attachment: &rt.Attachment{Name: ref.token, Data: ref}}},
			{Text: strings.TrimPrefix(text, ref.token)},
		}})
	}
	editor.doc.Edit(func(edit *rt.Edit) {
		edit.Replace(start, end, insert)
		edit.Select(start+insert.Len(), start+insert.Len())
	})
	menu.close()
	menu.dismissed = editor.doc.Text().String()
	d.captureRichComposerDraft(view)
	if command != "" {
		next := view.draft.Snapshot()
		parsed := core.ReadChatDocument(next.Text, next.Document)
		parsed.Fields["nativeCommand"], _ = json.Marshal(command)
		d.saveComposerDocument(view, next.Text, parsed.Encode())
	}
	view.focusComposer = true
}

type composerObjectArt struct {
	Width, Height, Descent float32
	Draw                   func(*n.Painter, n.Rect)
}

func (d *desktop) composerInlineObject(label, icon string, svg *n.SVG, color n.Color, maxWidth float32, skill bool) composerObjectArt {
	t := d.theme
	size := t.UIFontSize
	iconSize := size
	if svg == nil && icon != "" {
		svg = icons.Get(icon, false)
	}
	span := n.Span{Text: label, Font: t.UIMonospaceFont, Size: size, Color: t.Tokens.Color("primary")}
	pad := float32(0)
	iconGap := float32(3)
	if skill {
		pad = 6
		iconGap = 5
		maxWidth = min(maxWidth, 30*size*.6)
		span.Font = t.UIFont
		span.Color = t.Tokens.Color("skill-foreground")
	}
	available := maxWidth - 2*pad
	if svg != nil {
		available -= iconSize + iconGap
	}
	// Richtext measures objects during shaping and IME callbacks, when the
	// build context is no longer valid. Measure with the same explicit font
	// and size used by the painter.
	measure := func() float32 {
		width, _ := n.ShapeRichText([]n.Span{span}, n.Font{Family: span.Font, Size: span.Size}, 0).Size()
		return width
	}
	width := measure()
	if available > size && width > available {
		chars := []rune(label)
		lo, hi := 0, len(chars)
		for lo < hi {
			mid := (lo + hi + 1) / 2
			span.Text = string(chars[:mid]) + "…"
			w := measure()
			if w <= available {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		span.Text = string(chars[:lo]) + "…"
		width = measure()
	}
	if svg != nil {
		width += iconSize + iconGap
	}
	return composerObjectArt{Width: width + 2*pad, Height: size, Descent: size * .23, Draw: func(p *n.Painter, r n.Rect) {
		x := r.X + pad
		if skill {
			p.Fill(r, t.Tokens.Color("skill-surface"), 6)
		}
		if svg != nil {
			p.Icon(svg, n.Rect{X: x, Y: r.Y + (r.H-iconSize)/2, W: iconSize, H: iconSize}, color)
			x += iconSize + iconGap
		}
		p.RichText(x, r.Y+r.H/2-size*.63, 0, span)
	}}
}

func composerSkillIcon(invocation string) string {
	if strings.HasPrefix(invocation, "hearth-") && strings.Contains(invocation, ":") {
		return "PuzzleIcon"
	}
	return "BookOpen02Icon"
}
