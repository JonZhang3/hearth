package ui

import (
	n "github.com/egoist/mygo/ui"
	md "github.com/egoist/mygo/ui/markdown"
)

const (
	codeBlockInset  = 12
	codeBlockTop    = 4
	codeBlockBottom = 8
)

// CodeBlock builds the shared surface for read-only code.
func CodeBlock(ctx *n.Context, background n.Color, radius float32) n.Element {
	return n.Column(ctx).FillWidth().MinWidth(0).Radius(radius).Background(background).Clip()
}

// CodeBlockHeader lays out the optional language label and actions.
func CodeBlockHeader(ctx *n.Context) n.Element {
	return n.Row(ctx).FillWidth().Height(36).Padding(0, codeBlockInset).Gap(8).AlignItems(n.Center)
}

// CodeBlockBody applies the shared insets to a caller's code or scroller.
func CodeBlockBody(body n.Element) n.Element {
	return body.FillWidth().Padding(codeBlockTop, codeBlockInset, codeBlockBottom, codeBlockInset)
}

// UseMarkdownCodeBlocks applies the shared surface to MyGo Markdown while
// retaining the toolkit's syntax highlighting, selection, and scrolling.
func UseMarkdownCodeBlocks(opts *md.Options, background n.Color, radius float32) {
	// MyGo uses one value for its side and bottom insets. Add the remaining
	// horizontal inset outside its body and let it size the top in ems.
	opts.Theme.CodeBlockPadding = codeBlockBottom / opts.Theme.FontSize
	opts.CodeBlock = func(ctx *n.Context, block *md.CodeBlockView) {
		CodeBlock(ctx, background, radius).PaddingX(codeBlockInset - codeBlockBottom).Children(func() {
			block.Body(ctx)
		})
	}
}
