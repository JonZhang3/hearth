package markdown

import (
	"strings"
	"testing"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	ext "github.com/yuin/goldmark/v2/extension/ast"
)

func TestProviderMarkdownRetainsCodeAndHTMLAsDisplayData(t *testing.T) {
	var parser Parser
	doc, err := parser.ParseDocument("```js\nglobalThis.flag = true\n```\n\n<script>throw new Error('executed')</script>")
	if err != nil {
		t.Fatal(err)
	}
	code, ok := doc.Root.FirstChild().(*ast.CodeBlock)
	if !ok {
		t.Fatal("provider code lost its block")
	}
	value, language := doc.Code(code)
	if value != "globalThis.flag = true" || language != "js" {
		t.Fatalf("copyable code changed: %q %q", value, language)
	}
	if got := doc.RawHTML(code.NextSibling()); got != "<script>throw new Error('executed')</script>" {
		t.Fatalf("raw HTML changed: %q", got)
	}
}

func TestStreamingMarkdownPreservesContentAndBlockIdentity(t *testing.T) {
	const prefix = "中文😀\n\n| Name | Amount |\n| :--- | ---: |\n| a\\|b | 2 | extra |\n| short |\n\n~~~go\n"
	var parser Parser
	first, err := parser.ParseDocument(prefix)
	if err != nil {
		t.Fatal(err)
	}
	next, err := parser.ParseDocument(prefix + "fmt.Println(1)\n~~~\n\n- [x]")
	if err != nil {
		t.Fatal(err)
	}
	if first.Root.ChildCount() != 3 || next.Root.ChildCount() != 4 {
		t.Fatal("streaming changed completed block boundaries")
	}
	table := next.Root.FirstChild().NextSibling().(*ext.Table)
	body := table.LastChild().(*ext.TableBody)
	row := body.FirstChild()
	firstCell := row.FirstChild().FirstChild().(*ast.Text)
	extra := row.LastChild().FirstChild().(*ast.Text)
	if table.FirstChild().LastChild().(*ext.TableCell).Alignment != ext.AlignRight || body.ChildCount() != 2 ||
		row.ChildCount() != 3 || body.LastChild().ChildCount() != 1 || firstCell.Value.Value(next.Bytes) != "a|b" ||
		extra.Value.Value(next.Bytes) != "extra" {
		t.Fatal("table lost user content or alignment")
	}
	code := table.NextSibling().(*ast.CodeBlock)
	value, language := next.Code(code)
	if code.Pos() != first.Root.LastChild().Pos() || language != "go" || value != "fmt.Println(1)" {
		t.Fatal("streaming changed the code block key or copyable content")
	}
	item := next.Root.LastChild().FirstChild()
	if _, checked := extension.TaskStatusOf(item); checked {
		t.Fatal("an incomplete task became checked prematurely")
	}
	complete, err := parser.ParseDocument(prefix + "fmt.Println(1)\n~~~\n\n- [x] done")
	if err != nil {
		t.Fatal(err)
	}
	if status, checked := extension.TaskStatusOf(complete.Root.LastChild().FirstChild()); !checked || status != extension.TaskStatusCompleted {
		t.Fatal("the completed task did not become a checked item")
	}
}

func TestMarkdownProvidesFormulaAndImageSourceRanges(t *testing.T) {
	const source = "a $x\ny$ ![**plot**](<a b>)\r\nnext\n\n<div>literal &amp;</div>\n\n> $$\n> z\n> $$$"
	var parser Parser
	doc, err := parser.ParseDocument(source)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Root.ChildCount() != 3 {
		t.Fatal("unexpected message blocks")
	}
	para := doc.Root.FirstChild()
	formula := para.FirstChild().NextSibling()
	value, raw, display, complete, ok := doc.Math(formula)
	if !ok || display || !complete || value != "x\ny" || raw != "$x\ny$" {
		t.Fatalf("inline math source changed: %q %q", value, raw)
	}
	image := formula.NextSibling().NextSibling().(*ast.Image)
	start, end, found := doc.ImageRange(image)
	if !found || source[start:end] != "![**plot**](<a b>)" || image.Destination.Value(doc.Bytes) != "a b" {
		t.Fatal("image lost its original source or target")
	}
	after := image.NextSibling().(*ast.Text)
	if !after.SoftLineBreak() || after.NextSibling().(*ast.Text).Value.Value(doc.Bytes) != "next" {
		t.Fatal("newline lost its projection")
	}
	if doc.RawHTML(para.NextSibling()) != "<div>literal &amp;</div>" {
		t.Fatal("HTML lost its literal fallback")
	}
	_, raw, display, complete, ok = doc.Math(doc.Root.LastChild().FirstChild())
	if !ok || !display || !complete || raw != "$$\n> z\n> $$$" {
		t.Fatal("quoted formula lost the original source")
	}
}

func TestMultilineInlineHTMLKeepsLiteralSource(t *testing.T) {
	const tag = "<span\nclass=\"x\">"
	var p Parser
	doc, err := p.ParseDocument("Before " + tag + " after</span>")
	if err != nil {
		t.Fatal(err)
	}
	node := doc.Root.FirstChild().FirstChild().NextSibling()
	if got := doc.RawHTML(node); got != tag {
		t.Fatalf("inline HTML lost source: got %q, want %q", got, tag)
	}
}

func TestTableDoesNotConsumeIndentedCode(t *testing.T) {
	var p Parser
	ordinary, err := p.ParseDocument("prose\n    indented prose")
	if err != nil || ordinary.Root.ChildCount() != 1 {
		t.Fatalf("ordinary paragraphs must still keep indented continuations: %v", err)
	}
	for _, tc := range []struct{ markdown, code string }{
		{"| A | B |\n| - | - |\n| one | two |\n    println()\n\n    next()\nafter", "println()\n\nnext()"},
		{"| A | B |\n| - | - |\n\tprintln()", "println()"},
		{"> | A | B |\n> | - | - |\n>     println()", "println()"},
	} {
		doc, err := p.ParseDocument(tc.markdown)
		if err != nil {
			t.Fatal(err)
		}
		table := doc.Root.FirstChild()
		if block, ok := table.(*ast.Blockquote); ok {
			table = block.FirstChild()
		}
		if _, ok := table.(*ext.Table); !ok {
			t.Fatalf("missing table for %q", tc.markdown)
		}
		code, ok := table.NextSibling().(*ast.CodeBlock)
		if !ok {
			t.Errorf("indented code is missing after the table for %q", tc.markdown)
			continue
		}
		if value, _ := doc.Code(code); value != tc.code {
			t.Errorf("copied code %q, want %q", value, tc.code)
		}
		if strings.HasSuffix(tc.markdown, "\nafter") {
			if tail, ok := code.NextSibling().(*ast.Paragraph); !ok || tail.FirstChild().(*ast.Text).Value.Value(doc.Bytes) != "after" {
				t.Error("prose after indented code was lost")
			}
		}
	}
}
