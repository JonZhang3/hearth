package markdown

import (
	"bytes"

	"github.com/yuin/goldmark/v2/ast"
	ext "github.com/yuin/goldmark/v2/extension/ast"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
	"github.com/yuin/goldmark/v2/util"
)

var tableBoundaryKey = parser.NewContextKey()

type tableBoundary struct {
	paragraph *ast.Paragraph
	checked   int
	found     bool
}

func paragraphContainsTable(paragraph *ast.Paragraph, source []byte, ctx parser.Context) bool {
	boundary, _ := ctx.Get(tableBoundaryKey).(*tableBoundary)
	if boundary == nil {
		boundary = &tableBoundary{}
		ctx.Set(tableBoundaryKey, boundary)
	}
	if boundary.paragraph != paragraph {
		*boundary = tableBoundary{paragraph: paragraph}
	}
	if !boundary.found {
		lines := paragraph.Source()
		i, _, _ := findTableHeader(lines, boundary.checked, source)
		boundary.checked, boundary.found = len(lines), i >= 0
	}
	return boundary.found
}

func findTableHeader(lines []text.Segment, start int, source []byte) (int, []text.Segment, []ext.Alignment) {
	for i := max(start, 1); i < len(lines); i++ {
		align := tableAlignment(lines[i], source)
		if len(align) == 0 {
			continue
		}
		header := tableCells(lines[i-1], source)
		if len(header) == len(align) {
			return i, header, align
		}
	}
	return -1, nil, nil
}

// chatTableParser keeps actual row widths and distinguishes escaped pipes
// from pipes preceded by an escaped backslash. Goldmark parses each cell inline.
type chatTableParser struct{}

func (chatTableParser) Transform(paragraph *ast.Paragraph, reader text.Reader, _ parser.Context) {
	lines, source := paragraph.Source(), reader.Source()
	i, header, align := findTableHeader(lines, 1, source)
	if i < 0 {
		return
	}
	table := ext.NewTable()
	table.SetPos(lines[i-1].TrimLeftSpace(source).Start)
	heading := ext.NewTableHeader()
	heading.SetPos(table.Pos())
	appendTableCells(heading, header, align)
	table.AppendChild(heading)
	if i+1 < len(lines) {
		body := ext.NewTableBody()
		body.SetPos(lines[i+1].Start)
		for _, line := range lines[i+1:] {
			row := ext.NewTableRow()
			row.SetPos(line.Start)
			appendTableCells(row, tableCells(line, source), align)
			body.AppendChild(row)
		}
		table.AppendChild(body)
	}
	parent := paragraph.Parent()
	parent.InsertAfter(paragraph, table)
	if i == 1 {
		parent.RemoveChild(paragraph)
		return
	}
	before := lines[:i-1]
	last := len(before) - 1
	span := before[last]
	for span.Stop > span.Start && (source[span.Stop-1] == '\r' || source[span.Stop-1] == '\n') {
		span.Stop--
	}
	before[last] = span
	paragraph.SetSource(before)
}

func appendTableCells(row ast.Node, cells []text.Segment, align []ext.Alignment) {
	for i, span := range cells {
		alignment := ext.AlignNone
		if i < len(align) {
			alignment = align[i]
		}
		cell := ext.NewTableCell(alignment)
		cell.SetPos(span.Start)
		cell.AppendSource(span)
		row.AppendChild(cell)
	}
}

func tableCells(line text.Segment, source []byte) []text.Segment {
	line = line.TrimLeftSpace(source).TrimRightSpace(source)
	row := source[line.Start:line.Stop]
	start := 0
	if len(row) > 0 && row[0] == '|' {
		start++
	}
	var cells []text.Segment
	slashes := 0
	for i := start; i <= len(row); i++ {
		if i < len(row) {
			if row[i] == '\\' {
				slashes++
				continue
			}
			separator := row[i] == '|' && slashes%2 == 0
			slashes = 0
			if !separator {
				continue
			}
		}
		if i != len(row) || start != i || len(cells) == 0 {
			cells = append(cells, text.NewSegment(line.Start+start, line.Start+i).TrimLeftSpace(source).TrimRightSpace(source))
		}
		start = i + 1
	}
	return cells
}

func tableAlignment(line text.Segment, source []byte) []ext.Alignment {
	raw := line.Bytes(source)
	if width, _ := util.IndentWidth(raw, 0); width > 3 {
		return nil
	}
	if !bytes.ContainsAny(raw, "|:") {
		return nil
	}
	for _, b := range raw {
		if b != '-' && b != '|' && b != ':' && b != ' ' && b != '\t' && b != '\r' && b != '\n' {
			return nil
		}
	}
	var align []ext.Alignment
	for _, cell := range tableCells(line, source) {
		value := source[cell.Start:cell.Stop]
		left := len(value) > 0 && value[0] == ':'
		if left {
			value = value[1:]
		}
		right := len(value) > 0 && value[len(value)-1] == ':'
		if right {
			value = value[:len(value)-1]
		}
		if len(value) == 0 || len(bytes.Trim(value, "-")) != 0 {
			return nil
		}
		switch {
		case left && right:
			align = append(align, ext.AlignCenter)
		case left:
			align = append(align, ext.AlignLeft)
		case right:
			align = append(align, ext.AlignRight)
		default:
			align = append(align, ext.AlignNone)
		}
	}
	return align
}
