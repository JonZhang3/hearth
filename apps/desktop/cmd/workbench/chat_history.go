package main

import (
	"bytes"
	"cmp"
	"context"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	rt "github.com/egoist/mygo/ui/richtext"
)

type composerHistoryEntry struct {
	id, body string
	ordinal  int
}

// Keep the cursor tied to a message even when snapshots roll or older pages arrive.
type composerRecall struct {
	id                       string
	pending                  bool
	doc                      *rt.Document
	version, draftGeneration uint64
	snapshot                 *c.ChatThreadSnapshot
	page                     *c.ChatPage
	entries                  []composerHistoryEntry
	index                    int
}

func (r *composerRecall) refresh(view *chatView) {
	if r.snapshot == view.snapshot && r.page == view.history.page {
		return
	}
	r.snapshot, r.page = view.snapshot, view.history.page
	r.entries = nil
	for _, m := range view.history.transcript(view.snapshot).Messages {
		if m.Role != "user" || m.Source != "user" || slices.Contains(view.snapshot.Thread.FailedComposerMessageIDs, m.ID) {
			continue
		}
		body, _, _ := core.ChatUserContent(m.Content)
		if strings.TrimSpace(body) != "" {
			r.entries = append(r.entries, composerHistoryEntry{m.ID, strings.TrimRight(body, "\r\n"), m.Ordinal})
		}
	}
	slices.SortStableFunc(r.entries, func(a, b composerHistoryEntry) int { return cmp.Compare(a.ordinal, b.ordinal) })
	r.index = len(r.entries)
	if r.id != "" {
		r.index = slices.IndexFunc(r.entries, func(e composerHistoryEntry) bool { return e.id == r.id })
	}
}

func (r *composerRecall) matches(view *chatView) bool {
	return r.doc == view.composerRich.editor.doc && r.doc.Version() == r.version &&
		view.draft.ViewSnapshot().Generation == r.draftGeneration
}

func (d *desktop) browseComposerHistory(view *chatView, older bool) bool {
	r := &view.history.recall
	doc := view.composerRich.editor.doc
	if r.doc != nil && !r.matches(view) {
		*r = composerRecall{}
	}
	if r.doc == nil {
		if !older || doc.Text().Len() != 0 || view.composerMenu.importing || hasComposerAttachments(view.draft.ViewSnapshot().Document) || hasComposerContext(view) {
			return false
		}
		r.doc, r.version, r.draftGeneration = doc, doc.Version(), view.draft.ViewSnapshot().Generation
	}
	r.refresh(view)
	if r.index < 0 {
		*r = composerRecall{}
		return false
	}
	next := r.index + 1
	if older {
		next = r.index - 1
	}
	if next < 0 {
		before, activity := view.history.nextPage(view.snapshot)
		r.pending = before != nil || activity != nil
		if r.pending {
			d.loadEarlierChat(view)
		} else if r.id == "" {
			*r = composerRecall{}
		}
		return true
	}
	r.pending = false
	if next >= len(r.entries) && r.id == "" {
		*r = composerRecall{}
		return true
	}
	if next < len(r.entries) {
		entry := r.entries[next]
		r.id, r.index = entry.id, next
		doc.SetSelection(0, doc.Text().Len())
		doc.Insert(composerEditorText(entry.body, nil))
	} else {
		// Deleting the last character keeps its paragraph style. Reset the
		// empty paragraph in the same undo step before saving the blank draft.
		doc.Edit(func(e *rt.Edit) {
			e.Replace(0, e.Text().Len(), rt.NewText(""))
			e.FormatParagraphs(0, 0, func(style *rt.ParagraphStyle) { *style = rt.ParagraphStyle{} })
			e.Select(0, 0)
		})
	}
	// A recalled slash command or mention is history, not a new menu query.
	view.composerMenu.dismissed = doc.Text().String()
	d.captureRichComposerDraft(view)
	if next >= len(r.entries) {
		*r = composerRecall{}
	} else {
		r.version, r.draftGeneration = doc.Version(), view.draft.ViewSnapshot().Generation
	}
	return true
}

// chatHistoryHold is the row at the top of the view when rows arrived right
// above it. It stays in place while the partly visible ones settle their
// height, until the reader scrolls.
type chatHistoryHold struct {
	row    string
	placed bool // A build has placed it since the rows arrived.
}

type chatHistoryState struct {
	recall          composerRecall
	messages        []c.ChatMessage
	activities      []c.ChatActivity
	page            *c.ChatPage
	loading, failed bool
	hold            chatHistoryHold
	generation      uint64
	loaded          map[[2]string]bool
}

func (h *chatHistoryState) nextPage(snapshot *c.ChatThreadSnapshot) (before, activity *string) {
	page := h.page
	if page == nil {
		page = snapshot.Page
	}
	if page == nil {
		return nil, nil
	}
	if page.BeforeActivityCursor != nil {
		return page.ActivityPageBeforeCursor, page.BeforeActivityCursor
	}
	if page.HasMore {
		return page.BeforeCursor, nil
	}
	return nil, nil
}

// sameChatHistory tells whether rows read for one belong to the other as well.
func sameChatHistory(a, b c.ChatThread) bool {
	return bytes.Equal(a.Branch, b.Branch) && a.Rewinds == b.Rewinds
}

func (h *chatHistoryState) retainRolledRows(previous, next *c.ChatThreadSnapshot) {
	if previous == nil {
		return
	}
	if previous.Thread.ID != next.Thread.ID || !sameChatHistory(previous.Thread, next.Thread) ||
		!slices.Equal(previous.Thread.HistoryExcludedMessageKeys, next.Thread.HistoryExcludedMessageKeys) {
		*h = chatHistoryState{generation: h.generation + 1}
		return
	}
	// Runtime sends a rolling window of turns. Preserve the rows it moved past
	// while this view was open, so live traffic cannot drop the reading anchor.
	if len(previous.Messages) == 0 || len(next.Messages) == 0 {
		return
	}
	floor := next.Messages[0].Ordinal
	if floor <= previous.Messages[0].Ordinal || previous.Messages[len(previous.Messages)-1].Ordinal < floor {
		return
	}
	if h.page == nil {
		h.page = previous.Page
	}
	for _, item := range previous.Messages {
		if item.Ordinal < floor {
			h.messages = append(h.messages, item)
		}
	}
	for _, item := range previous.Activities {
		if item.Ordinal < floor {
			h.activities = append(h.activities, item)
		}
	}
}

func (h *chatHistoryState) transcript(snapshot *c.ChatThreadSnapshot) *c.ChatThreadSnapshot {
	if len(h.messages) == 0 && len(h.activities) == 0 {
		return snapshot
	}
	transcript := *snapshot
	transcript.Messages = mergeChatHistory(h.messages, snapshot.Messages, func(item c.ChatMessage) string { return item.ID })
	transcript.Activities = mergeChatHistory(h.activities, snapshot.Activities, func(item c.ChatActivity) string { return item.ID })
	return &transcript
}

// mergeChatHistory puts older rows before current ones, whose copy of a shared
// row wins. A long Chat holds tens of thousands of rows and each page merges
// them again, so the result keeps their order and is allocated once.
func mergeChatHistory[T any](older, current []T, identity func(T) string) []T {
	seen := make(map[string]bool, len(older)+len(current))
	for _, item := range current {
		seen[identity(item)] = true
	}
	result := make([]T, 0, len(older)+len(current))
	for _, item := range older {
		if id := identity(item); !seen[id] {
			seen[id] = true
			result = append(result, item)
		}
	}
	return append(result, current...)
}

func (d *desktop) loadEarlierChat(view *chatView) {
	d.loadEarlierChatPage(view, nil)
}

func (d *desktop) loadEarlierChatPage(view *chatView, window *chatHistoryWindow) {
	history, snapshot := &view.history, view.snapshot
	if window != nil {
		history, snapshot = &window.history, window.snapshot
	}
	before, activity := history.nextPage(snapshot)
	if (before == nil && activity == nil) || history.loading {
		return
	}
	threadID, worktree, generation := view.snapshot.Thread.ID, view.worktreeID, view.history.generation
	history.loading, history.failed = true, false
	go func() {
		result, err := d.client.ReadEarlierChat(context.Background(), worktree, threadID, before, activity)
		mygo.RunOnMain(func() {
			if view.history.generation != generation || d.chat.views[threadID] != view ||
				window != nil && view.minimap.window != window {
				return
			}
			history.loading = false
			history.failed = err != nil || result == nil || result.Thread.ID != threadID || result.Page == nil
			if !history.failed {
				nextBefore, nextActivity := (&chatHistoryState{page: result.Page}).nextPage(snapshot)
				nextKey := chatPageKey(nextBefore, nextActivity)
				history.failed = result.Page.HasMore && result.Page.BeforeCursor == nil ||
					(nextBefore != nil || nextActivity != nil) && (nextKey == chatPageKey(before, activity) || history.loaded[nextKey])
			}
			if !history.failed {
				// Capture the current reading position on arrival: the reader may have
				// moved since the request started. Row zero is the pagination header.
				var anchor string
				var top float64
				if g := view.scroll.geometry; view.minimap.window == window && g.ready && (window != nil || !view.timeline.AtEnd()) {
					rows := view.scroll.layoutRows
					index := max(0, g.first-view.scroll.layoutHeader)
					// MyGo keeps any later row in place by its key, along with
					// the scrolling under way. The first row also loses its
					// top padding, and the pagination header has no fixed key.
					if index < len(rows) && (index == 0 || g.first < view.scroll.layoutHeader) {
						history.hold = chatHistoryHold{row: rows[index].id}
						// The detached window has no pagination row in the list.
						// Its first visible row is a stable key that MyGo can
						// preserve without replacing a wheel event with
						// PreserveRowTop.
						if window == nil {
							anchor = rows[index].id
						}
						top = g.rowTop(index+view.scroll.layoutHeader) - g.offset + chatRowTopPadding(index)
					}
				}
				if history.loaded == nil {
					history.loaded = make(map[[2]string]bool)
				}
				history.loaded[chatPageKey(before, activity)] = true
				history.messages = mergeChatHistory(result.Messages, history.messages, func(item c.ChatMessage) string { return item.ID })
				history.activities = mergeChatHistory(result.Activities, history.activities, func(item c.ChatActivity) string { return item.ID })
				history.page = result.Page
				if anchor != "" {
					rows := view.timelineLayoutProjection().rows
					if index := slices.IndexFunc(rows, func(row chatTurnRow) bool { return row.id == anchor }); index >= 0 {
						top -= chatRowTopPadding(index)
						if b, a := history.nextPage(snapshot); b != nil || a != nil {
							index++
						}
						view.timeline.PreserveRowTop(index, top)
					}
				}
			}
			d.window.Invalidate()
		})
	}()
}

func chatPageKey(before, activity *string) (key [2]string) {
	if before != nil {
		key[0] = *before
	}
	if activity != nil {
		key[1] = *activity
	}
	return key
}
