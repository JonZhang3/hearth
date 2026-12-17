package main

import (
	"slices"
	"strconv"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
	"github.com/yuin/goldmark/v2/ast"
)

const (
	chatMarkdownVirtualThreshold = 24
	chatMarkdownBlockGap         = 14
)

type chatTimelineMarkdownRange struct {
	start int
	part  int
	first ast.Node
	stop  ast.Node
}

// chatTimelineMarkdownRanges indexes complete top-level blocks in their
// original parsed document so references and source-based controls keep working.
func (content *chatMarkdownContent) timelineRanges() []chatTimelineMarkdownRange {
	if content.timelineIndexed {
		return content.timeline
	}
	content.timelineIndexed = true
	if strings.Count(content.source, "\n") < chatMarkdownVirtualThreshold-1 ||
		strings.Contains(content.source, "<proposed_plan>") || strings.Contains(content.source, reviewPrefix) {
		return nil
	}
	// A top-level HTML fragment can wrap multiple sibling blocks.
	for _, part := range content.parts {
		if part.html[part.doc.Root] != nil {
			return nil
		}
	}
	var ranges []chatTimelineMarkdownRange
	for i, part := range content.parts {
		for node := part.first; node != part.stop && node != nil; node = node.NextSibling() {
			offset := part.offset + part.doc.Offset(node.Pos())
			if offset < 0 || offset > len(content.source) {
				return nil
			}
			if offset > 0 {
				offset = strings.LastIndexByte(content.source[:offset], '\n') + 1
			}
			if last := len(ranges) - 1; last >= 0 && ranges[last].part == i &&
				(offset <= ranges[last].start || node.Kind() == ast.KindLinkReferenceDefinition) {
				ranges[last].stop = node.NextSibling()
				continue
			}
			if last := len(ranges) - 1; last >= 0 && offset <= ranges[last].start {
				return nil
			}
			ranges = append(ranges, chatTimelineMarkdownRange{offset, i, node, node.NextSibling()})
		}
	}
	if len(ranges) > 0 {
		ranges[0].start = 0
	}
	content.timeline = ranges
	return ranges
}

type chatTimelineMarkdownPlan struct {
	source string
	blocks []chatTimelineMarkdownBlock
}

type chatTimelineMarkdownBlock struct {
	plan         *chatTimelineMarkdownPlan
	index, start int
	id           string
	plain        string
	images       []chatMarkdownImageRef
}

func (block *chatTimelineMarkdownBlock) last() bool {
	return block.index == len(block.plan.blocks)-1
}

func (block *chatTimelineMarkdownBlock) text() string {
	end := len(block.plan.source)
	if !block.last() {
		end = block.plan.blocks[block.index+1].start
	}
	return strings.TrimRight(block.plan.source[block.start:end], "\r\n")
}

func (view *chatView) rememberTimelineMarkdown(message *c.ChatMessage, content *chatMarkdownContent) {
	if content == nil {
		return
	}
	layout := &view.markdownLayout
	previous := layout.plans[message.ID]
	if previous != nil && previous.source == content.source {
		return
	}
	if content.source != message.Content && !strings.HasPrefix(message.Content, content.source) {
		return
	}
	ranges := content.timelineRanges()
	if len(ranges) < chatMarkdownVirtualThreshold && (previous == nil || len(ranges) < 2) {
		if previous != nil {
			delete(layout.plans, message.ID)
			layout.dirty = true
		}
		return
	}
	images := content.blockImages()
	plan := &chatTimelineMarkdownPlan{source: content.source, blocks: make([]chatTimelineMarkdownBlock, len(ranges))}
	for i, span := range ranges {
		var id string
		switch {
		case previous != nil && i < len(previous.blocks) && previous.blocks[i].start == span.start:
			id = previous.blocks[i].id
		case i == 0:
			id = "message:" + message.ID
		default:
			id = "message:" + message.ID + ":markdown:" + strconv.Itoa(span.start)
		}
		plan.blocks[i] = chatTimelineMarkdownBlock{plan: plan, index: i, start: span.start, id: id, plain: timelinePlainParagraph(content.parts[span.part], span)}
		end := len(images)
		if i+1 < len(ranges) {
			end = 0
			for end < len(images) && images[end].offset < ranges[i+1].start {
				end++
			}
		}
		plan.blocks[i].images, images = images[:end], images[end:]
	}
	if layout.plans == nil {
		layout.plans = make(map[string]*chatTimelineMarkdownPlan)
	}
	layout.plans[message.ID] = plan
	layout.dirty = true
}

type chatTimelineMarkdownLayout struct {
	plans      map[string]*chatTimelineMarkdownPlan
	base       []chatTurnRow
	rows       []chatTurnRow
	anchors    []chatMinimapAnchor
	projection chatTimelineProjection
	header     int
	dirty      bool
	tailID     string
	tailBlocks bool
	promoted   bool
	// returning marks plans kept from before the Chat left the view, whose
	// messages may have changed since.
	returning bool
}

// timelineLayoutProjection expands only the physical rows consumed by MyGo.
// Turn projection and its cache still contain one domain row per message.
func (view *chatView) timelineLayoutProjection() *chatTimelineProjection {
	p := view.timelineProjection()
	layout := &view.markdownLayout
	sameRows := len(p.rows) == len(layout.base) && (len(p.rows) == 0 || &p.rows[0] == &layout.base[0])
	for _, row := range p.rows {
		if row.kind != "" || row.entry == nil || row.entry.message == nil || row.entry.reasoning() {
			continue
		}
		message := row.entry.message
		if message.Role != "assistant" || message.ProposedPlan || len(message.Content) < chatMarkdownVirtualThreshold {
			if layout.plans[message.ID] != nil {
				delete(layout.plans, message.ID)
				layout.dirty = true
			}
			continue
		}
		if plan := layout.plans[message.ID]; layout.returning && plan != nil && !strings.HasPrefix(message.Content, plan.source) {
			delete(layout.plans, message.ID)
			layout.dirty = true
		}
		if state := view.markdown[message.ID]; state != nil {
			view.rememberTimelineMarkdown(message, state.content)
		} else if nearby := view.markdownNearby[message.ID]; nearby.content != nil {
			view.rememberTimelineMarkdown(message, nearby.content)
		}
	}
	layout.returning = false
	tailID := ""
	if len(p.rows) > 0 {
		tail := p.rows[len(p.rows)-1]
		if tail.kind == "" && tail.entry != nil && tail.entry.message != nil {
			tailID = tail.entry.message.ID
		}
	}
	tailBlocks := tailID != "" && layout.plans[tailID] != nil
	if tailBlocks && layout.tailID == tailID && !layout.tailBlocks {
		layout.promoted = true
	}
	layout.tailID, layout.tailBlocks = tailID, tailBlocks
	if !sameRows && len(layout.plans) != 0 {
		live := make(map[string]bool, len(layout.plans))
		for _, row := range p.rows {
			if row.entry != nil && row.entry.message != nil {
				if id := row.entry.message.ID; layout.plans[id] != nil {
					live[id] = true
				}
			}
		}
		for id := range layout.plans {
			if !live[id] {
				delete(layout.plans, id)
				layout.dirty = true
			}
		}
	}
	if len(layout.plans) == 0 {
		layout.base, layout.rows, layout.anchors, layout.projection = nil, nil, nil, chatTimelineProjection{}
		return p
	}
	if !sameRows || layout.dirty || layout.header != p.historyRows {
		layout.base, layout.header, layout.dirty = p.rows, p.historyRows, false
		rows := make([]chatTurnRow, 0, len(p.rows))
		for _, row := range p.rows {
			var plan *chatTimelineMarkdownPlan
			if row.kind == "" && row.entry != nil && row.entry.message != nil {
				plan = layout.plans[row.entry.message.ID]
			}
			if plan == nil {
				rows = append(rows, row)
				continue
			}
			for i := range plan.blocks {
				row.id, row.markdown = plan.blocks[i].id, &plan.blocks[i]
				rows = append(rows, row)
			}
		}
		layout.rows = rows
		layout.anchors = chatMinimapAnchors(rows, p.historyRows)
	}
	layout.projection = *p
	layout.projection.rows, layout.projection.anchors = layout.rows, layout.anchors
	return &layout.projection
}

// timelinePlainParagraph identifies single, unstyled text nodes whose ordinary
// Markdown rendering needs neither inline objects nor stream effects.
func timelinePlainParagraph(part chatMarkdownPart, span chatTimelineMarkdownRange) string {
	paragraph, ok := span.first.(*ast.Paragraph)
	if !ok || paragraph.NextSibling() != span.stop || paragraph.ChildCount() != 1 || part.doc.TaskLeadingBreak(paragraph) {
		return ""
	}
	if _, _, _, _, ok := part.doc.Math(paragraph); ok {
		return ""
	}
	child, ok := paragraph.FirstChild().(*ast.Text)
	if !ok || child.SoftLineBreak() || child.HardLineBreak() {
		return ""
	}
	if _, _, _, _, ok := part.doc.Math(child); ok {
		return ""
	}
	value := child.Value.Value(part.doc.Bytes)
	if len(value) > 512 {
		return ""
	}
	return strings.ReplaceAll(value, "\x00", "\ufffd")
}

// renderTimelineMarkdownBlock reports whether it presented the parsed block.
func (d *desktop) renderTimelineMarkdownBlock(ctx *n.Context, view *chatView, state *chatMarkdownState, block *chatTimelineMarkdownBlock, layout chatMarkdownLayoutInput) bool {
	if state.content != nil && state.failure == nil {
		ranges := state.content.timelineRanges()
		i, exists := slices.BinarySearchFunc(ranges, block.start, func(span chatTimelineMarkdownRange, offset int) int {
			return span.start - offset
		})
		if exists {
			span := ranges[i]
			part := state.content.parts[span.part]
			if block.plain != "" && state.content.source == block.plan.source && !state.streaming && len(state.references) == 0 {
				key := part.offset + part.doc.Offset(span.first.Pos())
				text := n.Text(ctx.Key(key), block.plain).FillWidth().FontSize(d.theme.UIFontSize).LineHeight(24 / d.theme.UIFontSize)
				state.reading.Mark(text, false)
				view.markdownWarmup.offer(view.markdownRow-1, text)
				return true
			}
			for node := span.first; node != nil && node != span.stop; node = node.NextSibling() {
				d.markdownBlock(ctx, state, part, node, false, false)
			}
			return true
		}
	}
	// The list can reach a distant, previously measured reply before its
	// parsed document is available again. Keep its row keys and hold its
	// parsed height, or its source space, without presenting Markdown syntax.
	if state.failure == nil && view.markdownPlaceholder(ctx, block.id, layout) {
		return false
	}
	fallback := n.Text(ctx, block.text()).FillWidth().FontSize(d.theme.UIFontSize).FixedLineHeight(24)
	if state.failure == nil {
		fallback.Opacity(0)
	}
	return false
}
