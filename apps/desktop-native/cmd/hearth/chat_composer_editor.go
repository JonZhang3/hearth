package main

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/editorappearance"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/fileicons"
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
	metadata   string
	height     float32
}

func composerEditorText(body string, raw json.RawMessage) rt.Text {
	draft := core.ReadChatDocument(body, raw)
	// Protect line breaks and semantic tokens from the Markdown importer.
	// In particular, underscores in paths are never Markdown delimiters.
	marker := "\ue000"
	for strings.Contains(body, marker) {
		marker += "\ue000"
	}
	var spans []composerReference
	var source strings.Builder
	last := 0
	for _, item := range draft.Inline {
		start := ui.UTF16ByteOffset(body, item.Start)
		end := ui.UTF16ByteOffset(body, item.End)
		if strings.ContainsAny(body[start:end], "\r\n") {
			continue
		}
		ref := composerReference{token: body[start:end], skill: item.Invocation}
		if file := draft.Context(item.ContextID); file != nil {
			ref.file = *file
		}
		spans = append(spans, ref)
		source.WriteString(body[last:start])
		source.WriteString(marker)
		last = end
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
				ref := spans[at]
				p.Runs = append(p.Runs, rt.Run{Text: string(rt.ObjectReplacement), Attributes: rt.Attributes{
					Attachment: &rt.Attachment{Name: ref.token, Data: ref},
				}})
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
	if e.doc != nil && body == e.source && string(raw) == e.metadata {
		return
	}
	references := composerReferenceIdentity(body, raw)
	if e.doc != nil && body == e.source && references == e.references {
		e.metadata = string(raw)
		return
	}
	e.doc = rt.NewDocument(composerEditorText(body, raw))
	e.source, e.references, e.metadata = body, references, string(raw)
}

func (e *composerEditor) saved(body string, raw json.RawMessage) {
	e.source, e.references, e.metadata = body, composerReferenceIdentity(body, raw), string(raw)
}

func composerReferenceIdentity(body string, raw json.RawMessage) string {
	doc := core.ReadChatDocument(body, raw)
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
	draft := core.ReadChatDocument(prior, raw)
	marker := "\ue001"
	for strings.Contains(text.String(), marker) {
		marker += "\ue001"
	}
	var spans []composerReference
	body := text.ComposerMarkdown(func(a rt.Attachment) string {
		if ref, ok := a.Data.(composerReference); ok {
			spans = append(spans, ref)
			return marker
		}
		return ""
	})
	if len(spans) == 0 && len(draft.Inline) == 0 && len(raw) == 0 {
		return body, nil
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
	for _, ref := range spans {
		before, rest, found := strings.Cut(body, marker)
		if !found {
			break
		}
		out.WriteString(before)
		units += core.UTF16Length(before)
		start := units
		out.WriteString(ref.token)
		units += core.UTF16Length(ref.token)
		draft.Inline = append(draft.Inline, core.ChatInline{ContextID: ref.file.ID, Invocation: ref.skill, Start: start, End: units})
		if ref.file.ID != "" && draft.Context(ref.file.ID) == nil {
			draft.Contexts = append(draft.Contexts, ref.file)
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
		Font: ui.Font{Family: t.UIFont, Size: t.UIFontSize, LineHeight: 1.5},
		Theme: &rt.Theme{
			Text: t.Tokens.Color("foreground"), Muted: t.Tokens.Color("muted-foreground"),
			Caret: t.Tokens.Color("primary"), Link: t.Tokens.Color("primary"),
			Selection: t.Tokens.Color("primary").Alpha(.25),
			CodeFont:  t.UIMonospaceFont, CodeSize: 1, CodeBackground: t.Tokens.Color("muted"),
			CodeBlockBackground: t.Tokens.Color("muted"), CodeBlockRadius: .85, CodeBlockPadding: [2]float32{.8, .55},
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
			ref, ok := data.(composerReference)
			if !ok {
				return 0, 0, nil
			}
			label, icon, color := ref.skill, composerSkillIcon(ref.skill), t.Tokens.Color("skill-foreground")
			var artwork *ui.SVG
			if ref.file.ID != "" {
				label, icon, color = path.Base(ref.file.Label), "", t.Tokens.Color("primary")
				if ref.file.PathKind == "directory" {
					icon = "Folder01Icon"
				} else {
					artwork, color = fileicons.Artwork(ref.file.Label, t.Tokens.Dark)
				}
			}
			shape := d.composerInlineObject(label, icon, artwork, color, 300, ref.skill != "")
			return shape.Width, shape.Height, shape.Draw
		},
	}
}

func composerEditorLineBreak(doc *rt.Document) {
	doc.InsertText(composerLineBreak)
}

const composerClipboardFormat transfer.Format = "application/x-hearth-composer+json"

type composerClipboard struct {
	Text      string              `json:"text"`
	Workspace string              `json:"workspaceId"`
	Contexts  []c.ChatFileContext `json:"contexts"`
	Inline    []core.ChatInline   `json:"inline"`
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
					view.failure = fmt.Errorf("%s", d.tr.UserErrorsFileSize())
					d.window.Invalidate()
				} else {
					d.importComposerAttachments(view, nil, image, false)
				}
				return true
			}
		}
	}
	return composerEditorClipboard(editor, view.snapshot.Thread.WorkspaceID, command, writable)
}

func composerEditorClipboard(editor *composerEditor, workspace, command string, writable bool) bool {
	doc := editor.doc
	switch command {
	case "copy", "cut":
		a, b := doc.Selection()
		if a == b {
			return false
		}
		body, raw := composerEditorSnapshot(doc.Text().Slice(min(a, b), max(a, b)), "", nil)
		selected := core.ReadChatDocument(body, raw)
		clip, err := json.Marshal(composerClipboard{body, workspace, selected.Contexts, selected.Inline})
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
		plain, err := data.Read(transfer.Text)
		if err != nil || !utf8.Valid(plain) || len(plain) == 0 {
			return true
		}
		body := strings.ReplaceAll(strings.ReplaceAll(string(plain), "\r\n", "\n"), "\r", "\n")
		a, b := doc.Selection()
		current := doc.Text()
		if current.ParagraphStyleAt(a).CodeBlock && current.ParagraphStyleAt(b).CodeBlock &&
			(a == b || min(a, b) != 0 || max(a, b) != current.Len()) {
			doc.InsertText(body)
			return true
		}
		if command == "pasteAndMatchStyle" {
			doc.InsertText(body)
			return true
		}
		var metadata json.RawMessage
		if raw, _ := data.Read(composerClipboardFormat); len(raw) > 0 && len(raw) <= 512*1024 {
			var clip composerClipboard
			if json.Unmarshal(raw, &clip) == nil && clip.Text == body && clip.Workspace == workspace && len(clip.Contexts) <= 100 && len(clip.Inline) <= 100 {
				refs := core.ReadChatDocument(body, core.ChatDocument{Contexts: clip.Contexts, Inline: clip.Inline}.Encode())
				for i := range refs.Contexts {
					ref := &refs.Contexts[i]
					if ref.Kind != "file" || !c.ValidFileRelativePath(ref.Label) || core.UTF16Length(ref.Label) > 512 || ref.PathKind != "file" && ref.PathKind != "directory" {
						continue
					}
					old := ref.ID
					ref.ID = uuid.NewString()
					ref.Text = "File: " + ref.Label
					if ref.PathKind == "directory" {
						ref.Text = "Directory: " + ref.Label
					}
					for j := range refs.Inline {
						if refs.Inline[j].ContextID == old {
							refs.Inline[j].ContextID = ref.ID
						}
					}
				}
				refs.Inline = slices.DeleteFunc(refs.Inline, func(span core.ChatInline) bool {
					if span.ContextID == "" {
						return span.Invocation == "" || core.UTF16Length(span.Invocation) > 256
					}
					ref := refs.Context(span.ContextID)
					return ref == nil || ref.Kind != "file" || !c.ValidFileRelativePath(ref.Label) ||
						core.UTF16Length(ref.Label) > 512 || ref.PathKind != "file" && ref.PathKind != "directory"
				})
				metadata = refs.Encode()
			}
		}
		insert := composerEditorText(body, metadata)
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
				return true
			}
		}
		doc.Insert(insert)
		return true
	}
	return false
}
