package main

import (
	"errors"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

func isDelimitedFile(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".tsv" || ext == ".csv"
}

func hasFilePreview(name string) bool {
	return isMarkdownFile(name) || isDelimitedFile(name) || isNotebook(name)
}

type fileTableState struct {
	source, ext    string
	started, ready bool
	rows           [][]string
	widths         []int
	err            error
	list           n.ListState
}

// Preserve physical blank rows and embedded newlines so displayed row numbers match the file.
func delimitedRows(source string, delimiter byte) ([][]string, []int, error) {
	var rows [][]string
	var row []string
	var widths []int
	var field strings.Builder
	var quoted, started bool
	var cells int
	finishField := func() {
		row = append(row, field.String())
		field.Reset()
		cells++
	}
	finishRow := func() {
		finishField()
		for len(widths) < len(row) {
			widths = append(widths, 0)
		}
		if len(rows) < 201 {
			for i, v := range row {
				widths[i] = max(widths[i], utf8.RuneCountInString(v))
			}
		}
		rows = append(rows, row)
		row = nil
		started = false
	}
	for i := 0; i < len(source); i++ {
		b := source[i]
		// The grid must fit in memory even when a small source contains millions of separators.
		if cells >= 2_000_000 || len(row) >= 4096 {
			return nil, nil, errors.New("table exceeds preview limit")
		}
		if quoted {
			if b != '"' {
				field.WriteByte(b)
				continue
			}
			if i+1 < len(source) && source[i+1] == '"' {
				i++
				field.WriteByte('"')
				continue
			}
			quoted = false
			continue
		}
		switch {
		case b == delimiter:
			finishField()
			started = true
		case b == '\r' || b == '\n':
			if b == '\r' && i+1 < len(source) && source[i+1] == '\n' {
				i++
			}
			finishRow()
		case b == '"' && field.Len() == 0:
			quoted, started = true, true
		default:
			field.WriteByte(b)
			started = true
		}
	}
	if started {
		finishRow()
	}
	return rows, widths, nil
}

// Parse off the window thread. Only visible rows are mounted by the native table.
func (d *desktop) fileTablePreview(ctx *n.Context, tab *c.FileTab, v *fileView) {
	t := &v.table
	source, ext := v.content, strings.ToLower(path.Ext(tab.RelativePath))
	if !t.started || t.source != source || t.ext != ext {
		t.started, t.ready, t.source, t.ext = true, false, source, ext
		id := tab.ID
		go func() {
			input := strings.TrimPrefix(source, "\uFEFF")
			delimiter := byte(',')
			for line := range strings.Lines(input) {
				if strings.TrimSpace(line) == "" {
					continue
				}
				if ext == ".tsv" || strings.Count(line, "\t") > strings.Count(line, ",") {
					delimiter = '\t'
				}
				break
			}
			rows, widths, failure := delimitedRows(input, delimiter)
			mygo.RunOnMain(func() {
				if d.explorer.files[id] != v || t.source != source || t.ext != ext {
					return
				}
				t.ready, t.rows, t.widths, t.err = true, rows, widths, failure
				d.window.Invalidate()
			})
		}()
	}
	if !t.ready {
		d.theme.Skeleton(ctx).FillWidth().Height(28)
		return
	}
	if t.err != nil {
		n.Text(ctx, d.tr.EditorPreviewTooLarge())
		return
	}
	columns := []n.TableColumn{{ID: "row", Title: "#", Width: 48, Fixed: true, RowHeader: true}}
	for i, width := range t.widths {
		title := ""
		if i < len(t.rows[0]) {
			title = t.rows[0][i]
		}
		columns = append(columns, n.TableColumn{ID: strconv.Itoa(i), Title: title, Width: min(320, max(80, float32(width)*d.theme.UIFontSize*.55+24))})
	}
	n.Table(ctx.Key(tab.ID), &t.list, columns, max(0, len(t.rows)-1), func(row, col int) {
		value := ""
		if col == 0 {
			value = strconv.Itoa(row + 1)
		} else if col <= len(t.rows[row+1]) {
			value = t.rows[row+1][col-1]
		}
		n.Text(ctx, value).Font(d.theme.UIMonospaceFont).FontSize(d.theme.UIFontSize).NoWrap().Ellipsis("…").FillWidth()
	}).Fill().MinWidth(0).MinHeight(0)
}
