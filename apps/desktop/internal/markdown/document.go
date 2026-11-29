package markdown

import (
	"strings"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	ext "github.com/yuin/goldmark/v2/extension/ast"
)

// Document owns a Goldmark tree and its byte-indexed source.
type Document struct {
	Source    string
	Root      ast.Node
	Bytes     []byte
	linkSpans map[ast.Node]sourceSpan
	bom       int
}

// Offset maps a Goldmark byte position to the input retained by the caller.
func (d *Document) Offset(pos int) int { return max(pos, 0) + d.bom }

// ImageRange returns the original byte range of a parsed inline or reference image.
func (d *Document) ImageRange(node *ast.Image) (start, end int, ok bool) {
	span, ok := d.linkSpans[node]
	if !ok || span.start < 0 || span.end <= span.start || span.end > len(d.Source) {
		return 0, 0, false
	}
	return d.Offset(span.start), d.Offset(span.end), true
}

// ImageSource returns the image Markdown for display fallback.
func (d *Document) ImageSource(node *ast.Image) string {
	span := d.linkSpans[node]
	return d.raw(span.start, span.end)
}

// RawHTML keeps markup inert in Chat while preserving the user's original text.
func (d *Document) RawHTML(node ast.Node) string {
	switch v := node.(type) {
	case *ast.RawHTML:
		if segments := v.Value.Indices(); len(segments) > 0 {
			return d.raw(v.Pos(), segments[len(segments)-1].Stop)
		}
	case *ast.HTMLBlock:
		if segments := v.Value.Segments(); len(segments) > 0 {
			return d.raw(v.Pos(), trimLineEnd(d.Source, v.Pos(), segments[len(segments)-1].Stop))
		}
	}
	return ""
}

// Code returns copyable source and the fenced language.
func (d *Document) Code(node *ast.CodeBlock) (value, language string) {
	language, _ = node.Language(d.Bytes)
	if language == "" && node.CodeBlockKind == ast.CodeBlockKindFenced && node.Pos() >= 0 && node.Pos() < len(d.Source) {
		line, _, _ := strings.Cut(d.Source[node.Pos():], "\n")
		if info := strings.Fields(strings.TrimLeft(line, line[:1])); len(info) > 0 {
			language = info[0]
		}
	}
	return strings.TrimSuffix(normalizeNewlines(node.Value.Str(d.Bytes)), "\n"), language
}

// CodeSpan restores escaped pipes inside GFM table code spans.
func (d *Document) CodeSpan(node *ast.CodeSpan) string {
	value := node.Value.Value(d.Bytes)
	if !strings.Contains(value, "\\|") {
		return value
	}
	for parent := node.Parent(); parent != nil; parent = parent.Parent() {
		if _, cell := parent.(*ext.TableCell); cell {
			return strings.ReplaceAll(value, "\\|", "|")
		}
		if _, block := parent.(ast.BlockNode); block {
			break
		}
	}
	return value
}

// Math returns source, fallback and completeness for the parser's math extension.
func (d *Document) Math(node ast.Node) (source, raw string, display, complete, ok bool) {
	switch v := node.(type) {
	case *inlineMath:
		return v.value, d.raw(v.Pos(), v.end), false, true, true
	case *displayMath:
		value, end := d.displayValue(v)
		return value, d.raw(v.Pos(), end), true, v.closed, true
	}
	return "", "", false, false, false
}

// TaskLeadingBreak preserves the explicit break after a task marker on its own line.
func (d *Document) TaskLeadingBreak(node *ast.Paragraph) bool {
	lines := node.Source()
	if len(lines) < 2 {
		return false
	}
	if _, task := extension.TaskStatusOf(node.Parent()); !task {
		return false
	}
	line := strings.TrimRight(string(lines[0].Bytes(d.Bytes)), "\r\n")
	return len(line) > 3 && strings.TrimSpace(line[3:]) == "" && strings.HasSuffix(line, "  ")
}

func (d *Document) raw(start, end int) string {
	return d.Source[min(max(start, 0), len(d.Source)):min(max(start, end, 0), len(d.Source))]
}

func trimLineEnd(s string, start, end int) int {
	for end > max(start, 0) && (s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return end
}

func normalizeNewlines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}
