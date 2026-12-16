package main

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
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
	Draw                   func(*n.Painter, n.Rect, float32)
}

func (a composerObjectArt) drawInEditor(p *n.Painter, r n.Rect) {
	// The editor reports attachment boxes that end at the text baseline.
	a.Draw(p, r, r.Y+r.H)
}

// composerInlineObject draws a file or image reference, or a skill on a pill of
// the given color, with its label in the icon's color. Files pass no pill.
func (d *desktop) composerInlineObject(label, icon string, svg *n.SVG, color n.Color, maxWidth float32, pill n.Color) composerObjectArt {
	t := d.theme
	skill := pill != n.Transparent
	size := t.UIFontSize
	iconSize := size
	if svg == nil && icon != "" {
		svg = icons.Get(icon, false)
	}
	bodyFont := n.Font{Family: t.UIFont, Size: size}
	labelFont := n.Font{Family: t.UIMonospaceFont, Size: size}
	labelColor := t.Tokens.Color("primary-text")
	padX := float32(0)
	height := size
	iconGap := float32(3)
	if skill {
		padX = 8
		height += 4 // 2 DIPs above and below the inline content.
		iconGap = 5
		maxWidth = min(maxWidth, 30*size*.6)
		labelFont = bodyFont
		labelColor = color
	}
	available := maxWidth - 2*padX
	if svg != nil {
		available -= iconSize + iconGap
	}
	// Richtext measures objects during shaping and IME callbacks, when the
	// build context is no longer valid. Measure with the same explicit font
	// and size used by the painter.
	measure := func(text string) (*n.TextLayout, float32) {
		layout := n.ShapeText(text, labelFont, 0)
		width, _ := layout.Size()
		return layout, width
	}
	layout, width := measure(label)
	if available > size && width > available {
		chars := []rune(label)
		lo, hi := 0, len(chars)
		for lo < hi {
			mid := (lo + hi + 1) / 2
			_, w := measure(string(chars[:mid]) + "…")
			if w <= available {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		layout, width = measure(string(chars[:lo]) + "…")
	}
	if svg != nil {
		width += iconSize + iconGap
	}
	bodyMetrics := bodyFont.Metrics()
	centerAboveBaseline := (bodyMetrics.Ascent - bodyMetrics.Descent) / 2
	labelBaseline := float32(0)
	if lines := layout.Lines(); len(lines) != 0 {
		labelBaseline = lines[0].Baseline
	}
	descent := max(height/2-centerAboveBaseline, 0)
	return composerObjectArt{Width: width + 2*padX, Height: height, Descent: descent, Draw: func(p *n.Painter, r n.Rect, baseline float32) {
		center := baseline - centerAboveBaseline
		x := r.X + padX
		iconCenter := center
		labelY := baseline - labelBaseline
		if skill {
			r.Y = center - r.H/2
			p.Fill(r, pill, 6)
			// Optically center the label while keeping a common baseline across skill names.
			labelY -= size / 10
		} else {
			// Monospace reference labels sit lower than the body font's
			// metric center. Align the icon with the visible label.
			iconCenter += size / 8
		}
		if svg != nil {
			p.Icon(svg, n.Rect{X: x, Y: iconCenter - iconSize/2, W: iconSize, H: iconSize}, color)
			x += iconSize + iconGap
		}
		p.TextLayout(layout, x, labelY, labelColor)
	}}
}

func composerSkillIcon(invocation string) string {
	if strings.HasPrefix(invocation, "hearth-") && strings.Contains(invocation, ":") {
		return "PuzzleIcon"
	}
	return "BookOpen02Icon"
}
