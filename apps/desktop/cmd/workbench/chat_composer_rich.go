package main

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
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

// composerFileReference makes the reference that a path from the menu adds.
func composerFileReference(match c.ChatPathMatch) *c.ChatFileContext {
	label := "File: "
	if match.Kind == "directory" {
		label = "Directory: "
	}
	return &c.ChatFileContext{ID: uuid.NewString(), Kind: "file", Label: match.Name(), Text: label + match.Name(), PathKind: match.Kind, Path: match.Target}
}

// composerChatReference makes the reference that a Chat from the menu adds. Its
// title becomes a single line, since a reference does not span two.
func composerChatReference(match c.ChatReferenceMatch) *c.ChatFileContext {
	reference := c.NewChatReference(uuid.NewString(), match.ThreadID, strings.Join(strings.Fields(match.Title), " "))
	return &reference
}

// replaceComposerSuggestion puts what was chosen from the menu in place of the
// text that opened it: plain text, a reference, or a skill.
func (d *desktop) replaceComposerSuggestion(view *chatView, text string, reference *c.ChatFileContext, skill, command string) {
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
	if reference != nil {
		refs := core.ReadChatDocument(draft.Text, draft.Document)
		if core.UTF16Length(reference.Label) > 512 || len(refs.Contexts) >= 100 {
			return
		}
		ref.file, ref.token = *reference, "@"+reference.Label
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

// textCenter is how far above the baseline the middle of the text is, where
// icons and pills drawn beside it are centered: half the height of a capital, as
// MyGo centers text in its line. Chinese characters share it closely.
func textCenter(font n.Font) float32 {
	if capital := font.Metrics().CapHeight; capital > 0 {
		return capital / 2
	}
	return .36 * font.Size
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
	layout, width := inlineLabel(label, labelFont, available)
	if svg != nil {
		width += iconSize + iconGap
	}
	centerAboveBaseline := textCenter(bodyFont)
	labelBaseline := float32(0)
	if lines := layout.Lines(); len(lines) != 0 {
		labelBaseline = lines[0].Baseline
	}
	descent := max(height/2-centerAboveBaseline, 0)
	return composerObjectArt{Width: width + 2*padX, Height: height, Descent: descent, Draw: func(p *n.Painter, r n.Rect, baseline float32) {
		center := baseline - centerAboveBaseline
		x := r.X + padX
		if skill {
			r.Y = center - r.H/2
			p.Fill(r, pill, 6)
		}
		if svg != nil {
			p.Icon(svg, n.Rect{X: x, Y: center - iconSize/2, W: iconSize, H: iconSize}, color)
			x += iconSize + iconGap
		}
		p.TextLayout(layout, x, baseline-labelBaseline, labelColor)
	}}
}

// inlineLabel shapes the label of an inline object, shortened to the available
// width. Richtext measures objects during shaping and IME callbacks, when the
// build context is no longer valid, so it takes the font the painter uses.
func inlineLabel(label string, font n.Font, available float32) (*n.TextLayout, float32) {
	measure := func(text string) (*n.TextLayout, float32) {
		layout := n.ShapeText(text, font, 0)
		width, _ := layout.Size()
		return layout, width
	}
	layout, width := measure(label)
	if available > font.Size && width > available {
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
	return layout, width
}

// chatReferenceIcon marks a Chat wherever one can be referenced.
const chatReferenceIcon = "Chat01Icon"

// referenceMark is the picture of what a reference names and the color to draw it
// in, which is transparent for a mark with colors of its own.
func (d *desktop) referenceMark(reference *c.ChatFileContext, text n.Color) (n.ImageSource, n.Color) {
	switch reference.Kind {
	case c.ChatContextPlugin:
		return d.pluginGlyph(reference.PluginID, text)
	case c.ChatContextAgent:
		if picture := d.agentPicture(d.referenceAvatar(reference)); picture != nil {
			return portraitMark{picture}, n.Transparent
		}
		if kind := d.providerInstanceKind(reference.ProviderInstanceID); kind != "" {
			return assets.ProviderMark(kind, d.theme.Tokens.Dark), n.Transparent
		}
		return icons.Get("BotIcon", false), text
	}
	return icons.Get(chatReferenceIcon, false), d.theme.Tokens.Color("muted-foreground")
}

// portraitMark is the picture of a role, which a pill shows in a circle.
type portraitMark struct{ n.ImageSource }

// agentLabel splits the label of a picked agent into its name and what was chosen
// for it.
func (d *desktop) agentLabel(reference *c.ChatFileContext) (name, detail string) {
	for _, entry := range d.chat.catalog {
		if entry.InstanceID == reference.ProviderInstanceID && reference.ModelID != "" {
			if chosen, ok := strings.CutPrefix(reference.Label, entry.DisplayName+" "); ok {
				return entry.DisplayName, chosen
			}
		}
	}
	return reference.Label, ""
}

// composerPillWidth is the width a pill takes at most; longer names are cut.
const composerPillWidth = 300

// composerPill draws a reference to another Chat, a plugin or an agent: a pill of
// the given surface with its mark, colored as referenceMark says, and the title in
// the text's own font and baseline. detail follows the title in a quieter color.
// The pill is taller than the text it takes up, so a line with one keeps its
// height.
func (d *desktop) composerPill(title, detail string, mark n.ImageSource, surface, foreground, icon n.Color) composerObjectArt {
	const (
		padX    = 8 // between the pill's edge and its content
		iconGap = 5
		margin  = 4 // between the pill and the text around it
		radius  = 6
	)
	size := d.theme.UIFontSize
	height := size + 6
	font := n.Font{Family: d.theme.UIFont, Size: size}
	centerAboveBaseline := textCenter(font)
	layout, width := inlineLabel(title, font, composerPillWidth-2*padX-size-iconGap)
	labelBaseline := float32(0)
	if lines := layout.Lines(); len(lines) != 0 {
		labelBaseline = lines[0].Baseline
	}
	quiet, gap, titleWidth := layout, float32(5), width
	if detail != "" {
		var detailWidth float32
		quiet, detailWidth = inlineLabel(detail, font, composerPillWidth-2*padX-size-iconGap-width-gap)
		width += gap + detailWidth
	}
	return composerObjectArt{Width: width + size + iconGap + 2*(padX+margin), Height: size, Draw: func(p *n.Painter, r n.Rect, baseline float32) {
		center := baseline - centerAboveBaseline
		pill := n.Rect{X: r.X + margin, Y: center - height/2, W: r.W - 2*margin, H: height}
		p.Fill(pill, surface, radius)
		box := n.Rect{X: pill.X + padX, Y: center - size/2, W: size, H: size}
		if portrait, ok := mark.(portraitMark); ok {
			p.Clip(box, box.W/2, func() { p.Image(portrait.ImageSource, box, n.Cover) })
		} else if svg, ok := mark.(*n.SVG); ok && icon != n.Transparent {
			p.Icon(svg, box, icon)
		} else {
			p.Image(mark, box, n.Contain)
		}
		p.TextLayout(layout, pill.X+padX+size+iconGap, baseline-labelBaseline, foreground)
		if detail != "" {
			p.TextLayout(quiet, pill.X+padX+size+iconGap+titleWidth+gap, baseline-labelBaseline, foreground.Alpha(.65))
		}
	}}
}

func composerSkillIcon(invocation string) string {
	if strings.HasPrefix(invocation, "hearth-") && strings.Contains(invocation, ":") {
		return "PuzzleIcon"
	}
	return "BookOpen02Icon"
}
