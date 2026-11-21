package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"math"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	ext "github.com/yuin/goldmark/v2/extension/ast"
)

type chatMarkdownState struct {
	compact, streaming       bool
	scroll                   map[int]*n.ScrollState
	wanted, parsed           string
	content                  *chatMarkdownContent
	busy                     bool
	failure                  error
	workspace, workspacePath string
	document, parsedDocument json.RawMessage
	references               []chatMarkdownReference
	copyFormulas             map[rune]string
	reservedFormulaMarkers   map[rune]struct{}
	nextFormula              rune
	disposed                 bool
	media                    *chatMarkdownMedia
	mediaFrame               uint64
	width                    float32
	lastSeen                 time.Time
	row                      int
	mediaKeys                map[chatMarkdownMediaKey]struct{}
	copied                   map[int]time.Time
	wrap                     map[int]bool
}

func (d *desktop) chatMarkdown(ctx *n.Context, view *chatView, message c.ChatMessage) {
	cacheID := message.ID
	frame := ctx.Now()
	// History can replace a message while its old presentation is offscreen.
	if cached, ok := view.markdownNearby[cacheID]; ok && (cached.content.source != message.Content || !bytes.Equal(cached.document, message.Document)) {
		delete(view.markdownNearby, cacheID)
	}
	state := view.chatMarkdownState(cacheID, frame)
	if view.markdownMedia == nil {
		view.markdownMedia = &chatMarkdownMedia{}
	}
	state.media = view.markdownMedia

	state.compact = message.Role == "user"
	state.streaming = message.Status == "streaming"
	state.workspace = view.snapshot.Thread.WorkspaceID
	state.workspacePath = d.chatWorkspacePath(state.workspace)
	state.wanted = message.Content
	state.document = message.Document
	if (state.parsed != state.wanted || !bytes.Equal(state.parsedDocument, state.document)) && !state.busy {
		d.parseChatMarkdown(state)
	}
	surface := n.Column(ctx).FillWidth().Gap(14).Selectable().OnUnmount(func() { view.unmountChatMarkdown(cacheID, state, frame) })
	state.width = surface.LayoutBounds().W
	isReview := message.Role == "assistant" && strings.Contains(message.Content, reviewPrefix) && (view.snapshot.Thread.ProviderInstanceID != nil && *view.snapshot.Thread.ProviderInstanceID == "codex" || d.notificationProviderKind(view.snapshot.Thread) == "codex")
	surface.CopyData(state.copyMarkdownSelection).Children(func() {
		state.resetFormulaCopy()
		state.mediaFrame++
		if state.content == nil || state.failure != nil {
			if isReview && state.failure == nil {
				return
			}
			n.Text(ctx, message.Content).FillWidth().FontSize(d.theme.UIFontSize).LineHeight(24 / d.theme.UIFontSize)
		} else {
			for _, part := range state.content.parts {
				if fragment := part.html[part.doc.Root]; fragment != nil {
					d.chatHTML(ctx, state, part, fragment, false)
					continue
				}
				for node := part.first; node != nil && node != part.stop; node = node.NextSibling() {
					if isReview {
						if comments, ok := part.reviews[node]; ok {
							if len(comments) > 0 {
								d.chatReviewGroup(ctx.Key(part.offset+node.Pos()), state, comments)
							}
							continue
						}
						if state.streaming && node == part.unfinishedReview {
							continue
						}
					}
					d.markdownBlock(ctx, state, part, node, false, false)
				}
			}
		}
		if len(state.mediaKeys) != 0 {
			state.media.dropInterest(state, false)
		}
	})
}

// MyGo merges inline children into one selectable paragraph. Give each
// rendered formula one identifiable rune so a selection can recover its exact TeX.
// A BMP rune keeps each object in one UTF-16 code unit on native text backends.
const firstFormulaMarker, lastFormulaMarker = '\ue000', '\uf8ff'

func (s *chatMarkdownState) resetFormulaCopy() {
	clear(s.copyFormulas)
	s.nextFormula = 0
}

func (s *chatMarkdownState) formulaMarker(raw string) string {
	if s.nextFormula == 0 {
		s.nextFormula = firstFormulaMarker
		if s.copyFormulas == nil {
			s.copyFormulas = make(map[rune]string)
		}
	}
	for s.nextFormula <= lastFormulaMarker {
		marker := s.nextFormula
		s.nextFormula++
		if _, reserved := s.reservedFormulaMarkers[marker]; !reserved {
			s.copyFormulas[marker] = raw
			return string(marker)
		}
	}
	return ""
}

func reservedFormulaMarkers(source string) map[rune]struct{} {
	if !strings.Contains(source, "$") {
		return nil
	}
	if strings.Contains(source, "&#") {
		source = html.UnescapeString(source)
	}
	if strings.IndexByte(source, 0xee) < 0 && strings.IndexByte(source, 0xef) < 0 {
		return nil
	}
	var reserved map[rune]struct{}
	for _, char := range source {
		if char >= firstFormulaMarker && char <= lastFormulaMarker {
			if reserved == nil {
				reserved = make(map[rune]struct{})
			}
			reserved[char] = struct{}{}
		}
	}
	return reserved
}

func (s *chatMarkdownState) copyMarkdownSelection(parts []n.SelectedText) transfer.Data {
	var selected strings.Builder
	for i, part := range parts {
		if i > 0 {
			selected.WriteByte('\n')
		}
		runes := []rune(part.Text)
		start := min(max(part.Start, 0), len(runes))
		end := min(max(part.End, start), len(runes))
		for _, char := range runes[start:end] {
			if char >= firstFormulaMarker && char <= lastFormulaMarker {
				if raw := s.copyFormulas[char]; raw != "" {
					selected.WriteString(raw)
					continue
				}
			}
			if char != '\uFFFC' && char != '\u2060' {
				selected.WriteRune(char)
			}
		}
	}
	return transfer.TextData(selected.String())
}

func (d *desktop) parseChatMarkdown(state *chatMarkdownState) {
	state.busy = true
	text, metadata, previous, streaming := state.wanted, state.document, state.content, state.streaming
	go func() {
		content, err := parseChatMarkdownContent(&d.chat.parser, text, previous, streaming)
		references := markdownReferences(text, metadata)
		reserved := reservedFormulaMarkers(text)
		mygo.RunOnMain(func() {
			state.busy = false
			if state.disposed {
				return
			}
			if state.wanted != text || !bytes.Equal(state.document, metadata) {
				d.parseChatMarkdown(state)
				return
			}
			state.parsed, state.parsedDocument = text, metadata
			state.content, state.failure, state.references = content, err, references
			state.reservedFormulaMarkers = reserved
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

func (d *desktop) markdownBlock(ctx *n.Context, state *chatMarkdownState, part chatMarkdownPart, node ast.Node, openQuote, closeQuote bool) {
	t := d.theme
	key := part.offset + part.doc.Offset(node.Pos())
	if formula, raw, display, complete, ok := part.doc.Math(node); ok {
		d.chatMarkdownFormula(ctx.Key(key), state, formula, raw, display, complete)
		return
	}
	switch v := node.(type) {
	case *ast.Paragraph, *ast.Heading:
		if paragraph, ok := node.(*ast.Paragraph); ok && paragraph.ChildCount() == 1 {
			if image, ok := paragraph.FirstChild().(*ast.Image); ok {
				d.chatMarkdownImage(ctx.Key(key), state, part, image, true)
				return
			}
		}
		text := n.Text(ctx.Key(key), "").FillWidth().FontSize(t.UIFontSize).LineHeight(24 / t.UIFontSize)
		if heading, ok := node.(*ast.Heading); ok {
			scale, lineHeight, weight := float32(1), float32(1.4285714), 600
			switch heading.Level {
			case 1:
				scale, lineHeight, weight = 30.0/14, 1.2, 800
			case 2:
				scale, lineHeight, weight = 20.0/14, 1.4, 700
			case 3:
				scale, lineHeight = 18.0/14, 1.5555556
			}
			text.FontSize(t.UIFontSize * scale).LineHeight(lineHeight).FontWeight(weight).Role(n.RoleHeading).Level(heading.Level)
		}
		text.Children(func() {
			if openQuote {
				n.Text(ctx, "“")
			}
			if para, ok := node.(*ast.Paragraph); ok && part.doc.TaskLeadingBreak(para) {
				n.Text(ctx, "\n")
			}
			d.markdownInline(ctx, state, part, node)
			if closeQuote {
				n.Text(ctx, "”")
			}
		})
	case *ast.CodeBlock:
		d.markdownCode(ctx, state, part, v)
	case *ast.List:
		d.markdownList(ctx.Key(key), state, part, v)
	case *ast.Blockquote:
		n.Row(ctx.Key(key)).FillWidth().Gap(12).Children(func() {
			n.Box(ctx).Width(3).AlignSelf(n.Stretch).Background(t.Tokens.Color("edge"))
			n.Column(ctx).Grow(1).MinWidth(0).Gap(8).Italic().FontWeight(500).Children(func() {
				var first, last ast.Node
				for child := range v.Children() {
					if _, ok := child.(*ast.Paragraph); ok {
						if first == nil {
							first = child
						}
						last = child
					}
				}
				for child := range v.Children() {
					d.markdownBlock(ctx, state, part, child, child == first, child == last)
				}
			})
		})
	case *ast.ThematicBreak:
		n.Box(ctx.Key(key)).FillWidth().Height(1).Background(t.Tokens.Color("edge"))
	case *ext.Table:
		d.markdownTable(ctx.Key(key), state, part, v)
	case *ast.HTMLBlock:
		n.Text(ctx.Key(key), part.doc.RawHTML(v)).FillWidth().FontSize(t.UIFontSize)
	case *ast.LinkReferenceDefinition:
		// The Goldmark nodes already carry their resolved destinations.
	default:
		for child := range v.Children() {
			d.markdownBlock(ctx, state, part, child, false, false)
		}
	}
}

func (d *desktop) markdownList(ctx *n.Context, state *chatMarkdownState, part chatMarkdownPart, listNode *ast.List) {
	t := d.theme
	// The prose-sm list and item indents together put body text two ems in.
	unit := t.UIFontSize / 14
	markerWidth, gap := 18*unit, 10*unit
	if listNode.IsOrdered() {
		last := fmt.Sprintf("%d.", listNode.Start+listNode.ChildCount()-1)
		width, _ := ctx.MeasureText(0, n.Span{Text: last, Font: t.UIFont, Size: t.UIFontSize})
		markerWidth = max(markerWidth, float32(math.Ceil(float64(width))))
	}
	itemGap := 4 * unit
	if !listNode.IsTight {
		itemGap = 8 * unit
	}
	list := n.Column(ctx).FillWidth().Gap(itemGap).Role(n.RoleList)
	list.Children(func() {
		index := 0
		for item := range listNode.Children() {
			n.Row(ctx).FillWidth().AlignItems(n.Start).Gap(gap).Role(n.RoleListItem).Children(func() {
				marker := "•"
				if listNode.IsOrdered() {
					marker = fmt.Sprintf("%d.", listNode.Start+index)
				}
				if task, ok := extension.TaskStatusOf(item); ok {
					marker = "☐"
					if task == extension.TaskStatusCompleted {
						marker = "☑"
					}
				}
				n.Text(ctx, marker).Width(markerWidth).TextAlign(n.End).FontSize(t.UIFontSize).LineHeight(24 / t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
				n.Column(ctx).Grow(1).MinWidth(0).Gap(8 * unit).Children(func() {
					for child := range item.Children() {
						d.markdownBlock(ctx, state, part, child, false, false)
					}
				})
			})
			index++
		}
	})
}

func (d *desktop) markdownInline(ctx *n.Context, state *chatMarkdownState, part chatMarkdownPart, parent ast.Node) {
	d.markdownInlineChildren(ctx, state, part, parent, false)
}

func (d *desktop) markdownInlineChildren(ctx *n.Context, state *chatMarkdownState, part chatMarkdownPart, parent ast.Node, linked bool) {
	if fragment := part.html[parent]; fragment != nil {
		d.chatHTML(ctx, state, part, fragment, true)
		return
	}
	d.markdownInlineRange(ctx, state, part, parent.FirstChild(), nil, linked)
}

func (d *desktop) markdownInlineRange(ctx *n.Context, state *chatMarkdownState, part chatMarkdownPart, first, stop ast.Node, linked bool) {
	t := d.theme
	for node := first; node != nil && node != stop; node = node.NextSibling() {
		if formula, raw, display, complete, ok := part.doc.Math(node); ok {
			d.chatMarkdownFormula(ctx.Key(part.offset+part.doc.Offset(node.Pos())), state, formula, raw, display, complete)
			continue
		}
		switch v := node.(type) {
		case *ast.Text:
			first, last := v, v
			if !first.Value.IsOwned() {
				for !last.SoftLineBreak() && !last.HardLineBreak() {
					adjacent, ok := node.NextSibling().(*ast.Text)
					if !ok || adjacent == stop || adjacent.Value.IsOwned() || last.Value.Index().Stop != adjacent.Value.Index().Start {
						break
					}
					node, last = adjacent, adjacent
				}
			}
			if first != last {
				joined := *first
				joined.Value = joined.Value.WithStop(last.Value.Index().Stop)
				first = &joined
			}
			if linked {
				n.Text(ctx, strings.ReplaceAll(first.Value.Value(part.doc.Bytes), "\x00", "\ufffd"))
			} else {
				d.markdownText(ctx, state, part, first)
			}
			if last.SoftLineBreak() || last.HardLineBreak() {
				n.Text(ctx, "\n")
			}

		case *ast.Link:
			plain := true
			for child := range v.Children() {
				if _, ok := child.(*ast.Text); !ok {
					plain = false
					break
				}
			}
			if !plain && markdownLinkContainsImage(v) {
				d.markdownMediaLink(ctx, state, part, v)
				continue
			}
			d.markdownLink(ctx, state, v.Destination.Value(part.doc.Bytes), markdownPlain(part, v), plain)
		case *ast.AutoLink:
			if linked {
				n.Text(ctx, v.Label.Value(part.doc.Bytes))
			} else {
				d.markdownLink(ctx, state, v.Destination.Value(part.doc.Bytes), v.Label.Value(part.doc.Bytes), true)
			}
		case *ast.Image:
			d.chatMarkdownImage(ctx.Key(part.offset+part.doc.Offset(v.Pos())), state, part, v, false)
		case *ast.CodeSpan:
			value := part.doc.CodeSpan(v)
			if !linked && chatInlineLooksLikePath(value, state.workspacePath) {
				if target, ok := resolveChatPath(value, state.workspacePath, true); ok {
					d.chatInlineFile(ctx, state.workspace, value, target, true, strings.HasSuffix(value, "/"))
					continue
				}
			}
			e := n.Text(ctx, "")
			if !linked && chatDirectoryCandidate.MatchString(value) {
				if target, ok := resolveChatPath(value, state.workspacePath, true); ok && d.chatPathKind(ctx, e, state.workspace, target) == "directory" {
					d.chatInlineFileLabel(ctx, e, state.workspace, value, target, true, true, "directory")
					continue
				}
			}
			e.Children(func() {
				n.RichText(ctx, n.Span{
					Text: value, Font: t.UIMonospaceFont, Size: t.UIFontSize, Weight: 500,
					Background: t.Tokens.Color("muted"), Radius: t.UIFontSize * .375,
					PaddingX: t.UIFontSize * .375, PaddingY: t.UIFontSize * .125,
				})
			})
		case *ast.RawHTML:
			n.Text(ctx, part.doc.RawHTML(v))
		default:
			if !node.HasChildren() {
				continue
			}
			span := n.Text(ctx, "")
			switch node.(type) {
			case *ast.Strong:
				span.FontWeight(600)
			case *ast.Emphasis:
				span.Italic()
			case *ext.Strikethrough:
				span.Strikethrough()
			}
			span.Children(func() { d.markdownInlineChildren(ctx, state, part, node, linked) })
		}
	}
}

func (d *desktop) markdownLink(ctx *n.Context, state *chatMarkdownState, href, label string, plain bool) {
	if label == "" {
		label = href
	}
	if d.chatWebsiteLink(ctx, state.workspace, href, label, state.streaming, plain) {
		return
	}
	if target, ok := resolveChatPath(href, state.workspacePath, true); ok {
		d.chatInlineFile(ctx, state.workspace, label, target, false, strings.HasSuffix(href, "/"))
	} else {
		n.Text(ctx, label)
	}
}

func markdownPlain(part chatMarkdownPart, node ast.Node) string {
	var b strings.Builder
	var visit func(ast.Node)
	visit = func(node ast.Node) {
		if formula, _, _, _, ok := part.doc.Math(node); ok {
			b.WriteString(formula)
			return
		}
		switch v := node.(type) {
		case *ast.Text:
			b.WriteString(v.Value.Value(part.doc.Bytes))
			if v.SoftLineBreak() || v.HardLineBreak() {
				b.WriteByte('\n')
			}
		case *ast.CodeSpan:
			b.WriteString(part.doc.CodeSpan(v))
		case *ast.AutoLink:
			b.WriteString(v.Label.Value(part.doc.Bytes))
		default:
			for child := range node.Children() {
				visit(child)
			}
		}
	}
	visit(node)
	return b.String()
}

func (d *desktop) markdownTable(ctx *n.Context, state *chatMarkdownState, part chatMarkdownPart, table *ext.Table) {
	t := d.theme
	var widths []float32
	rows := func(yield func(ast.Node, bool)) {
		for child := range table.Children() {
			if _, body := child.(*ext.TableBody); body {
				for row := range child.Children() {
					yield(row, false)
				}
			} else {
				yield(child, true)
			}
		}
	}
	rows(func(row ast.Node, header bool) {
		i := 0
		for cell := range row.Children() {
			if i == len(widths) {
				widths = append(widths, 0)
			}
			weight := 400
			if header {
				weight = 600
			}
			w, _ := ctx.MeasureText(math.MaxFloat32, n.Span{Text: markdownPlain(part, cell), Size: t.UIFontSize, Weight: weight})
			widths[i] = max(widths[i], min(w, 36*t.UIFontSize)+24)
			i++
		}
	})
	scroller := n.ScrollHorizontal(ctx).FillWidth()
	// Keep short columns compact and allow long prose to wrap before scrolling.
	minColumn := 5*t.UIFontSize + 24
	minTable := float32(0)
	for _, w := range widths {
		minTable += min(w, minColumn)
	}
	viewport := scroller.Bounds().W
	if viewport <= 0 {
		ctx.AnimationFrame()
	}
	scroller.Children(func() {
		n.Column(ctx).Width(max(minTable, viewport)).Role(n.RoleTable).Children(func() {
			rows(func(row ast.Node, header bool) {
				n.Row(ctx).FillWidth().AlignItems(n.Start).Role(n.RoleRow).Children(func() {
					i := 0
					for cell := range row.Children() {
						e := n.Text(ctx, "").Width(widths[i]).MinWidth(min(widths[i], minColumn)).Grow(widths[i]).Shrink(1).Wrap().Padding(8, 12).FontSize(t.UIFontSize).LineHeight(24 / t.UIFontSize).Role(n.RoleCell)
						if header {
							e.FontWeight(600).Role(n.RoleColumnHeader)
						}
						switch cell.(*ext.TableCell).Alignment {
						case ext.AlignCenter:
							e.TextAlign(n.Center)
						case ext.AlignRight:
							e.TextAlign(n.End)
						}
						e.Children(func() { d.markdownInline(ctx, state, part, cell) })
						i++
					}
				})
				n.Box(ctx).FillWidth().Height(1).Background(t.Tokens.Color("edge"))
			})
		})
	})
}
func (d *desktop) markdownCode(ctx *n.Context, state *chatMarkdownState, part chatMarkdownPart, node *ast.CodeBlock) {
	t, tr := d.theme, d.tr
	key := part.offset + part.doc.Offset(node.Pos())
	value, language := part.doc.Code(node)
	radius, inset, top, bottom := float32(16), float32(20), float32(8), float32(20)
	if state.compact {
		radius, inset, bottom = 12, 12, 8
	}
	n.Column(ctx.Key(key)).FillWidth().Radius(radius).Background(t.Tokens.Color("sunken")).Clip().Children(func() {
		if !state.compact {
			n.Row(ctx).FillWidth().Height(48).Padding(0, 20).Gap(8).AlignItems(n.Center).Children(func() {
				n.Icon(ctx, icons.Get("SourceCodeIcon", false)).Size(16, 16)
				n.Text(ctx, markdownLanguageLabel(language)).Grow(1).FontSize(t.UIFontSize).FontWeight(500)
				wrapLabel := tr.SourceControlDiffToolbarEnableWordWrap()
				if state.wrap[key] {
					wrapLabel = tr.SourceControlDiffToolbarDisableWordWrap()
				}
				if t.Button(ctx, u.ButtonOptions{Label: wrapLabel, Variant: u.ButtonToggle, Selected: state.wrap[key], Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get("TextWrapIcon", false)).Size(14, 14) }}).Clicked() {
					state.wrap[key] = !state.wrap[key]
					if scroll := state.scroll[key]; scroll != nil {
						scroll.X = 0
					}
				}
				copyLabel := "Copy code"
				icon := "Copy01Icon"
				if until := state.copied[key]; ctx.Now().Before(until) {
					icon = "Tick02Icon"
					copyLabel = "Copied"
				}
				if t.Button(ctx, u.ButtonOptions{Label: copyLabel, Variant: u.ButtonGhost, Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get(icon, false)).Size(14, 14) }}).Clicked() {
					if err := mygo.Clipboard.Write(transfer.TextData(value)); err != nil {
						d.toasts.Show(u.ToastError, tr.UserError(err, "userErrors.copy"), u.ToastOptions{})
					} else {
						state.copied[key] = ctx.Now().Add(1600 * time.Millisecond)
						time.AfterFunc(1600*time.Millisecond, func() {
							mygo.RunOnMain(func() {
								if d.window != nil {
									d.window.Invalidate()
								}
							})
						})
					}
				}
			})
		}
		scroll := state.scroll[key]
		if scroll == nil {
			scroll = &n.ScrollState{}
			state.scroll[key] = scroll
		}
		var scroller n.Element
		if state.wrap[key] {
			scroller = n.Scroll(ctx)
		} else {
			scroller = n.ScrollHorizontal(ctx)
		}
		scroller.TrackScroll(scroll).FillWidth().Padding(top, inset, bottom, inset).Children(func() {
			text := n.Text(ctx, value).Font(t.CodeFont).FontSize(t.CodeFontSize).LineHeight((t.CodeFontSize + 8) / t.CodeFontSize).Selectable()
			if state.wrap[key] {
				text.FillWidth()
			} else {
				text.NoWrap()
			}
		})
	})
}

func markdownLanguageLabel(language string) string {
	switch language {
	case "sh", "shell", "bash":
		return "Shell"
	case "ts", "typescript":
		return "TypeScript"
	case "js", "jsx", "tsx":
		return "TSX"
	case "json":
		return "JSON"
	}
	if strings.EqualFold(language, "diff") || strings.EqualFold(language, "patch") {
		return "Diff"
	}
	return "Plain Text"
}

func markdownLinkContainsImage(link *ast.Link) bool {
	found := false
	_ = ast.Walk(link, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if _, ok := node.(*ast.Image); entering && ok {
			found = true
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	return found
}

func (d *desktop) markdownMediaLink(ctx *n.Context, state *chatMarkdownState, part chatMarkdownPart, link *ast.Link) {
	href := link.Destination.Value(part.doc.Bytes)
	label := markdownPlain(part, link)
	if label == "" {
		label = href
	}
	draw := func() { d.markdownInlineChildren(ctx, state, part, link, true) }
	if d.chatWebsiteLinkBody(ctx, state.workspace, href, label, state.streaming, false, draw) {
		return
	}
	if target, ok := resolveChatPath(href, state.workspacePath, true); ok {
		element := n.Text(ctx, "").Label(label).Children(draw)
		d.styleChatInlineLink(ctx, element, chatLinkLocation(target))
		if element.Clicked() {
			d.openChatPath(state.workspace, target)
		}
	} else {
		draw()
	}
}
