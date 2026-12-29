package main

import (
	"slices"
	"strings"
	"unicode/utf8"

	md "github.com/JonZhang3/hearth/apps/desktop/internal/markdown"
	rt "github.com/egoist/mygo/ui/richtext"
)

type composerDollarRun struct {
	at, width int
	escaped   bool
}

// protectComposerMath works on an immutable export copy. The user's editable
// text stays ordinary text, and TeX is kept out of the rich-text escaping pass.
func protectComposerMath(text rt.Text, marker string) (rt.Text, []string) {
	type formula struct {
		start, end int
		value      string
		attributes rt.Attributes
	}
	var formulas []formula
	for offset, run := range text.Runs(0, text.Len()) {
		if !strings.Contains(run.Text, "$") || run.Attributes.Code || run.Attributes.Link != "" ||
			run.Attributes.Attachment != nil || text.ParagraphStyleAt(offset).CodeBlock {
			continue
		}
		var dollars []composerDollarRun
		last := make(map[int]int)
		for cursor := 0; cursor < len(run.Text); {
			i := strings.IndexByte(run.Text[cursor:], '$')
			if i == -1 {
				break
			}
			start := cursor + i
			cursor = start + 1
			for cursor < len(run.Text) && run.Text[cursor] == '$' {
				cursor++
			}
			slashes := 0
			for i := start - 1; i >= 0 && run.Text[i] == '\\'; i-- {
				slashes++
			}
			dollars = append(dollars, composerDollarRun{start, cursor - start, slashes%2 != 0})
		}
		if len(dollars) < 2 {
			continue
		}
		next := make([]int, len(dollars))
		for i, run := range slices.Backward(dollars) {
			next[i] = last[run.width] - 1
			last[run.width] = i + 1
		}
		previous := 0
		position := offset
		for i := 0; i < len(dollars); i++ {
			open := dollars[i]
			if next[i] < 0 || open.escaped {
				continue
			}
			close := dollars[next[i]]
			stop := close.at + close.width
			if open.width == 1 && !md.SingleDollarsAreMath(strings.ReplaceAll(run.Text[open.at+1:close.at], composerLineBreak, "\n"), run.Text[stop:]) {
				continue
			}
			// An escaped opening dollar cannot start a formula, but a dollar
			// in TeX content ends it according to the message grammar.
			position += utf8.RuneCountInString(run.Text[previous:open.at])
			width := utf8.RuneCountInString(run.Text[open.at:stop])
			raw := strings.ReplaceAll(run.Text[open.at:stop], composerLineBreak, "\n")
			formulas = append(formulas, formula{position, position + width, raw, run.Attributes})
			position += width
			previous = stop
			i = next[i]
		}
	}
	sources := make([]string, len(formulas))
	for i, formula := range slices.Backward(formulas) {
		sources[i] = formula.value
		text = text.ReplaceString(formula.start, formula.end, marker, formula.attributes)
	}
	return text, sources
}
