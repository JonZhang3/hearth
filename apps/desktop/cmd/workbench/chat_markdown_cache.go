package main

import (
	"encoding/json"
	"strings"
	"time"

	md "github.com/JonZhang3/hearth/apps/desktop/internal/markdown"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/yuin/goldmark/v2/ast"
)

const (
	chatMarkdownVisibleLimit = 96
	chatMarkdownPartLimit    = 64
	chatMarkdownNearbyRows   = 8
	chatMarkdownNearbyLimit  = 16
	chatMarkdownNearbyBytes  = 512 << 10
)

// chatMarkdownPart shares an immutable Goldmark document with later snapshots.
// stop is exclusive because the last block of an older snapshot may be stale.
type chatMarkdownPart struct {
	doc              *md.Document
	first, stop      ast.Node
	offset           int
	utf16Offset      int
	html             map[ast.Node]*chatHTMLFragment
	reviews          map[ast.Node][]chatReviewComment
	unfinishedReview ast.Node
}

type chatMarkdownContent struct {
	source          string
	parts           []chatMarkdownPart
	safeAppend      bool
	timelineIndexed bool
	timeline        []chatTimelineMarkdownRange
}

func (c *chatMarkdownContent) blocks(render func(chatMarkdownPart, ast.Node)) {
	for _, part := range c.parts {
		for block := part.first; block != nil && block != part.stop; block = block.NextSibling() {
			render(part, block)
		}
	}
}

func parseChatMarkdownContent(parser *md.Parser, source string, prior *chatMarkdownContent, streaming bool) (*chatMarkdownContent, error) {
	if prior != nil && prior.source == source {
		return prior, nil
	}
	if streaming && !strings.Contains(source, reviewPrefix) && prior != nil && prior.safeAppend && len(source) <= 4*1024*1024 &&
		len(prior.parts) > 0 && len(prior.parts) < chatMarkdownPartLimit &&
		strings.HasPrefix(source, prior.source) && safeMarkdownAppend(source[len(prior.source):]) {
		tail := prior.parts[len(prior.parts)-1]
		cut, stop, ok := chatMarkdownBoundary(tail)
		if !ok && tail.offset > 0 {
			// An unfinished list, fence, or paragraph may need to be
			// reparsed from its start, while older closed parts stay valid.
			cut, stop, ok = 0, tail.first, true
		}
		if ok {
			offset := tail.offset + cut
			// An AST segment must not keep a historical complete message alive.
			doc, err := parser.ParseDocument(strings.Clone(source[offset:]))
			if err != nil {
				return nil, err
			}
			parts := make([]chatMarkdownPart, 0, len(prior.parts)+1)
			parts = append(parts, prior.parts[:len(prior.parts)-1]...)
			if tail.first != stop {
				tail.stop = stop
				parts = append(parts, tail)
			}
			next := chatMarkdownPart{
				doc: doc, first: doc.Root.FirstChild(), offset: offset,
				utf16Offset: tail.utf16Offset + core.UTF16Length(tail.doc.Source[:cut]),
			}
			next.prepareHTML()
			parts = append(parts, next)
			return &chatMarkdownContent{source: source, parts: parts, safeAppend: true}, nil
		}
	}
	doc, err := parser.ParseDocument(source)
	if err != nil {
		return nil, err
	}
	part := chatMarkdownPart{doc: doc, first: doc.Root.FirstChild()}
	part.prepareHTML()
	part.prepareReviews()
	return &chatMarkdownContent{source: source, safeAppend: safeMarkdownAppend(source), parts: []chatMarkdownPart{part}}, nil
}

func safeMarkdownAppend(source string) bool {
	// A definition can resolve arbitrarily earlier links or footnotes. A BOM
	// or CR also requires the complete document's original source coordinates.
	return strings.IndexByte(source, '<') < 0 && strings.IndexByte(source, '[') < 0 && strings.IndexByte(source, '\r') < 0 &&
		!strings.Contains(source, "\ufeff")
}

func chatMarkdownBoundary(part chatMarkdownPart) (int, ast.Node, bool) {
	last := part.doc.Root.LastChild()
	if _, ok := last.(*ast.Paragraph); !ok {
		return 0, nil, false
	}
	source := part.doc.Source
	if strings.HasSuffix(source, "\n\n") {
		// The paragraph has already ended before the new text begins.
		return len(source), nil, true
	}
	if pos := last.Pos(); pos > 0 && pos <= len(source) && last.PreviousSibling() != nil && blankBeforeMarkdownBlock(source[:pos]) {
		// Keep the last paragraph mutable. Its initial blank line is a
		// definitive separator even if it later becomes a table or heading.
		return pos, last, true
	}
	return 0, nil, false
}

func blankBeforeMarkdownBlock(prefix string) bool {
	if !strings.HasSuffix(prefix, "\n") {
		return false
	}
	return strings.HasSuffix(strings.TrimRight(prefix[:len(prefix)-1], " \t"), "\n")
}

type chatMarkdownInteraction struct {
	scroll map[int]*n.ScrollState
	copied map[int]time.Time
	wrap   map[int]bool
}

type chatMarkdownNearby struct {
	content    *chatMarkdownContent
	document   json.RawMessage
	references []chatMarkdownReference
	seen       time.Time
	row        int
	weight     int
}

// near includes the rows immediately around the viewport. Row numbers are
// 1-based here so a renderer outside the timeline cannot populate this cache.
type chatMarkdownWindow struct {
	first, last int
	valid       bool
}

func (w chatMarkdownWindow) near(row int) bool {
	return w.valid && row > 0 && row >= w.first-chatMarkdownNearbyRows && row <= w.last+chatMarkdownNearbyRows
}

func (view *chatView) markChatMarkdownViewport(first, last int) {
	view.markdownWindow = chatMarkdownWindow{first: first + 1, last: last + 1, valid: last >= first}
	for id, entry := range view.markdownNearby {
		if !view.markdownWindow.near(entry.row) {
			delete(view.markdownNearby, id)
		}
	}
	if len(view.markdownNearby) == 0 {
		view.markdownNearby = nil
	}
}

// Prepare nearby completed replies before the list asks to measure them. The
// visible renderer still owns streaming, media, selection and pending parses.
func (d *desktop) prepareNearbyReplies(view *chatView, rows []chatTurnRow, historyRows int) {
	w := view.markdownWindow
	if view.markdownPreparing || !w.valid {
		return
	}
	type reply struct {
		id, text string
		chatMarkdownNearby
	}
	var pending []reply
	for distance := 1; distance <= chatMarkdownNearbyRows; distance++ {
		for _, row := range [...]int{w.first - distance, w.last + distance} {
			index := row - 1 - historyRows
			if index < 0 || index >= len(rows) || rows[index].kind != "" || rows[index].markdown != nil {
				continue
			}
			msg := rows[index].entry.message
			if msg == nil || msg.Role != "assistant" || msg.ProposedPlan || msg.Stream == "reasoning" || msg.Status != "done" || msg.Content == "" ||
				len(msg.Content)+len(msg.Document) > chatMarkdownNearbyBytes/chatMarkdownNearbyLimit || view.markdown[msg.ID] != nil || view.markdownNearby[msg.ID].content != nil {
				continue
			}
			pending = append(pending, reply{msg.ID, msg.Content, chatMarkdownNearby{row: row, document: msg.Document}})
		}
	}
	if len(pending) == 0 {
		return
	}
	view.markdownPreparing = true
	snapshot, page := view.snapshot, view.history.page
	window := view.minimap.window
	go func() {
		for i := range pending {
			r := &pending[i]
			if content, err := parseChatMarkdownContent(&d.chat.parser, r.text, nil, false); err == nil {
				r.content = content
				r.references = markdownReferences(r.text, r.document)
			}
		}
		mygo.RunOnMain(func() {
			view.markdownPreparing = false
			if view.snapshot != snapshot || view.history.page != page || view.minimap.window != window {
				return
			}
			now := time.Now()
			for _, r := range pending {
				if r.content != nil && view.markdownWindow.near(r.row) && view.markdown[r.id] == nil && view.markdownNearby[r.id].content == nil {
					r.seen = now
					view.rememberNearbyMarkdown(r.id, r.chatMarkdownNearby)
				}
			}
		})
	}()
}

func (view *chatView) chatMarkdownState(id string, now time.Time) *chatMarkdownState {
	if view.markdown == nil {
		view.markdown = make(map[string]*chatMarkdownState)
	}
	if state := view.markdown[id]; state != nil {
		state.lastSeen, state.row = now, view.markdownRow
		return state
	}
	if len(view.markdown) >= chatMarkdownVisibleLimit {
		var oldestID string
		var oldest *chatMarkdownState
		for key, state := range view.markdown {
			if oldest == nil || state.lastSeen.Before(oldest.lastSeen) {
				oldestID, oldest = key, state
			}
		}
		if oldest.lastSeen.Before(now) {
			view.releaseChatMarkdown(oldestID, oldest)
		}
	}
	interaction := view.markdownInteraction[id]
	delete(view.markdownInteraction, id)
	if interaction.scroll == nil {
		interaction = chatMarkdownInteraction{
			scroll: make(map[int]*n.ScrollState), copied: make(map[int]time.Time), wrap: make(map[int]bool),
		}
	}
	state := &chatMarkdownState{scroll: interaction.scroll, copied: interaction.copied, wrap: interaction.wrap, lastSeen: now, row: view.markdownRow}
	if nearby, hit := view.markdownNearby[id]; hit {
		state.content, state.parsed = nearby.content, nearby.content.source
		state.parsedDocument, state.references = nearby.document, nearby.references
		state.reservedFormulaMarkers = reservedFormulaMarkers(state.parsed)
		delete(view.markdownNearby, id)
	}
	view.markdown[id] = state
	return state
}

func (view *chatView) releaseChatMarkdown(id string, state *chatMarkdownState) {
	if view.markdown[id] != state {
		return
	}
	delete(view.markdown, id)
	if state.content != nil && state.failure == nil && view.markdownWindow.near(state.row) {
		view.rememberNearbyMarkdown(id, chatMarkdownNearby{
			content: state.content, document: state.parsedDocument, references: state.references, row: state.row, seen: state.lastSeen,
		})
	}
	state.disposed, state.content = true, nil
	if state.media != nil {
		state.media.release(state)
	}
	state.wanted, state.parsed = "", ""
	state.document, state.parsedDocument = nil, nil
	state.references = nil
	for key, value := range state.wrap {
		if !value {
			delete(state.wrap, key)
		}
	}
	for key, scroll := range state.scroll {
		if scroll == nil || scroll.X == 0 && scroll.Y == 0 {
			delete(state.scroll, key)
		} else {
			// A bound ScrollState owns a MyGo element handle. Retain only
			// the coordinates so an offscreen message cannot retain its UI.
			state.scroll[key] = &n.ScrollState{X: scroll.X, Y: scroll.Y}
		}
	}
	for key, deadline := range state.copied {
		if !time.Now().Before(deadline) {
			delete(state.copied, key)
		}
	}
	if len(state.wrap)+len(state.scroll)+len(state.copied) > 0 {
		if view.markdownInteraction == nil {
			view.markdownInteraction = make(map[string]chatMarkdownInteraction)
		}
		view.markdownInteraction[id] = chatMarkdownInteraction{scroll: state.scroll, copied: state.copied, wrap: state.wrap}
	}
}

func (view *chatView) unmountChatMarkdown(id string, state *chatMarkdownState, frame time.Time) {
	// An item that moved to a different element can already have been
	// rendered this frame when MyGo closes its previous element.
	if state.blockMounts == 0 && state.lastSeen.Equal(frame) {
		view.releaseChatMarkdown(id, state)
	}
}

func (view *chatView) rememberNearbyMarkdown(id string, entry chatMarkdownNearby) {
	weight := len(entry.content.source) + cap(entry.document)
	for _, part := range entry.content.parts {
		// A saved part may still hold an older speculative suffix, plus
		// Goldmark's normalized bytes. Charge both retained backings.
		weight += len(part.doc.Source) + cap(part.doc.Bytes)
	}
	if weight > chatMarkdownNearbyBytes {
		return
	}
	if view.markdownNearby == nil {
		view.markdownNearby = make(map[string]chatMarkdownNearby)
	}
	cost := weight
	for _, entry := range view.markdownNearby {
		cost += entry.weight
	}
	for cost > chatMarkdownNearbyBytes || len(view.markdownNearby) >= chatMarkdownNearbyLimit {
		var oldestID string
		var oldest chatMarkdownNearby
		for key, entry := range view.markdownNearby {
			if oldest.content == nil || entry.seen.Before(oldest.seen) {
				oldestID, oldest = key, entry
			}
		}
		cost -= oldest.weight
		delete(view.markdownNearby, oldestID)
	}
	entry.weight = weight
	view.markdownNearby[id] = entry
}

func (view *chatView) clearChatMarkdown() {
	view.markdownFrame = time.Time{}
	view.markdownWindow = chatMarkdownWindow{}
	view.markdownNearby = nil
	view.markdownLayout = chatTimelineMarkdownLayout{}
	view.markdownWarmup = chatMarkdownWarmup{}
	for id, state := range view.markdown {
		view.releaseChatMarkdown(id, state)
	}
	view.markdown = nil
	if view.markdownMedia != nil {
		view.markdownMedia.clear()
		view.markdownMedia = nil
	}
}
