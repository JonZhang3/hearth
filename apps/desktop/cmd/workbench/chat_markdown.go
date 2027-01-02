package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"math"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	ext "github.com/yuin/goldmark/v2/extension/ast"
)

type chatMarkdownState struct {
	reading                  *n.ListReading
	hold                     func(n.Element) // keeps a clicked control in place while rows reflow
	compact, streaming       bool
	bubble                   bool // the text sits in the user's tinted bubble
	scroll                   map[int]*n.ScrollState
	wanted, parsed           string
	content                  *chatMarkdownContent
	busy                     bool
	failure                  error
	worktree, worktreePath   string
	localImages              bool // images may name files outside the Worktree
	document, parsedDocument json.RawMessage
	references               []chatMarkdownReference
	copyFormulas             map[rune]string
	copyDiagrams             map[uint64]string
	reservedFormulaMarkers   map[rune]struct{}
	nextFormula              rune
	disposed                 bool
	media                    *chatMarkdownMedia
	preview                  *u.ImageLightboxState // where images open; nil leaves them still
	chat                     func() *chatView      // the Chat that takes an image from the menu
	mediaFrame               uint64
	blockFrame               time.Time
	blockMounts              int
	width                    float32
	lastSeen                 time.Time
	row                      int
	mediaKeys                map[chatMarkdownMediaKey]struct{}
	copied                   map[int]time.Time
	fade                     chatStreamFade
	replyThread, replyID     string // the Chat and message whose commands can run; empty when none can
	commands                 map[int]chatReplyCommand
	startedCommand           string // the command just started, until the pointer leaves its button
}

// chatMessageInBubble reports whether the user wrote message. Notifications of
// background agents share the user's role but read as plain text.
func chatMessageInBubble(message c.ChatMessage) bool {
	return message.Role == "user" && message.Source != "agent-notification"
}

// chatTextColor is the color of a message's prose, in the user's bubble or outside.
func chatTextColor(t *u.Theme, bubble bool) n.Color {
	if bubble {
		return t.Tokens.Color("user-bubble-foreground")
	}
	return t.Tokens.Color("foreground")
}

// chatCodeSpan is inline code on the surface of the message around it.
func chatCodeSpan(t *u.Theme, bubble bool, value string) n.Span {
	span := t.InlineCodeSpan(value)
	if bubble {
		span.Background = t.Tokens.Color("user-bubble-chip")
	}
	return span
}

func (d *desktop) chatMarkdown(ctx *n.Context, view *chatView, message c.ChatMessage) {
	d.chatMarkdownPart(ctx, view, message, nil)
}

func (d *desktop) chatMarkdownPart(ctx *n.Context, view *chatView, message c.ChatMessage, block *chatTimelineMarkdownBlock) {
	cacheID := message.ID
	frame := ctx.Now()
	source := message.Content
	if message.Status == "streaming" {
		source = chatStreamingMarkdown(source)
	}
	// History can replace a message while its old presentation is offscreen.
	if cached, ok := view.markdownNearby[cacheID]; ok && (cached.content.source != source || !bytes.Equal(cached.document, message.Document)) {
		delete(view.markdownNearby, cacheID)
	}
	state := view.chatMarkdownState(cacheID, frame)
	state.media = view.chatMedia()
	state.preview, state.chat = &view.attachmentPreview, d.pictureChat(view)

	state.reading, state.hold = &view.reading, view.holdChatReflow
	state.compact = message.Role == "user"
	state.bubble = chatMessageInBubble(message)
	state.streaming = message.Status == "streaming"
	state.worktree = view.snapshot.Thread.WorktreeID
	state.worktreePath = d.chatWorktreePath(state.worktree)
	state.replyThread, state.replyID = d.runnableReply(view, message), message.ID
	state.localImages = d.chatWorktreeIsLocal(state.worktree)
	state.wanted = source
	state.document = message.Document
	if (state.parsed != state.wanted || !bytes.Equal(state.parsedDocument, state.document)) && !state.busy {
		d.parseChatMarkdown(state)
	}
	surface := n.Column(ctx).FillWidth().Gap(chatMarkdownBlockGap)
	if block != nil {
		surface.FontSize(d.theme.UIFontSize).FixedLineHeight(24).TextColor(d.theme.Tokens.Color("foreground"))
	}
	if view.markdownRow == 0 {
		surface.Selectable()
	}
	if width := surface.LayoutBounds().W; width > 0 {
		state.width = width
	}
	// A timeline row can come back before its released parse is ready again.
	extentID, layout := cacheID, chatMarkdownLayoutInput{
		source: source, document: message.Document,
		width: view.scroll.layoutWidth, font: d.theme.UIFontSize, codeFont: d.theme.CodeFontSize,
		wrapCode: d.wrapCodeBlocks(), commands: len(d.commandRuns.replies[message.ID]),
	}
	if block != nil {
		extentID, layout.source = block.id, block.plan.source
	}
	painted := view.trackMarkdownExtent(surface, extentID)
	// The saved height belongs to the parse actually drawn, which can lag the
	// wanted source while a new parse is pending.
	presentParsed := func() {
		drawn := layout
		drawn.source, drawn.document = state.content.source, state.parsedDocument
		painted.presentMarkdown(drawn)
	}
	isReview := block == nil && message.Role == "assistant" && strings.Contains(message.Content, reviewPrefix) && (view.snapshot.Thread.ProviderInstanceID != nil && *view.snapshot.Thread.ProviderInstanceID == "codex" || d.notificationProviderKind(view.snapshot.Thread) == "codex")
	if ctx.Preferences().ReduceMotion {
		state.fade = chatStreamFade{}
	} else {
		state.fade.observe(source, frame, state.streaming)
	}
	if block != nil {
		owner := n.Local(surface, "markdown-block-owner", func() *chatMarkdownState { return nil })
		if *owner != state {
			if previous := *owner; previous != nil {
				previous.blockMounts--
			}
			*owner = state
			state.blockMounts++
		}
		surface.OnUnmount(func() {
			state.blockMounts--
			if state.blockMounts == 0 {
				view.releaseChatMarkdown(cacheID, state)
			}
		})
		surface.CopyData(state.copyMarkdownSelection).Children(func() {
			if state.blockFrame != frame {
				state.blockFrame = frame
				state.resetMarkdownCopy()
				state.mediaFrame++
			}
			if d.renderTimelineMarkdownBlock(ctx, view, state, block, layout) {
				presentParsed()
			}
		})
		return
	}
	surface.OnUnmount(func() { view.unmountChatMarkdown(cacheID, state, frame) })
	surface.CopyData(state.copyMarkdownSelection).Children(func() {
		state.resetMarkdownCopy()
		state.mediaFrame++
		if state.content == nil || state.failure != nil {
			if isReview && state.failure == nil {
				return
			}
			if state.failure == nil && view.markdownPlaceholder(ctx, extentID, layout) {
				return
			}
			fallback := n.Text(ctx, message.Content).FillWidth().FontSize(d.theme.UIFontSize).LineHeight(24 / d.theme.UIFontSize)
			if state.failure == nil {
				// Keep the row's estimated space without presenting Markdown
				// syntax while the first parse is pending.
				fallback.Opacity(0)
			}
		} else {
			presentParsed()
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

// chatStreamingMarkdown holds back the end of a streaming reply while it is
// still markdown syntax without its content, as a partial closing fence, a bare
// heading or list marker, or a link whose target has not arrived. Rendered as
// is, each takes a line that the completed syntax gives back, so the reply
// would shrink and grow as it streams and move everything below it.
func chatStreamingMarkdown(source string) string {
	start := strings.LastIndexByte(source, '\n') + 1
	line := source[start:]
	if chatMarkdownSyntaxOnly(line) {
		return source[:start]
	}
	if open := strings.LastIndexByte(line, '['); open >= 0 {
		rest := line[open:]
		closeText := strings.IndexByte(rest, ']')
		// "[text]" with nothing after it yet may still become a link, and
		// "[text](" one whose target has not arrived: shown as they are,
		// the brackets would show and then vanish into the link.
		after := ""
		if closeText >= 0 {
			after = rest[closeText+1:]
		}
		if closeText < 0 || after == "" || strings.HasPrefix(after, "(") && !strings.Contains(after, ")") {
			held := source[:start+open]
			if chatMarkdownSyntaxOnly(held[start:]) {
				// A list item holding only the link waits with it, rather
				// than showing an empty bullet first.
				return source[:start]
			}
			return held
		}
	}
	return source
}

// chatMarkdownSyntaxOnly reports whether line is only block syntax that its
// content has yet to follow: heading, list, quote, setext or fence markers.
func chatMarkdownSyntaxOnly(line string) bool {
	line = strings.TrimLeft(line, " \t>")
	if line == "" {
		return false
	}
	trimmed := strings.TrimRight(line, " \t")
	if strings.Trim(trimmed, "#") == "" || strings.Trim(trimmed, "`") == "" || strings.Trim(trimmed, "~") == "" ||
		strings.Trim(trimmed, "-") == "" || strings.Trim(trimmed, "=") == "" || trimmed == "*" || trimmed == "+" {
		return true
	}
	digits := strings.TrimRight(trimmed, ".)")
	return len(digits) <= 9 && len(digits) > 0 && strings.Trim(digits, "0123456789") == "" && len(trimmed)-len(digits) <= 1
}

// MyGo merges inline children into one selectable paragraph. Give each
// rendered formula one identifiable rune so a selection can recover its exact TeX.
// A BMP rune keeps each object in one UTF-16 code unit on native text backends.
const firstFormulaMarker, lastFormulaMarker = '\ue000', '\uf8ff'

func (s *chatMarkdownState) resetMarkdownCopy() {
	clear(s.copyDiagrams)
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
		// A rendered block diagram is one selectable object with its own paragraph ID.
		if source, ok := s.copyDiagrams[part.ID]; ok && part.Start < part.End {
			selected.WriteString(source)
			continue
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
		content, references, err := parseReferencedMarkdown(&d.chat.parser, text, metadata, previous, streaming)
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
				d.chatMarkdownImage(ctx.Key(key), state, part, image, true, false)
				return
			}
		}
		text := n.Text(ctx.Key(key), "").FillWidth().FontSize(t.UIFontSize).LineHeight(24 / t.UIFontSize)
		if state.reading != nil {
			state.reading.Mark(text, false)
		}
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
				markerColor := t.Tokens.Color("muted-foreground")
				if state.bubble {
					markerColor = chatTextColor(t, true)
				}
				n.Text(ctx, marker).Width(markerWidth).TextAlign(n.End).FontSize(t.UIFontSize).LineHeight(24 / t.UIFontSize).TextColor(markerColor)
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
			} else if !d.markdownFadeText(ctx, state, part, first) {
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
			d.chatMarkdownImage(ctx.Key(part.offset+part.doc.Offset(v.Pos())), state, part, v, false, linked)
		case *ast.CodeSpan:
			value := part.doc.CodeSpan(v)
			if !linked && chatInlineIsURL(value) {
				n.Text(ctx, "").Font(t.UIMonospaceFont).FontWeight(500).Children(func() {
					d.chatWebsiteLink(ctx, state.worktree, value, value, state.streaming, false)
				})
				continue
			}
			if !linked && chatInlineLooksLikePath(value, state.worktreePath) {
				if target, ok := resolveChatPath(value, state.worktreePath, true); ok {
					d.chatInlineFile(ctx, state, value, target, true, strings.HasSuffix(value, "/"))
					continue
				}
			}
			e := n.Text(ctx, "")
			if !linked && chatDirectoryCandidate.MatchString(value) {
				if target, ok := resolveChatPath(value, state.worktreePath, true); ok && d.chatPathKind(ctx, e, state.worktree, target) == "directory" {
					d.chatInlineFileLabel(ctx, e, state.worktree, value, target, true, true, "directory", state.bubble)
					continue
				}
			}
			e.Children(func() {
				n.RichText(ctx, chatCodeSpan(t, state.bubble, value))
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
	if d.chatWebsiteLink(ctx, state.worktree, href, label, state.streaming, plain) {
		return
	}
	if target, ok := resolveChatPath(href, state.worktreePath, true); ok {
		d.chatInlineFile(ctx, state, label, target, false, strings.HasSuffix(href, "/"))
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

// wrapCodeBlocks reports whether every chat code block folds its long lines.
func (d *desktop) wrapCodeBlocks() bool {
	return d.preferences != nil && d.preferences.Current.WrapCodeBlocks
}

func (d *desktop) markdownCode(ctx *n.Context, state *chatMarkdownState, part chatMarkdownPart, node *ast.CodeBlock) {
	t, tr := d.theme, d.tr
	key := part.offset + part.doc.Offset(node.Pos())
	value, language := part.doc.Code(node)
	command, runnable := d.replyCommand(state, key, language, value)
	if !state.compact && (runnable || core.IsCommandBlock(language, value)) {
		d.markdownCommand(ctx.Key(key), state, key, value, command, runnable)
		return
	}
	radius := u.RadiusXL
	if state.compact {
		radius = u.RadiusLG
	}
	// Code keeps its neutral surface and text inside a tinted user bubble.
	block := u.CodeBlock(ctx.Key(key), t.Tokens.Color("sunken"), radius).TextColor(t.Tokens.Color("foreground"))
	var diagram *chatMarkdownMediaEntry
	if strings.EqualFold(language, "mermaid") && !state.streaming && state.media != nil {
		mediaKey := chatMarkdownMediaKey{mermaid: true, source: value, theme: d.markdownDiagramTheme()}
		diagram = state.media.entries[mediaKey]
		if block.InView() && !ctx.WindowHidden() {
			diagram = state.media.get(d, state, mediaKey)
		}
	}
	hasDiagram := diagram != nil && diagram.figure != nil
	wrap := d.wrapCodeBlocks()
	block.Children(func() {
		if !state.compact {
			u.CodeBlockHeader(ctx).Children(func() {
				n.Icon(ctx, icons.Get("SourceCodeIcon", false)).Size(16, 16)
				label := n.Text(ctx, markdownLanguageLabel(language)).Grow(1).FontSize(t.UIFontSize).FontWeight(500)
				if hasDiagram {
					label.Unselectable()
				}
				if !hasDiagram {
					wrapLabel := tr.SourceControlDiffToolbarEnableWordWrap()
					if wrap {
						wrapLabel = tr.SourceControlDiffToolbarDisableWordWrap()
					}
					button := t.Button(ctx, u.ButtonOptions{Label: wrapLabel, Variant: u.ButtonToggle, Selected: wrap, Disabled: d.preferences == nil, Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get("TextWrapIcon", false)).Size(14, 14) }})
					if t.Tooltip(ctx, button, wrapLabel).Clicked() {
						// Blocks above this one reflow too.
						if state.hold != nil {
							state.hold(button)
						}
						d.preferences.Update(func(p *app.Preferences) { p.WrapCodeBlocks = !wrap })
						d.preferences.Commit()
						ctx.Invalidate()
					}
				}
				d.codeCopyButton(ctx, state, key, value)
			})
		}
		if hasDiagram {
			u.CodeBlockBody(n.Column(ctx)).Children(func() {
				fig := diagram.figure
				text := n.Text(ctx, "")
				markdownDiagram(text, fig, value, t.Tokens.Color("foreground"))
				w := text.LayoutBounds().W
				if w <= 0 {
					w = fig.Width
				}
				text.NoWrap().Clip().Children(func() {
					n.RichText(ctx, n.Span{Text: "\uFFFC", ObjectWidth: w, ObjectHeight: w * fig.Height / fig.Width})
				})
				if state.copyDiagrams == nil {
					state.copyDiagrams = make(map[uint64]string)
				}
				state.copyDiagrams[text.ID()] = value
			})
			return
		}
		scroll := state.codeScroll(key)
		var scroller n.Element
		if wrap {
			scroll.X = 0 // Wrapped lines leave nothing to scroll to sideways.
			scroller = n.Scroll(ctx)
		} else {
			scroller = n.ScrollHorizontal(ctx)
		}
		u.CodeBlockBody(scroller.TrackScroll(scroll)).Children(func() {
			text := d.codeText(ctx, value)
			if wrap {
				text.FillWidth()
			} else {
				text.NoWrap()
			}
		})
	})
}

// codeText is the selectable text of a code block.
func (d *desktop) codeText(ctx *n.Context, value string) n.Element {
	t := d.theme
	return n.Text(ctx, value).Font(t.CodeFont).FontSize(t.CodeFontSize).LineHeight((t.CodeFontSize + 8) / t.CodeFontSize).Selectable()
}

// codeCopyButton copies the text of the code block at key.
func (d *desktop) codeCopyButton(ctx *n.Context, state *chatMarkdownState, key int, value string) {
	t, tr := d.theme, d.tr
	copyLabel, icon := tr.ChatResponseCopy(), "Copy01Icon"
	if until := state.copied[key]; ctx.Now().Before(until) {
		copyLabel, icon = tr.FileExplorerCopied(), "Tick02Icon"
	}
	button := t.Button(ctx.Key("copy"), u.ButtonOptions{Label: copyLabel, Variant: u.ButtonGhost, Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get(icon, false)).Size(14, 14) }})
	if !t.Tooltip(ctx, button, copyLabel).Clicked() {
		return
	}
	if err := mygo.Clipboard.Write(transfer.TextData(value)); err != nil {
		d.toastError(tr.ErrorTitlesCopy(), err, "userErrors.copy")
		return
	}
	state.copied[key] = ctx.Now().Add(1600 * time.Millisecond)
	time.AfterFunc(1600*time.Millisecond, func() {
		mygo.RunOnMain(func() {
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	})
}

// codeLanguageLabels name the languages of code blocks by their usual fence
// tags, in lower case.
var codeLanguageLabels = map[string]string{
	"": "Plain Text", "text": "Plain Text", "txt": "Plain Text", "plain": "Plain Text", "plaintext": "Plain Text",
	"sh": "Shell", "shell": "Shell", "bash": "Shell", "zsh": "Shell", "console": "Shell", "shellscript": "Shell",
	"fish": "Fish", "powershell": "PowerShell", "ps1": "PowerShell", "pwsh": "PowerShell", "bat": "Batch", "cmd": "Batch",
	"ts": "TypeScript", "typescript": "TypeScript", "tsx": "TSX", "js": "JavaScript", "javascript": "JavaScript", "mjs": "JavaScript", "jsx": "JSX",
	"json": "JSON", "jsonc": "JSON", "json5": "JSON5", "jsonl": "JSON Lines", "yaml": "YAML", "yml": "YAML", "toml": "TOML", "ini": "INI", "xml": "XML",
	"html": "HTML", "svg": "SVG", "css": "CSS", "scss": "SCSS", "sass": "Sass", "less": "Less", "vue": "Vue", "svelte": "Svelte",
	"go": "Go", "golang": "Go", "py": "Python", "python": "Python", "rb": "Ruby", "ruby": "Ruby", "rs": "Rust", "rust": "Rust",
	"java": "Java", "kt": "Kotlin", "kotlin": "Kotlin", "swift": "Swift", "scala": "Scala", "dart": "Dart", "php": "PHP", "perl": "Perl", "lua": "Lua", "r": "R",
	"c": "C", "h": "C", "cpp": "C++", "c++": "C++", "cc": "C++", "hpp": "C++", "cs": "C#", "csharp": "C#", "c#": "C#", "fsharp": "F#",
	"objc": "Objective-C", "objective-c": "Objective-C", "objectivec": "Objective-C", "zig": "Zig", "ex": "Elixir", "elixir": "Elixir", "haskell": "Haskell", "hs": "Haskell",
	"sql": "SQL", "graphql": "GraphQL", "gql": "GraphQL", "proto": "Protocol Buffers", "protobuf": "Protocol Buffers",
	"dockerfile": "Dockerfile", "docker": "Dockerfile", "makefile": "Makefile", "make": "Makefile", "cmake": "CMake", "nix": "Nix", "hcl": "HCL", "terraform": "Terraform", "tf": "Terraform",
	"md": "Markdown", "markdown": "Markdown", "tex": "LaTeX", "latex": "LaTeX", "diff": "Diff", "patch": "Diff", "mermaid": "Mermaid",
}

// markdownLanguageLabel names a code block's language. One without a known name
// keeps the tag that the author wrote.
func markdownLanguageLabel(language string) string {
	if label, ok := codeLanguageLabels[strings.ToLower(language)]; ok {
		return label
	}
	return language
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
	if d.chatWebsiteLinkBody(ctx, state.worktree, href, label, state.streaming, false, draw) {
		return
	}
	if target, ok := resolveChatPath(href, state.worktreePath, true); ok {
		element := n.Text(ctx, "").Label(label).Children(draw)
		d.styleChatInlineLink(ctx, element, chatLinkLocation(target))
		if element.Clicked() {
			d.openChatPath(state.worktree, target)
		}
	} else {
		draw()
	}
}
