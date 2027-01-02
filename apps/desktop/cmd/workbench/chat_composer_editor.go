package main

import (
	"bytes"
	"encoding/json"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/editorappearance"
	"github.com/JonZhang3/hearth/apps/desktop/internal/fileicons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	rt "github.com/egoist/mygo/ui/richtext"
	"github.com/google/uuid"
)

const composerLineBreak = "\u2028"

type composerReference struct {
	token, skill string
	file         c.ChatFileContext
}

type composerEditor struct {
	// The editor owns committed text and undo. The draft owns non-editor fields.
	doc        *rt.Document
	source     string
	references string
	metadata   json.RawMessage
	height     float32
	// composing reports that an input method composes text in the last
	// paragraph, which doc does not hold yet.
	composing bool
}

func composerEditorText(body string, raw json.RawMessage) rt.Text {
	var draft core.ChatDocument
	if len(raw) > 0 {
		draft = core.ReadChatDocument(body, raw)
	}
	media := composerMediaSpans(body)
	if len(draft.Inline) == 0 && len(media) == 0 {
		return rt.ParseComposerMarkdown(body)
	}
	// Protect semantic tokens and exact image syntax from the Markdown importer.
	// In particular, underscores in reference paths are never delimiters.
	marker := composerMarker(body, "\ue000\ue002")
	var refs []composerInlineSpan
	bytesSoFar, unitsSoFar := 0, 0
	for _, item := range draft.Inline {
		start := bytesSoFar + ui.UTF16ByteOffset(body[bytesSoFar:], item.Start-unitsSoFar)
		end := start + ui.UTF16ByteOffset(body[start:], item.End-item.Start)
		bytesSoFar, unitsSoFar = end, item.End
		if strings.ContainsAny(body[start:end], "\r\n") {
			continue
		}
		ref := composerReference{token: body[start:end], skill: item.Invocation}
		if file := draft.Context(item.ContextID); file != nil {
			ref.file = *file
		}
		refs = append(refs, composerInlineSpan{start, end, ref})
	}
	var spans []composerInlineSpan
	for _, object := range media {
		for len(refs) > 0 && refs[0].end <= object.start {
			spans = append(spans, refs[0])
			refs = refs[1:]
		}
		count := 0
		for count < len(refs) && refs[count].start < object.end {
			count++
		}
		if count > 0 {
			image, ok := object.data.(*composerMarkdownImage)
			if !ok || refs[0].start < object.start || refs[count-1].end > object.end {
				continue
			}
			// The image is one editor object, but legacy ranges in its label
			// still round-trip with their original syntax.
			offset, units := object.start, 0
			for _, span := range refs[:count] {
				units += core.UTF16Length(body[offset:span.start])
				end := units + core.UTF16Length(body[span.start:span.end])
				image.references = append(image.references, composerImageReference{span.data.(composerReference), units, end})
				offset, units = span.end, end
			}
			refs = refs[count:]
		}
		spans = append(spans, object)
	}
	spans = append(spans, refs...)
	var source strings.Builder
	last := 0
	for _, span := range spans {
		source.WriteString(body[last:span.start])
		source.WriteString(marker)
		last = span.end
	}
	source.WriteString(body[last:])
	at := 0
	var paragraphs []rt.Paragraph
	for _, paragraph := range rt.ParseComposerMarkdown(source.String()).Paragraphs() {
		p := rt.Paragraph{Style: paragraph.Style}
		for _, run := range paragraph.Runs {
			for {
				raw, rest, found := strings.Cut(run.Text, marker)
				if raw != "" {
					p.Runs = append(p.Runs, rt.Run{Text: raw, Attributes: run.Attributes})
				}
				if !found || at >= len(spans) {
					break
				}
				object := spans[at].data
				switch value := object.(type) {
				case composerReferenceDefinition:
					if value.separated && len(p.Runs) == 0 && len(paragraphs) != 0 {
						previous := paragraphs[len(paragraphs)-1]
						if len(previous.Runs) != 0 || previous.Style.QuoteDepth != p.Style.QuoteDepth || previous.Style.Quote != p.Style.Quote {
							paragraphs = append(paragraphs, rt.Paragraph{Style: rt.ParagraphStyle{Quote: p.Style.Quote, QuoteDepth: p.Style.QuoteDepth}})
						}
					}
					definition := value.source
					if p.Style.Indent > 0 && p.Style.List == rt.NoList {
						definition = value.indent + definition
					}
					attrs := run.Attributes
					attrs.Tag = composerDefinitionTag
					p.Runs = append(p.Runs, rt.Run{Text: composerSourceLineBreaks.Replace(definition), Attributes: attrs})
				case composerLiteralSource:
					p.Runs = append(p.Runs, rt.Run{
						Text:       composerSourceLineBreaks.Replace(string(value)),
						Attributes: run.Attributes,
					})
				case composerReference:
					p.Runs = append(p.Runs, rt.Run{Text: string(rt.ObjectReplacement), Attributes: rt.Attributes{
						Attachment: &rt.Attachment{Name: value.token, Data: value},
					}})
				case *composerMarkdownImage:
					p.Runs = append(p.Runs, rt.Run{Text: string(rt.ObjectReplacement), Attributes: rt.Attributes{
						Attachment: &rt.Attachment{Name: value.label, Data: value},
					}})
				}
				at++
				run.Text = rest
			}
		}
		paragraphs = append(paragraphs, p)
	}
	if at != len(spans) {
		// Malformed markup must not hide a reference or discard draft text.
		return rt.NewText(body)
	}
	return rt.TextOf(paragraphs...)
}

func (e *composerEditor) load(body string, raw json.RawMessage) {
	if e.doc != nil && body == e.source && bytes.Equal(raw, e.metadata) {
		e.metadata = raw
		return
	}
	references := composerReferenceIdentity(body, raw)
	if e.doc != nil && body == e.source && references == e.references {
		e.metadata = raw
		return
	}
	e.doc = rt.NewDocument(composerEditorText(body, raw))
	e.source, e.references, e.metadata = body, references, raw
}

func (e *composerEditor) saved(body string, raw json.RawMessage) {
	e.source, e.references, e.metadata = body, composerReferenceIdentity(body, raw), raw
}

func composerReferenceIdentity(body string, raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	doc := core.ReadChatDocument(body, raw)
	if len(doc.Inline) == 0 {
		return ""
	}
	refs := make([]c.ChatFileContext, 0, len(doc.Inline))
	for _, item := range doc.Inline {
		if ref := doc.Context(item.ContextID); ref != nil {
			refs = append(refs, *ref)
		}
	}
	data, _ := json.Marshal(struct {
		Inline []core.ChatInline
		Files  []c.ChatFileContext
	}{doc.Inline, refs})
	return string(data)
}

func composerEditorSnapshot(text rt.Text, prior string, raw json.RawMessage) (string, json.RawMessage) {
	bodyText := text.String()
	marker := composerMarker(bodyText, "\ue001\ue002")
	if strings.Contains(bodyText, "]:") {
		text = protectComposerDefinitions(text)
	}
	var math []string
	var formulaMarker string
	if strings.Contains(bodyText, "$") {
		formulaMarker = composerMarker(bodyText, "\ue003\ue002")
		text, math = protectComposerMath(text, formulaMarker)
	}
	var spans []any
	body := text.ComposerMarkdown(func(a rt.Attachment) string {
		switch a.Data.(type) {
		case composerReference, *composerMarkdownImage, composerLiteralSource:
			spans = append(spans, a.Data)
			return marker
		default:
			return ""
		}
	})
	if len(math) > 0 {
		var restored strings.Builder
		for _, formula := range math {
			before, rest, found := strings.Cut(body, formulaMarker)
			if !found {
				break
			}
			restored.WriteString(before)
			restored.WriteString(formula)
			body = rest
		}
		restored.WriteString(body)
		body = restored.String()
	}
	if len(spans) == 0 && len(raw) == 0 {
		return body, nil
	}
	var draft core.ChatDocument
	if len(raw) > 0 {
		draft = core.ReadChatDocument(prior, raw)
	}
	// Rebuild reference ranges from the same immutable text that produced the
	// body. MyGo runes and serialized UTF-16 positions are different.
	for _, item := range draft.Inline {
		for i := len(draft.Contexts) - 1; i >= 0; i-- {
			if draft.Contexts[i].ID == item.ContextID {
				draft.Contexts = append(draft.Contexts[:i], draft.Contexts[i+1:]...)
			}
		}
	}
	draft.Inline = nil
	var out strings.Builder
	units := 0
	addReference := func(ref composerReference, start, end int) {
		draft.Inline = append(draft.Inline, core.ChatInline{ContextID: ref.file.ID, Invocation: ref.skill, Start: start, End: end})
		if ref.file.ID != "" && draft.Context(ref.file.ID) == nil {
			draft.Contexts = append(draft.Contexts, ref.file)
		}
	}
	for _, span := range spans {
		before, rest, found := strings.Cut(body, marker)
		if !found {
			break
		}
		out.WriteString(before)
		units += core.UTF16Length(before)
		switch value := span.(type) {
		case composerReference:
			start := units
			out.WriteString(value.token)
			units += core.UTF16Length(value.token)
			addReference(value, start, units)
		case *composerMarkdownImage:
			out.WriteString(value.source)
			for _, ref := range value.references {
				addReference(ref.composerReference, units+ref.start, units+ref.end)
			}
			units += core.UTF16Length(value.source)
		case composerLiteralSource:
			out.WriteString(string(value))
			units += core.UTF16Length(string(value))
		}
		body = rest
	}
	out.WriteString(body)
	body = out.String()
	var command string
	if json.Unmarshal(draft.Fields["nativeCommand"], &command) == nil {
		value := strings.TrimLeft(body, " \t\n")
		if value != "/"+command && !strings.HasPrefix(value, "/"+command+" ") {
			delete(draft.Fields, "nativeCommand")
		}
	}
	return body, draft.Encode()
}

// composerLineHeight is the Composer's line height, as a multiple of its font size.
const composerLineHeight = 1.5

func (d *desktop) composerEditorOptions(state *composerEditor, label, placeholder string, readOnly bool) rt.EditorOptions {
	t := d.theme
	var syntax editor.Theme
	editorappearance.ApplySyntax(&syntax, t.SyntaxTheme)
	return rt.EditorOptions{
		Label: label, Placeholder: placeholder, ReadOnly: readOnly,
		InstantCodeFence:  true,
		InlineCodePadding: [2]float32{.375, .125},
		StyleRevision:     t.SyntaxTheme,
		StyleCode: func(language, line string) []ui.Span {
			if language == "" || len(line) > 16384 {
				return nil
			}
			lexer := lexers.Get(language)
			if lexer == nil {
				return nil
			}
			tokens, err := chroma.Coalesce(lexer).Tokenise(&chroma.TokeniseOptions{State: "root", Nested: true}, line)
			if err != nil {
				return nil
			}
			var spans []ui.Span
			var assembled strings.Builder
			for token := tokens(); token != chroma.EOF; token = tokens() {
				style := editorappearance.SyntaxTokenStyle(&syntax, token.Type)
				span := ui.Span{Text: token.Value, Color: style.Color, Italic: style.Italic}
				if style.Bold {
					span.Weight = 700
				}
				spans = append(spans, span)
				assembled.WriteString(token.Value)
			}
			if assembled.String() != line {
				return nil
			}
			return spans
		},
		Font: ui.Font{Family: t.UIFont, Size: t.UIFontSize, LineHeight: composerLineHeight},
		Theme: &rt.Theme{
			Text: t.Tokens.Color("foreground"), Muted: t.Tokens.Color("muted-foreground"),
			Caret: t.Tokens.Color("primary"), Link: t.Tokens.Color("primary-text"),
			Selection: t.Tokens.Color("primary").Alpha(.25),
			CodeFont:  t.UIMonospaceFont, CodeSize: 1, CodeBackground: t.Tokens.Color("muted"),
			CodeBlockBackground: t.Tokens.Color("muted"), CodeBlockRadius: .85, CodeBlockPadding: [2]float32{.8, .55},
		},
		// The editor tells only here what it draws besides the document: the text
		// of an input method. It asks again whenever that text changes.
		Spans: func(p int, _ rt.ParagraphStyle, spans []ui.Span) []ui.Span {
			text := state.doc.Text()
			if p == text.ParagraphCount()-1 {
				start, end := text.ParagraphRange(text.Len())
				drawn := 0
				for _, span := range spans {
					drawn += utf8.RuneCountInString(span.Text)
				}
				state.composing = drawn > end-start
			}
			return spans
		},
		OnHeight: func(height float32) {
			if state.height != height {
				state.height = height
				if d.window != nil {
					d.window.Invalidate()
				}
			}
		},
		AttachmentStyle: func(data any) (float32, float32, func(*ui.Painter, ui.Rect)) {
			if image, ok := data.(*composerMarkdownImage); ok {
				label := image.label
				if label == "" {
					label = d.tr.ChatResponsePreviewImage()
				}
				shape := d.composerInlineObject(label, "Image01Icon", nil, t.Tokens.Color("primary"), 300, ui.Transparent)
				return shape.Width, shape.Height, shape.drawInEditor
			}
			ref, ok := data.(composerReference)
			if !ok {
				return 0, 0, nil
			}
			if ref.file.Named() {
				surface, foreground := t.Tokens.Color("raised").MixOklab(t.Tokens.Color("foreground"), .07), t.Tokens.Color("foreground")
				icon, color := d.referenceMark(&ref.file, foreground)
				name, detail := d.agentLabel(&ref.file)
				shape := d.composerPill(name, detail, icon, surface, foreground, color)
				return shape.Width, shape.Height, shape.drawInEditor
			}
			label, icon, color, pill := ref.skill, composerSkillIcon(ref.skill), t.Tokens.Color("skill-foreground"), t.Tokens.Color("skill-surface")
			var artwork *ui.SVG
			if ref.file.ID != "" {
				label, icon, color = path.Base(ref.file.Label), "", t.Tokens.Color("primary")
				pill = ui.Transparent
				if ref.file.Kind == "browser" {
					label, icon = ref.file.Label, "Globe02Icon"
				} else if ref.file.PathKind == "directory" {
					icon = "Folder01Icon"
				} else {
					artwork, color = fileicons.Artwork(ref.file.Label, t.Tokens.Dark)
				}
			}
			shape := d.composerInlineObject(label, icon, artwork, color, 300, pill)
			return shape.Width, shape.Height, shape.drawInEditor
		},
	}
}

func composerEditorLineBreak(doc *rt.Document) {
	doc.InsertText(composerLineBreak)
}

const composerClipboardFormat transfer.Format = "application/x-hearth-composer+json"

type composerClipboard struct {
	Text     string              `json:"text"`
	Worktree string              `json:"worktreeId"`
	Contexts []c.ChatFileContext `json:"contexts"`
	Inline   []core.ChatInline   `json:"inline"`
}

func (d *desktop) richComposerClipboard(view *chatView, editor *composerEditor, command string, writable bool) bool {
	if writable && command == "paste" {
		data, err := mygo.Clipboard.Read(transfer.FileList, transfer.PNG)
		if err == nil {
			if paths, _ := data.Files(); len(paths) != 0 {
				d.importComposerAttachments(view, paths, nil, false)
				return true
			}
			if image, _ := data.Read(transfer.PNG); len(image) != 0 {
				if len(image) > c.ChatFileAttachmentLimit {
					d.toasts.Show(u.ToastWarning, d.tr.UserErrorsFileSize(), u.ToastOptions{})
					d.window.Invalidate()
				} else {
					d.importComposerAttachments(view, nil, image, false)
				}
				return true
			}
		}
	}
	return composerEditorClipboard(editor, view.snapshot.Thread.WorktreeID, command, writable, d.canReferenceChats(view),
		func(text string) { d.addComposerPaste(view, editor, text) },
		func(text string) {
			if utf8.RuneCountInString(text) >= hearthlingLongPaste {
				view.hearthlingCue = assets.HearthlingStartle
			}
		})
}

// composerEditorClipboard runs a clipboard command. Pasted references to other
// Chats and to plugins stay references where chats allows them. Fold, if set, takes a long
// paste in place of the text, and pasted hears of every pasted text.
func composerEditorClipboard(editor *composerEditor, worktree, command string, writable, chats bool, fold, pasted func(string)) bool {
	doc := editor.doc
	switch command {
	case "copy", "cut":
		a, b := doc.Selection()
		if a == b {
			return false
		}
		selection := doc.Text().Slice(min(a, b), max(a, b))
		body, raw := composerEditorSnapshot(selection, "", nil)
		body = copyComposerImageDefinitions(body, editor.source, selection)
		selected := core.ReadChatDocument(body, raw)
		clip, err := json.Marshal(composerClipboard{body, worktree, selected.Contexts, selected.Inline})
		if err != nil {
			return false
		}
		data := transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte(body)), transfer.Bytes(composerClipboardFormat, clip)))
		return mygo.Clipboard.Write(data) == nil
	case "paste", "pasteAndMatchStyle":
		if !writable {
			return true
		}
		data, err := mygo.Clipboard.Read(composerClipboardFormat, transfer.Text)
		if err != nil {
			return true
		}
		pasteComposerText(doc, data, worktree, command, chats, fold, pasted)
		return true
	}
	return false
}

// pastedReferences reads the references of text copied from a Hearth editor, or
// nothing when the clipboard holds none for this body. Skills and files belong to
// the Worktree they were copied in; other Chats, plugins and agents can be
// referenced from any.
func pastedReferences(raw []byte, body, worktree string, chats bool) core.ChatDocument {
	var clip composerClipboard
	if len(raw) == 0 || len(raw) > 512*1024 || json.Unmarshal(raw, &clip) != nil || clip.Text != body || len(clip.Contexts) > 100 || len(clip.Inline) > 100 {
		return core.ChatDocument{}
	}
	refs := core.ReadChatDocument(body, core.ChatDocument{Contexts: clip.Contexts, Inline: clip.Inline}.Encode())
	sameWorktree := clip.Worktree == worktree
	var out core.ChatDocument
	ids := map[string]string{} // Copied context IDs to those of the pasted ones.
	for _, ref := range refs.Contexts {
		copied := ref.ID
		switch {
		case chats && ref.ValidChatReference():
			ref = c.NewChatReference(uuid.NewString(), ref.ThreadID, ref.Label)
		case chats && ref.ValidPluginReference():
			ref = c.NewPluginReference(uuid.NewString(), ref.PluginID, ref.PluginAccountID, ref.Label)
		case chats && ref.ValidAgentReference():
			id, profile, avatar := ref.ProfileID, ref.Profile, ref.Avatar
			ref = c.NewAgentReference(uuid.NewString(), ref.ProviderInstanceID, ref.ModelID, ref.ReasoningEffort, ref.Label)
			ref.ProfileID, ref.Profile, ref.Avatar = id, profile, avatar
		case sameWorktree && ref.Kind == "file" && c.ValidFileRelativePath(ref.Label) && core.UTF16Length(ref.Label) <= 512 &&
			(ref.PathKind == "file" || ref.PathKind == "directory"):
			target := ref.Path
			ref = *composerFileReference(c.ChatPathMatch{Path: ref.Label, Kind: ref.PathKind})
			ref.Path = target
		default:
			continue
		}
		ids[copied] = ref.ID
		out.Contexts = append(out.Contexts, ref)
	}
	for _, span := range refs.Inline {
		if span.ContextID != "" {
			if span.ContextID = ids[span.ContextID]; span.ContextID == "" {
				continue
			}
		} else if !sameWorktree || span.Invocation == "" || core.UTF16Length(span.Invocation) > 256 {
			continue
		}
		out.Inline = append(out.Inline, span)
	}
	return out
}

func pasteComposerText(doc *rt.Document, data transfer.Data, worktree, command string, chats bool, fold, pasted func(string)) {
	plain, err := data.Read(transfer.Text)
	if err != nil || !utf8.Valid(plain) || len(plain) == 0 {
		return
	}
	body := strings.ReplaceAll(strings.ReplaceAll(string(plain), "\r\n", "\n"), "\r", "\n")
	if pasted != nil {
		pasted(body)
	}
	a, b := doc.Selection()
	current := doc.Text()
	if current.ParagraphStyleAt(a).CodeBlock && current.ParagraphStyleAt(b).CodeBlock &&
		(a == b || min(a, b) != 0 || max(a, b) != current.Len()) {
		doc.InsertText(body)
		return
	}
	var refs core.ChatDocument
	if command != "pasteAndMatchStyle" {
		rich, _ := data.Read(composerClipboardFormat)
		refs = pastedReferences(rich, body, worktree, chats)
	}
	// A long paste with references is not folded, which would lose them.
	if fold != nil && len(body) > 1000 && utf8.RuneCountInString(body) > 1000 && len(refs.Inline) == 0 {
		fold(body)
		return
	}
	if command == "pasteAndMatchStyle" {
		doc.InsertText(body)
		return
	}
	insert := composerEditorText(body, refs.Encode())
	if insert.Len() == 0 && insert.ParagraphStyleAt(0).CodeBlock {
		start, end := min(a, b), max(a, b)
		if start == 0 && end == current.Len() {
			doc.Edit(func(edit *rt.Edit) {
				edit.ReplaceString(start, end, "", rt.Attributes{})
				edit.FormatParagraphs(0, 0, func(style *rt.ParagraphStyle) {
					*style = insert.ParagraphStyleAt(0)
				})
				edit.Select(0, 0)
			})
			return
		}
	}
	doc.Insert(insert)
}
