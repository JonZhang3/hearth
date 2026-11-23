package main

import (
	"github.com/google/uuid"
	"strconv"
	"strings"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	n "github.com/egoist/mygo/ui"
	"github.com/yuin/goldmark/v2/ast"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Keep Markdown nodes in their original document so file references, source offsets
// and code blocks retain their normal behavior inside HTML disclosures.
type chatHTMLFragment struct {
	roots    []*html.Node
	original map[*html.Node]ast.Node
}

func (part *chatMarkdownPart) prepareHTML() {
	if !strings.Contains(part.doc.Source, "<") {
		return
	}
	prefix := "hearth-md:"
	for strings.Contains(part.doc.Source, prefix) {
		prefix = "hearth-" + uuid.NewString() + ":"
	}
	_ = ast.Walk(part.doc.Root, func(parent ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		hasHTML := false
		for child := range parent.Children() {
			switch child.(type) {
			case *ast.RawHTML, *ast.HTMLBlock:
				hasHTML = true
			}
		}
		if !hasHTML {
			return ast.WalkContinue, nil
		}
		var source strings.Builder
		var nodes []ast.Node
		for child := range parent.Children() {
			switch child.(type) {
			case *ast.RawHTML, *ast.HTMLBlock:
				source.WriteString(part.doc.RawHTML(child))
			default:
				source.WriteString("<!--" + prefix + strconv.Itoa(len(nodes)) + "-->")
				nodes = append(nodes, child)
			}
		}
		roots, err := html.ParseFragment(strings.NewReader(source.String()), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
		if err != nil {
			return ast.WalkContinue, nil
		}
		f := &chatHTMLFragment{roots: roots, original: map[*html.Node]ast.Node{}}
		for _, root := range roots {
			for item := range root.Descendants() {
				f.bind(item, prefix, nodes)
			}
			f.bind(root, prefix, nodes)
		}
		if part.html == nil {
			part.html = make(map[ast.Node]*chatHTMLFragment)
		}
		part.html[parent] = f
		return ast.WalkContinue, nil
	})
}

func (f *chatHTMLFragment) bind(item *html.Node, prefix string, nodes []ast.Node) {
	if item.Type != html.CommentNode || !strings.HasPrefix(item.Data, prefix) {
		return
	}
	i, err := strconv.Atoi(strings.TrimPrefix(item.Data, prefix))
	if err == nil && i >= 0 && i < len(nodes) {
		f.original[item] = nodes[i]
	}
}

func chatHTMLValue(item *html.Node, name string) string {
	for _, a := range item.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

func chatHTMLIgnored(tag string) bool {
	switch tag {
	case "script", "style", "iframe", "object", "embed", "template", "svg", "math", "head":
		return true
	}
	return false
}

func (d *desktop) chatHTML(ctx *n.Context, state *chatMarkdownState, part chatMarkdownPart, f *chatHTMLFragment, inline bool) {
	var draw func(*html.Node, bool)
	children := func(item *html.Node, in bool) {
		for child := item.FirstChild; child != nil; child = child.NextSibling {
			draw(child, in)
		}
	}
	var plain func(*html.Node) string
	plain = func(item *html.Node) string {
		if node := f.original[item]; node != nil {
			return markdownPlain(part, node)
		}
		if item.Type == html.TextNode {
			return item.Data
		}
		if chatHTMLIgnored(item.Data) {
			return ""
		}
		var out strings.Builder
		for child := item.FirstChild; child != nil; child = child.NextSibling {
			out.WriteString(plain(child))
		}
		return out.String()
	}
	draw = func(item *html.Node, in bool) {
		if original := f.original[item]; original != nil {
			if _, block := original.(ast.BlockNode); block {
				d.markdownBlock(ctx, state, part, original, false, false)
			} else {
				d.markdownInlineRange(ctx, state, part, original, original.NextSibling(), false)
			}
			return
		}
		if item.Type == html.TextNode {
			if in || strings.TrimSpace(item.Data) != "" {
				n.Text(ctx, item.Data)
			}
			return
		}
		if item.Type != html.ElementNode || chatHTMLIgnored(item.Data) {
			return
		}
		switch item.Data {
		case "details":
			var summary *html.Node
			for c := item.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode && c.Data == "summary" {
					summary = c
					break
				}
			}
			label := d.tr.ChatShowFullMessage()
			if summary != nil && strings.TrimSpace(plain(summary)) != "" {
				label = strings.TrimSpace(plain(summary))
			}
			root := n.Column(ctx).FillWidth().MinWidth(0).Border(1, d.theme.Tokens.Color("edge")).Radius(u.RadiusMD).Padding(4, 12)
			open := n.Local(root, "expanded", func() bool {
				for _, attr := range item.Attr {
					if attr.Key == "open" {
						return true
					}
				}
				return false
			})
			root.Children(func() {
				trigger := d.theme.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Children: func() { d.chatToolChevron(ctx, *open); n.Text(ctx, label).FontWeight(500) }}).Justify(n.Start).Gap(6).Expanded(*open)
				if trigger.Clicked() {
					*open = !*open
					ctx.Invalidate()
				}
				if *open {
					for child := item.FirstChild; child != nil; child = child.NextSibling {
						if child != summary {
							draw(child, false)
						}
					}
				}
			})
		case "a":
			d.markdownLink(ctx, state, chatHTMLValue(item, "href"), plain(item), true)
		case "img":
			d.chatMarkdownImageURL(ctx, state, chatHTMLValue(item, "src"), chatHTMLValue(item, "alt"), !in)
		case "br":
			n.Text(ctx, "\n")
		case "p", "pre", "h1", "h2", "h3", "h4", "h5", "h6":
			e := n.Text(ctx, "").FillWidth()
			if item.Data == "pre" {
				e.Font(d.theme.CodeFont).FontSize(d.theme.CodeFontSize)
			} else if item.Data != "p" {
				e.FontWeight(600).Role(n.RoleHeading)
			}
			e.Children(func() { children(item, true) })
		case "strong", "b", "em", "i", "del", "s", "code", "kbd":
			e := n.Text(ctx, "")
			switch item.Data {
			case "strong", "b":
				e.FontWeight(600)
			case "em", "i":
				e.Italic()
			case "del", "s":
				e.Strikethrough()
			default:
				e.Font(d.theme.CodeFont)
			}
			e.Children(func() { children(item, true) })
		default:
			children(item, in)
		}
	}
	for _, root := range f.roots {
		draw(root, inline)
	}
}
