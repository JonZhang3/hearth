// Package markdown parses Native Chat messages into presentation nodes.
package markdown

import (
	"bytes"
	"errors"
	"strings"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
	"github.com/yuin/goldmark/v2/util"
)

// Parser parses a complete message or the current prefix of a streaming message.
type Parser struct{}

var chatParser = parser.New(
	parser.WithExtensions(extension.NewLinkifyParser(), extension.NewTaskListItemParser(), extension.NewFootnoteParser()),
	parser.WithParagraphTransformers(util.Prioritized[parser.ParagraphTransformer](chatTableParser{}, 200)),
	parser.WithBlockParsers(
		util.Prioritized[parser.BlockParser](displayMathParser{}, 700),
		util.Prioritized[parser.BlockParser](indentedCodeParser{parser.NewCodeBlockParser()}, 499),
	),
	parser.WithInlineParsers(
		util.Prioritized[parser.InlineParser](inlineMathParser{}, 100),
		util.Prioritized[parser.InlineParser](spannedLinkParser{parser.NewLinkParser()}, 199),
		util.Prioritized[parser.InlineParser](incompleteTaskParser{}, -1),
		util.Prioritized[parser.InlineParser](angleLinkParser{}, 450),
		util.Prioritized[parser.InlineParser](chatStrikeParser{}, 500),
	),
)

// ParseDocument preserves the source without projecting the tree into a second node format.
func (*Parser) ParseDocument(source string) (*Document, error) {
	if len(source) > 4*1024*1024 {
		return nil, errors.New("Markdown content exceeds the message limit")
	}
	input := strings.TrimPrefix(source, "\ufeff")
	doc := &Document{Source: input, bom: len(source) - len(input)}
	if strings.Contains(input, "\r") {
		var normalized strings.Builder
		normalized.Grow(len(input))
		for i := 0; i < len(input); i++ {
			c := input[i]
			if c == '\r' && (i+1 == len(input) || input[i+1] != '\n') {
				c = '\n'
			}
			normalized.WriteByte(c)
		}
		input = normalized.String()
	}
	doc.Bytes = util.StringToReadOnlyBytes(input)
	ctx := parser.NewContext()
	doc.Root = chatParser.Parse(doc.Bytes, parser.WithContext(ctx))
	doc.linkSpans, _ = ctx.Get(linkSpansKey).(map[ast.Node]sourceSpan)
	return doc, nil
}

// Goldmark trims whitespace-only trailing code lines. Chat preserves spaces
// beyond the four-column indentation, since users can copy the code verbatim.
type indentedCodeParser struct{ parser.BlockParser }

// Indented code can follow a GFM table immediately, even though it cannot
// interrupt an ordinary paragraph. Let Goldmark own the entire code block.
func (indentedCodeParser) CanInterruptParagraph() bool { return true }

func (p indentedCodeParser) Open(parent ast.Node, reader text.Reader, ctx parser.Context) (ast.Node, parser.State) {
	if ctx.BlockIndent() < 4 {
		return nil, parser.NoChildren
	}
	if paragraph, ok := ctx.LastOpenedBlock().Node.(*ast.Paragraph); ok &&
		(paragraph.Parent() != parent || !paragraphContainsTable(paragraph, reader.Source(), ctx)) {
		return nil, parser.NoChildren
	}
	return p.BlockParser.Open(parent, reader, ctx)
}

func (p indentedCodeParser) Close(node ast.Node, reader text.Reader, ctx parser.Context) {
	block := node.(*ast.CodeBlock)
	lines := block.Value.Segments()
	count := len(lines)
	for count > 0 && len(bytes.TrimRight(lines[count-1].Bytes(reader.Source()), "\r\n")) == 0 {
		count--
	}
	p.BlockParser.Close(node, reader, ctx)
	for _, line := range lines[len(block.Value.Segments()):count] {
		block.Value.AppendSegment(line)
	}
}

func (p indentedCodeParser) Continue(node ast.Node, reader text.Reader, ctx parser.Context) parser.State {
	line, source := reader.PeekLine()
	indent, _ := util.IndentPositionPadding(line, reader.LineOffset(), source.Padding, 4)
	state := p.BlockParser.Continue(node, reader, ctx)
	if state&parser.Continue != 0 && indent < 0 && len(line) > 0 && line[len(line)-1] != '\n' {
		// A partial, unindented final blank line has no code content at EOF.
		block := node.(*ast.CodeBlock)
		block.Value.Truncate(len(block.Value.Segments()) - 1)
	}
	return state
}
