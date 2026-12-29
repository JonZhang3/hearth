package markdown

import (
	"slices"
	"testing"

	"github.com/yuin/goldmark/v2/ast"
)

// A reader takes the figures in a reply as they stand. Drawn as a formula, the
// words between two amounts lose their spaces and the dollar signs disappear.
func TestAmountsAreNotReadAsFormulas(t *testing.T) {
	for source, want := range map[string][]string{
		"12 desks at $80 make $3,840, not $4,160.": nil,
		"Between $80 and $90":                      nil,
		"Set $HOME and $PATH":                      nil,
		"It costs $5 when $x$ is 1":                {"x"},
		"$1 + 2$, $ y $ and $$z$$":                 {"1 + 2", "y", "z"},
	} {
		doc, err := new(Parser).ParseDocument(source)
		if err != nil {
			t.Fatal(err)
		}
		var formulas []string
		if err := ast.Walk(doc.Root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
			if value, _, _, _, ok := doc.Math(node); ok && entering {
				formulas = append(formulas, value)
			}
			return ast.WalkContinue, nil
		}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(formulas, want) {
			t.Errorf("%q has the formulas %q, want %q", source, formulas, want)
		}
	}
}
