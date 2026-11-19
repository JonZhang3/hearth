package main

import (
	"slices"
	"strings"
	"unicode/utf8"

	md "github.com/JonZhang3/hearth/apps/desktop-native/internal/markdown"
	rt "github.com/egoist/mygo/ui/richtext"
	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/util"
)

type composerImageReference struct {
	composerReference
	start, end int
}

type composerMarkdownImage struct {
	source, label, definition string
	references                []composerImageReference
}

type composerLiteralSource string

const composerDefinitionTag = "markdown-reference-definition"

type composerReferenceDefinition struct {
	source, indent string
	separated      bool
}

type composerInlineSpan struct {
	start, end int
	data       any
}

func composerMediaSpans(body string) []composerInlineSpan {
	// Composer only needs the Markdown tree when loading text with image or formula syntax.
	// The editor keeps its own document during typing, selection and undo.
	if !strings.Contains(body, "![") && !strings.Contains(body, "$") {
		return nil
	}
	var p md.Parser
	doc, err := p.ParseDocument(body)
	if err != nil {
		return nil
	}
	var spans []composerInlineSpan
	_ = ast.Walk(doc.Root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		image, ok := node.(*ast.Image)
		if !ok {
			if definition, ok := node.(*ast.LinkReferenceDefinition); ok {
				// MyGo's importer consumes definition paragraphs. Preserve their text
				// so reference-style image tokens keep resolving after send and edit.
				if start, end, ok := composerDefinitionRange(body, doc, definition); ok {
					spans = append(spans, composerInlineSpan{start, end, preserveComposerDefinition(body, start, end)})
				}
				return ast.WalkSkipChildren, nil
			}
			if _, raw, _, _, ok := doc.Math(node); ok && raw != "" {
				start := doc.Offset(node.Pos())
				spans = append(spans, composerInlineSpan{start, start + len(raw), composerLiteralSource(strings.Clone(raw))})
				return ast.WalkSkipChildren, nil
			}
			return ast.WalkContinue, nil
		}
		if start, end, ok := doc.ImageRange(image); ok {
			var label strings.Builder
			const labelBytes = 256
			_ = ast.Walk(image, func(child ast.Node, entering bool) (ast.WalkStatus, error) {
				if !entering {
					return ast.WalkContinue, nil
				}
				var part string
				switch child := child.(type) {
				case *ast.Text:
					part = child.Value.Value(doc.Bytes)
					if child.SoftLineBreak() || child.HardLineBreak() {
						part += " "
					}
				case *ast.CodeSpan:
					part = child.Value.Value(doc.Bytes)
				}
				remaining := labelBytes - label.Len()
				if len(part) > remaining {
					for remaining > 0 && !utf8.RuneStart(part[remaining]) {
						remaining--
					}
					label.WriteString(part[:remaining])
					label.WriteRune('…')
					return ast.WalkStop, nil
				}
				label.WriteString(part)
				return ast.WalkContinue, nil
			})
			spans = append(spans, composerInlineSpan{start, end, &composerMarkdownImage{
				source: strings.Clone(body[start:end]), label: strings.Join(strings.Fields(label.String()), " "),
				definition: composerImageDefinition(doc, image, body[start:end]),
			}})
		}
		return ast.WalkSkipChildren, nil
	})
	return spans
}

func composerDefinitionRange(body string, doc *md.Document, definition *ast.LinkReferenceDefinition) (int, int, bool) {
	start := doc.Offset(definition.Pos())
	end := doc.Offset(definition.Destination.Index().Stop)
	if title := definition.Title.Indices(); len(title) > 0 {
		end = max(end, doc.Offset(title[len(title)-1].Stop))
	}
	if end < start || end > len(body) {
		return 0, 0, false
	}
	if lineEnd := strings.IndexAny(body[end:], "\r\n"); lineEnd >= 0 {
		end += lineEnd
	} else {
		end = len(body)
	}
	return start, end, true
}

// The Markdown importer drops blank lines inside containers. Keep the boundary
// and the definition's continuation indentation for serialization.
func preserveComposerDefinition(body string, start, end int) composerReferenceDefinition {
	lineStart := strings.LastIndexAny(body[:start], "\r\n") + 1
	prefix := body[lineStart:start]
	if quote := strings.LastIndexByte(prefix, '>'); quote >= 0 {
		prefix = strings.TrimPrefix(prefix[quote+1:], " ")
	}
	var indent string
	if strings.Trim(prefix, " \t") == "" {
		indent = strings.Clone(prefix)
	}
	var separated bool
	if lineStart > 0 {
		previous := strings.TrimSuffix(body[:lineStart], "\n")
		previous = strings.TrimSuffix(previous, "\r")
		line := previous[strings.LastIndexAny(previous, "\r\n")+1:]
		separated = strings.Trim(line, "> \t") == ""
	}
	return composerReferenceDefinition{source: strings.Clone(body[start:end]), indent: indent, separated: separated}
}

// Keep definitions editable, but hand their source to the serializer like
// other protected Markdown. Formatting elsewhere in the paragraph must not
// escape the syntax that resolves the image.
func protectComposerDefinitions(text rt.Text) rt.Text {
	type definition struct {
		start, end int
		source     composerLiteralSource
	}
	var definitions []definition
	for at, run := range text.Runs(0, text.Len()) {
		if run.Attributes.Tag != composerDefinitionTag {
			continue
		}
		raw := strings.TrimSuffix(run.Text, "\n")
		if raw == "" {
			continue
		}
		definitions = append(definitions, definition{
			start: at, end: at + utf8.RuneCountInString(raw),
			source: composerLiteralSource(strings.ReplaceAll(raw, composerLineBreak, "\n")),
		})
	}
	for _, def := range slices.Backward(definitions) {
		text = text.ReplaceString(def.start, def.end, string(rt.ObjectReplacement), rt.Attributes{
			Attachment: &rt.Attachment{Data: def.source},
		})
	}
	return text
}

func composerImageDefinition(doc *md.Document, image *ast.Image, raw string) string {
	reference := image.Reference
	if reference == nil {
		return ""
	}
	label := reference.Value.Bytes(doc.Bytes)
	if reference.ReferenceLinkKind == ast.ReferenceLinkKindCollapsed {
		if end := strings.LastIndexByte(raw, '['); end >= 3 {
			label = []byte(raw[2 : end-1])
		}
	}
	return util.ToLinkReference(label)
}

func standaloneComposerDefinition(doc *md.Document, definition *ast.LinkReferenceDefinition) string {
	start, end, ok := composerDefinitionRange(doc.Source, doc, definition)
	if !ok {
		return ""
	}
	raw := doc.Source[start:end]
	if !strings.ContainsAny(raw, "\r\n") {
		return raw
	}

	// The source between the AST values can contain quote markers and list
	// indentation. Serialize just the parsed values when leaving that container.
	var out strings.Builder
	out.WriteByte('[')
	out.WriteString(definition.Label.Str(doc.Bytes))
	out.WriteString("]: ")
	destination := definition.Destination.Index()
	angled := doc.Bytes[destination.Start-1] == '<'
	if angled {
		out.WriteByte('<')
	}
	out.WriteString(definition.Destination.Str(doc.Bytes))
	if angled {
		out.WriteByte('>')
	}
	if title := definition.Title.Indices(); len(title) > 0 {
		out.WriteByte(' ')
		out.WriteByte(doc.Bytes[title[0].Start-1])
		out.WriteString(definition.Title.Str(doc.Bytes))
		out.WriteByte(doc.Bytes[title[len(title)-1].Stop])
	}
	return out.String()
}

// The copied selection can omit definitions that resolve its image tokens.
// Copy only those dependencies, and leave the selected reference syntax intact.
func copyComposerImageDefinitions(body, source string, selection rt.Text) string {
	var needed map[string]bool
	for _, run := range selection.Runs(0, selection.Len()) {
		if run.Attributes.Attachment == nil {
			continue
		}
		image, ok := run.Attributes.Attachment.Data.(*composerMarkdownImage)
		if !ok || image.definition == "" {
			continue
		}
		if needed == nil {
			needed = make(map[string]bool)
		}
		needed[image.definition] = true
	}
	if len(needed) == 0 {
		return body
	}
	var p md.Parser
	selected, _ := p.ParseDocument(body)
	if selected != nil {
		_ = ast.Walk(selected.Root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
			if definition, ok := node.(*ast.LinkReferenceDefinition); entering && ok {
				delete(needed, util.ToLinkReference(definition.Label.Bytes(selected.Bytes)))
			}
			if len(needed) == 0 {
				return ast.WalkStop, nil
			}
			return ast.WalkContinue, nil
		})
	}
	if len(needed) == 0 || source == "" {
		return body
	}
	original, err := p.ParseDocument(source)
	if err != nil {
		return body
	}
	var dependencies strings.Builder
	_ = ast.Walk(original.Root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if definition, ok := node.(*ast.LinkReferenceDefinition); entering && ok {
			key := util.ToLinkReference(definition.Label.Bytes(original.Bytes))
			if needed[key] {
				if copied := standaloneComposerDefinition(original, definition); copied != "" {
					if dependencies.Len() > 0 {
						dependencies.WriteByte('\n')
					}
					dependencies.WriteString(copied)
					delete(needed, key)
				}
			}
		}
		if len(needed) == 0 {
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	if dependencies.Len() == 0 {
		return body
	}
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	if !strings.HasSuffix(body, "\n\n") {
		body += "\n"
	}
	return body + dependencies.String()
}

var composerSourceLineBreaks = strings.NewReplacer("\r\n", composerLineBreak, "\r", composerLineBreak, "\n", composerLineBreak)

func composerMarker(source, marker string) string {
	prefix := marker[:len("\ue000")]
	for strings.Contains(source, marker) {
		marker = prefix + marker
	}
	return marker
}
