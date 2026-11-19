package markdown

import (
	"bytes"
	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	ext "github.com/yuin/goldmark/v2/extension/ast"

	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
	"strings"
)

type sourceSpan struct{ start, end int }

var linkSpansKey = parser.NewContextKey()

// The native UI shows the original image syntax. Capture the full source span
// while the CommonMark link parser still has both ends of the construct.
type spannedLinkParser struct{ parser.InlineParser }

func (p spannedLinkParser) Parse(parent ast.Node, reader text.Reader, ctx parser.Context) ast.Node {
	line, start := reader.Position()
	node := p.InlineParser.Parse(parent, reader, ctx)
	if node == nil {
		reader.SetPosition(line, start)
		return literalBracket(reader, start)
	}
	if node.Kind() == ast.KindImage {
		_, end := reader.Position()
		begin := node.Pos()

		spans, _ := ctx.Get(linkSpansKey).(map[ast.Node]sourceSpan)
		if spans == nil {
			spans = make(map[ast.Node]sourceSpan)
			ctx.Set(linkSpansKey, spans)
		}
		spans[node] = sourceSpan{begin, end.Start}
	}
	return node
}

func literalBracket(reader text.Reader, start text.Segment) ast.Node {
	reader.Advance(1)
	return ast.NewText(text.NewSingleLineValueFromSegment(start.WithStop(start.Start+1), reader.Decoder()))
}

// A checkbox marker needs paragraph content after it. In particular, streamed
// prefixes ending at "[x]" must remain literal until the content arrives.
type incompleteTaskParser struct{}

func (incompleteTaskParser) Trigger() []byte { return []byte{'['} }

func (incompleteTaskParser) Parse(parent ast.Node, r text.Reader, ctx parser.Context) ast.Node {
	item, isItem := parent.Parent().(*ast.ListItem)
	if !isItem || parent != item.FirstChild() || parent.HasChildren() {
		return nil
	}
	line, _ := r.PeekLine()
	if len(line) < 3 || line[2] != ']' || (line[1] != 'x' && line[1] != 'X' && line[1] != ' ' && line[1] != '\t') {
		return nil
	}
	para, paragraph := parent.(*ast.Paragraph)
	if !paragraph || (len(line) > 3 && !strings.ContainsRune(" \t\r\n", rune(line[3]))) ||
		(len(para.Source()) == 1 && len(bytes.TrimSpace(line[3:])) == 0) {
		// Give ordinary link syntax the same chance as any other literal bracket.
		return spannedLinkParser{parser.NewLinkParser()}.Parse(parent, r, ctx)
	}
	return nil
}

// remark recognizes a GFM autolink after a literal '<' while its closing
// bracket is still streaming. Complete angle links and HTML are parsed first.
type angleLinkParser struct{}

var literalLinkParser = parser.New(parser.WithExtensions(extension.NewLinkifyParser()))

func (angleLinkParser) Trigger() []byte { return []byte{'<'} }

func (angleLinkParser) Parse(parent ast.Node, r text.Reader, ctx parser.Context) ast.Node {
	if ctx.IsInLinkLabel() {
		return nil
	}
	line, start := r.PeekLine()
	if len(line) < 2 {
		return nil
	}
	stop := bytes.IndexAny(line[1:], " \r\n\t<>")
	if stop < 0 {
		stop = len(line) - 1
	}
	candidate := line[1 : 1+stop]
	if !bytes.ContainsAny(candidate, ".@") && !bytes.HasPrefix(candidate, []byte("https://")) && !bytes.HasPrefix(candidate, []byte("http://")) {
		return nil
	}
	para, ok := literalLinkParser.Parse(candidate).FirstChild().(*ast.Paragraph)
	if !ok {
		return nil
	}
	link, ok := para.FirstChild().(*ast.AutoLink)
	if !ok || link.Label.IsOwned() {
		return nil
	}
	label := link.Label.Index()
	pos := start.Start + 1
	val := text.NewSingleLineValueFromIndex(text.NewIndex(pos, pos+label.Stop), text.IdentityDecoder)
	result := ast.NewAutoLink(text.NewSingleLineValueFromString(link.Destination.Value(candidate), text.IdentityDecoder), val, ast.WithAutoLinkText(val))
	result.SetPos(pos)
	parent.AppendChild(ast.NewText(text.NewSingleLineValueFromSegment(start.WithStop(pos), r.Decoder())))
	r.Advance(1 + label.Stop)
	return result
}

// GFM pairs single tildes with singles and double tildes with doubles.
type chatStrikeParser struct{}

func (chatStrikeParser) Trigger() []byte { return []byte{'~'} }

func (p chatStrikeParser) Parse(_ ast.Node, r text.Reader, ctx parser.Context) ast.Node {
	line, _ := r.PeekLine()
	if len(line) == 0 || r.PrecedingCharacter() == '~' || bytes.HasPrefix(line, []byte("~~~")) {
		return nil
	}
	return parser.ParseDelimiter(r, 1, p, ctx)
}

func (chatStrikeParser) IsDelimiter(c byte) bool { return c == '~' }

func (chatStrikeParser) CanOpenCloser(a, b *parser.Delimiter) bool {
	return a.Char == b.Char && a.OriginalLength == b.OriginalLength
}

func (chatStrikeParser) OnMatch(int) ast.Node { return ext.NewStrikethrough() }
