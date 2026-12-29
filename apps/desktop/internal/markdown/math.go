package markdown

import (
	"bytes"
	"sort"
	"strings"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
)

type inlineMath struct {
	ast.BaseInline
	value string
	end   int
}

var inlineMathKind = ast.NewNodeKind("InlineMath")

func (*inlineMath) Kind() ast.NodeKind            { return inlineMathKind }
func (n *inlineMath) Dump(_ []byte) *ast.NodeDump { return ast.NewNodeDump(n, nil) }

type inlineMathParser struct{}

func (inlineMathParser) Trigger() []byte { return []byte{'$'} }

// SingleDollarsAreMath tells a formula between single dollar signs from amounts
// and variables, such as "$80 make $3,840" or "$HOME and $PATH". The closing sign
// of a formula has no digit after it, and no space before it unless the opening
// sign has one after it too. content is the text between the signs, after what
// follows them.
func SingleDollarsAreMath(content, after string) bool {
	if after != "" && after[0] >= '0' && after[0] <= '9' {
		return false
	}
	return strings.TrimRight(content, " \t\r\n") == content || strings.TrimLeft(content, " \t\r\n") != content
}

type dollarRun struct {
	line    int
	segment text.Segment
}

type mathRuns struct {
	parent   ast.Node
	byLength map[int][]dollarRun
}

var mathRunsKey = parser.NewContextKey()

func (inlineMathParser) Parse(parent ast.Node, r text.Reader, ctx parser.Context) ast.Node {
	line, opening := r.Position()
	rest, _ := r.PeekLine()
	size := dollarCount(rest)
	if size == 0 {
		return nil
	}

	// Index the remaining runs once per inline block. An incomplete message can
	// contain many unmatched delimiters, so rescanning on each opener is costly.
	runs, _ := ctx.Get(mathRunsKey).(*mathRuns)
	if runs == nil || runs.parent != parent {
		runs = &mathRuns{parent: parent, byLength: make(map[int][]dollarRun)}
		for i := line; ; i++ {
			current, segment := r.PeekLine()
			if len(current) == 0 {
				break
			}
			for offset := 0; offset < len(current); {
				next := bytes.IndexByte(current[offset:], '$')
				if next < 0 {
					break
				}
				offset += next
				count := dollarCount(current[offset:])
				pos := segment.Start - segment.Padding + offset
				runs.byLength[count] = append(runs.byLength[count], dollarRun{i, segment.WithStart(pos)})
				offset += count
			}
			r.AdvanceLine()
		}
		r.SetPosition(line, opening)
		ctx.Set(mathRunsKey, runs)
	}
	candidates := runs.byLength[size]
	index := sort.Search(len(candidates), func(i int) bool { return candidates[i].segment.Start > opening.Start })
	// Consume an entire run without a partner as text. Starting in the middle
	// would turn a shorter, unrelated run into its closing delimiter.
	plain := func() ast.Node {
		r.SetPosition(line, opening)
		r.Advance(size)
		return ast.NewText(text.NewSingleLineValueFromSegment(opening.WithStop(opening.Start+size), r.Decoder()))
	}
	if index == len(candidates) {
		return plain()
	}
	closing := candidates[index]
	var value string
	if closing.line == line {
		value = string(r.Source()[opening.Start+size : closing.segment.Start])
	} else {
		var content strings.Builder
		r.Advance(size)
		for i := line; i < closing.line; i++ {
			text, _ := r.PeekLine()
			content.Write(text)
			r.AdvanceLine()
		}
		_, last := r.PeekLine()
		content.Write(last.WithStop(closing.segment.Start).Bytes(r.Source()))
		value = content.String()
	}
	// One byte is enough: a line may hold many signs, and copying its rest for each is costly.
	after := closing.segment.Start + size
	if size == 1 && !SingleDollarsAreMath(value, string(r.Source()[after:min(after+1, closing.segment.Stop)])) {
		return plain()
	}
	value = normalizeNewlines(value)
	if len(value) >= 2 && mathSpace(value[0]) && mathSpace(value[len(value)-1]) && strings.Trim(value, " \n") != "" {
		value = value[1 : len(value)-1]
	}
	r.SetPosition(closing.line, closing.segment.WithStart(after))
	n := &inlineMath{value: value, end: after}
	n.Init(n)
	n.SetPos(opening.Start)
	return n
}

func mathSpace(c byte) bool { return c == ' ' || c == '\n' }

func dollarCount(line []byte) int {
	size := 0
	for size < len(line) && line[size] == '$' {
		size++
	}
	return size
}

type displayMath struct {
	ast.BaseBlock
	value      text.Lines
	end        int
	width      int
	indent     int
	closed     bool
	openingEnd int
}

var displayMathKind = ast.NewNodeKind("DisplayMath")

func (*displayMath) Kind() ast.NodeKind            { return displayMathKind }
func (n *displayMath) Dump(_ []byte) *ast.NodeDump { return ast.NewNodeDump(n, nil) }
func (*displayMath) IsRaw() bool                   { return true }

type displayMathParser struct{}

func (displayMathParser) Trigger() []byte                             { return []byte{'$'} }
func (displayMathParser) CanInterruptParagraph() bool                 { return true }
func (displayMathParser) CanAcceptIndentedLine() bool                 { return false }
func (displayMathParser) Close(ast.Node, text.Reader, parser.Context) {}

func (displayMathParser) Open(_ ast.Node, r text.Reader, ctx parser.Context) (ast.Node, parser.State) {
	line, segment := r.PeekLine()
	start := ctx.BlockOffset()
	if start < 0 || start >= len(line) {
		return nil, parser.NoChildren
	}
	width := dollarCount(line[start:])
	if width < 2 || bytes.ContainsRune(line[start+width:], '$') {
		return nil, parser.NoChildren
	}
	n := &displayMath{width: width, indent: start, end: segment.Stop - len(line) + len(bytes.TrimRight(line, "\r\n"))}
	n.openingEnd = n.end
	n.Init(n)
	return n, parser.NoChildren
}

func (displayMathParser) Continue(node ast.Node, r text.Reader, _ parser.Context) parser.State {
	n := node.(*displayMath)
	line, segment := r.PeekLine()
	content := bytes.TrimLeft(line, " ")
	indent := len(line) - len(content)
	width := dollarCount(content)
	if indent < 4 && width >= n.width && len(bytes.Trim(content[width:], " \t\r\n")) == 0 {
		n.end = segment.Start - segment.Padding + indent + width
		n.closed = true
		r.AdvanceToEOL()
		return parser.Close
	}
	segment.Start += max(0, min(indent, n.indent)-segment.Padding)
	segment.Padding = max(0, segment.Padding-n.indent)
	n.value.AppendSegment(segment)
	n.end = segment.Stop - len(line) + len(bytes.TrimRight(line, "\r\n"))
	r.AdvanceToEOL()
	return parser.Continue | parser.NoChildren
}

func (p *Document) displayValue(n *displayMath) (string, int) {
	value, end := n.value, n.end
	if n.closed {
		return strings.TrimSuffix(normalizeNewlines(value.Str(p.Bytes)), "\n"), end
	}
	// Blank lines admitted by Goldmark before an outdent belong to the list.
	// At EOF and before an explicit closing fence they remain formula content.
	segments := value.Segments()
	if _, inList := n.Parent().(*ast.ListItem); inList && len(segments) > 0 &&
		strings.TrimSpace(p.Source[segments[len(segments)-1].Stop:]) != "" {
		count := len(segments)
		for count > 0 && len(bytes.TrimSpace(segments[count-1].Bytes(p.Bytes))) == 0 {
			count--
		}
		if count < len(segments) {
			value.Truncate(count)
			end = n.openingEnd
			if count > 0 {
				last := segments[count-1]
				end = trimLineEnd(p.Source, last.Start, last.Stop)
			}
		}
	}
	return strings.TrimSuffix(normalizeNewlines(value.Str(p.Bytes)), "\n"), p.mathEnd(n, end)
}

func (p *Document) mathEnd(n *displayMath, end int) int {
	// A flow fence includes the final newline at document EOF. In a quote
	// the newline belongs to the quote unless a further quote line follows.
	if end >= len(p.Source) || (p.Source[end] != '\r' && p.Source[end] != '\n') {
		return end
	}
	next := end + 1
	if p.Source[end] == '\r' && next < len(p.Source) && p.Source[next] == '\n' {
		next++
	}
	switch n.Parent().(type) {
	case *ast.Document:
		if next == len(p.Source) {
			return next
		}
	case *ast.Blockquote:
		if strings.HasPrefix(strings.TrimLeft(p.Source[next:], " \t"), ">") {
			return next
		}
	case *ast.ListItem:
		return next
	}
	return end
}
