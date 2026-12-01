package main

import (
	"cmp"
	"context"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	n "github.com/egoist/mygo/ui"
)

const minimapSlot = 10

type chatMinimapState struct {
	rail                       n.ScrollState
	preview                    u.HoverCardState
	previewID, openID          string
	focusedID, pressed         string
	focusedIndex, pressedIndex int
	skipClick                  string
	dragging                   bool
	startX, startY             float32
	jumpID                     string
	jumpFrom                   float64
	jumpStart                  time.Time
	questions                  chatQuestionRead
	markerIndex                *c.ChatQuestionIndex
	markers, loadedMarkers     []chatMinimapAnchor
	recentMarkers              []chatMinimapAnchor
	markerSlots                map[string]int
	trackedViewport            [2]int
	window                     *chatHistoryWindow
	cancelJump                 context.CancelFunc
	jumpRequest                uint64
	loadingID                  string
}

type chatMinimapAnchor struct {
	id      string
	row     int
	ordinal int
	preview string
}

func chatMinimapAnchors(rows []chatTurnRow, historyRows int) []chatMinimapAnchor {
	anchors := []chatMinimapAnchor{}
	for i, row := range rows {
		if row.kind == "" && row.entry != nil && row.entry.message != nil && chatQuestionMessage(*row.entry.message) {
			anchors = append(anchors, chatMinimapAnchor{id: row.entry.message.ID, row: i + historyRows, ordinal: row.entry.ordinal})
		}
	}
	return anchors
}

func (m *chatMinimapState) minimapMarkers(p *chatTimelineProjection, live *c.ChatThreadSnapshot) []chatMinimapAnchor {
	if p.anchors == nil {
		p.anchors = chatMinimapAnchors(p.rows, p.historyRows)
	}
	index := m.questions.index
	if index == nil {
		m.markerIndex, m.markers, m.loadedMarkers, m.recentMarkers = nil, nil, nil, nil
		m.markerSlots = nil
		return p.anchors
	}
	var recent []chatMinimapAnchor
	if p.window != nil {
		lastOrdinal := -1
		if len(index.Items) > 0 {
			lastOrdinal = index.Items[len(index.Items)-1].Ordinal
		}
		for _, msg := range live.Messages {
			if msg.Ordinal >= lastOrdinal && chatQuestionMessage(msg) && !slices.Contains(live.Thread.FailedComposerMessageIDs, msg.ID) {
				recent = append(recent, chatMinimapAnchor{id: msg.ID, row: -1, ordinal: msg.Ordinal})
			}
		}
	}
	if m.markerIndex == index && slices.Equal(m.loadedMarkers, p.anchors) && slices.Equal(m.recentMarkers, recent) {
		return m.markers
	}
	missing := make(map[string]chatMinimapAnchor, len(p.anchors)+len(recent))
	for _, anchor := range recent {
		missing[anchor.id] = anchor
	}
	for _, anchor := range p.anchors {
		missing[anchor.id] = anchor
	}
	m.markerIndex, m.loadedMarkers, m.recentMarkers = index, p.anchors, recent
	// Input handlers from the prior frame still refer to that frame's markers.
	m.markers = make([]chatMinimapAnchor, 0, len(index.Items)+len(missing))
	for _, question := range index.Items {
		anchor, present := missing[question.MessageID]
		row := anchor.row
		if !present {
			row = -1
		}
		m.markers = append(m.markers, chatMinimapAnchor{id: question.MessageID, row: row, ordinal: question.Ordinal, preview: question.Preview})
		delete(missing, question.MessageID)
	}
	// Newly sent prompts can reach the timeline before the index refresh.
	if len(missing) != 0 {
		for _, anchor := range missing {
			m.markers = append(m.markers, anchor)
		}
		slices.SortFunc(m.markers, func(a, b chatMinimapAnchor) int {
			if order := cmp.Compare(a.ordinal, b.ordinal); order != 0 {
				return order
			}
			return cmp.Compare(a.id, b.id)
		})
	}
	m.markerSlots = make(map[string]int, len(p.anchors))
	for i, anchor := range m.markers {
		if anchor.row >= 0 {
			m.markerSlots[anchor.id] = i
		}
	}
	return m.markers
}

func chatMinimapReplies(rows []chatTurnRow) string {
	// Previews display at most 1200 runes, including separators between replies.
	var preview strings.Builder
	remaining := 1200
	appendText := func(text string) {
		for _, r := range text {
			if remaining == 0 {
				break
			}
			preview.WriteRune(r)
			remaining--
		}
	}
	var visit func([]chatTurnRow)
	visit = func(items []chatTurnRow) {
		for _, row := range items {
			if remaining == 0 {
				return
			}
			switch row.kind {
			case "worked":
				visit(row.members)
			case "":
				if row.entry != nil && row.entry.message != nil && row.entry.message.Role == "assistant" && !row.entry.reasoning() {
					if text := strings.TrimSpace(row.entry.message.Content); text != "" {
						if preview.Len() != 0 {
							appendText("\n\n")
						}
						appendText(text)
					}
				}
			}
		}
	}
	visit(rows)
	return preview.String()
}

// A reply keeps its prompt highlighted until the next prompt reaches the top.
func chatMinimapVisibleTurns(anchors []chatMinimapAnchor, top func(int) float64, start, end float64) (first, last int) {
	first = max(0, sort.Search(len(anchors), func(i int) bool { return top(anchors[i].row) > start })-1)
	last = max(first, sort.Search(len(anchors), func(i int) bool { return top(anchors[i].row) >= end })-1)
	return
}

func (d *desktop) chatTimelineMinimap(ctx *n.Context, view *chatView, projection *chatTimelineProjection, count int, width, height, detailsWidth, topPadding float32) {
	m, list, t, tr := &view.minimap, &view.timeline, d.theme, d.tr
	const markerInset = 16
	const maxMarkerWidth = 26
	const railWidth = markerInset + maxMarkerWidth
	const maxRailHeight = 320
	const followInset = 3 * minimapSlot
	const trackTop = 16

	contentWidth := width - detailsWidth
	available := height - trackTop - 16
	if width < 640 || (contentWidth-768)/2+20 < 48 || available < minimapSlot {
		return
	}
	rows, historyRows := projection.rows, projection.historyRows
	anchors := m.minimapMarkers(projection, view.timelineSnapshot())
	loaded := projection.anchors
	if len(anchors) < 4 {
		return
	}
	top := func(row int) float64 { return list.RowsHeight(0, row) }
	total := top(count)
	row, inset, ready := list.ScrollAnchor()
	if !ready || len(loaded) == 0 || total <= float64(height)+1 && len(anchors) == len(loaded) && projection.window == nil {
		return
	}
	scrollTop := max(0, top(row)+inset)
	scrollToOffset := func(target float64) { chatTimelineScrollTo(list, count, height, topPadding, target) }
	if m.jumpID != "" {
		index := -1
		for i, anchor := range loaded {
			if anchor.id == m.jumpID {
				index = i
				break
			}
		}
		progress := float64(ctx.Now().Sub(m.jumpStart)) / float64(250*time.Millisecond)
		switch {
		case index < 0:
			m.jumpID = ""
		case ctx.Preferences().ReduceMotion || progress >= 1:
			list.PreserveRowTop(loaded[index].row, 0)
			m.jumpID = ""
			ctx.AnimationFrame()
		default:
			// Recompute the destination as virtual rows are measured or prepended.
			target := max(0, min(total+float64(topPadding-height), top(loaded[index].row)-float64(topPadding)))
			eased := 1 - math.Pow(1-max(0, progress), 3)
			scrollToOffset(m.jumpFrom + (target-m.jumpFrom)*eased)
			ctx.AnimationFrame()
		}
	}
	messageTop := scrollTop - float64(topPadding)
	firstTurn, lastTurn := chatMinimapVisibleTurns(loaded, top, messageTop, messageTop+float64(height))
	firstMarker, lastMarker := firstTurn, lastTurn
	if m.markerSlots != nil {
		firstMarker, lastMarker = m.markerSlots[loaded[firstTurn].id], m.markerSlots[loaded[lastTurn].id]
	}
	fullHeight := float32(len(anchors) * minimapSlot)
	railHeight := min(fullHeight, available, maxRailHeight)
	railLimit := fullHeight - railHeight
	rail := n.Scroll(ctx.Key("timeline-minimap")).Absolute().Left(0).Top(trackTop + (available-railHeight)/2).
		Width(railWidth).Height(railHeight).Scrollbars(false).Role(n.RoleGroup).Label(tr.ChatTimelineOverview())
	tracked := [2]int{firstMarker, lastMarker}
	// Hover and keyboard focus keep the rail still during independent browsing.
	// A change in the transcript's visible turns takes precedence over stale focus.
	if m.pressed == "" && !m.rail.Scrolling() && (tracked != m.trackedViewport || !rail.Hovered() && !rail.FocusWithin()) {
		start := float32(firstMarker * minimapSlot)
		end := min(start+railHeight, float32((lastMarker+1)*minimapSlot))
		inset := min(float32(followInset), max(0, (railHeight-(end-start))/2))
		m.rail.Y = min(railLimit, max(0, min(start-inset, max(m.rail.Y, end+inset-railHeight))))
		m.trackedViewport = tracked
	}
	rail.TrackScroll(&m.rail)
	selectAnchor := func(index int, animate bool) {
		anchor := anchors[index]
		if anchor.row < 0 {
			if animate {
				d.jumpToChatQuestion(view, anchor.id)
			}
			return
		}
		m.cancelQuestionJump()
		view.sendScroll.interrupted = true
		m.openID, m.jumpID = "", ""
		if animate {
			m.jumpID, m.jumpFrom, m.jumpStart = anchor.id, scrollTop, ctx.Now()
			ctx.AnimationFrame()
		} else {
			list.PreserveRowTop(anchor.row, 0)
		}
	}
	offsetKey := func(event n.InputEvent) bool {
		if event.Kind != n.InputKeyDown || event.Mods != 0 {
			return false
		}
		target := scrollTop
		switch event.Key {
		case n.KeyUp:
			target -= 40
		case n.KeyDown:
			target += 40
		case n.KeyPageUp:
			target -= float64(height) * .9
		case n.KeyPageDown:
			target += float64(height) * .9
		case n.KeyHome:
			target = 0
		case n.KeyEnd:
			target = total
		default:
			return false
		}
		view.sendScroll.interrupted = true
		m.cancelQuestionJump()
		m.openID, m.jumpID = "", ""
		scrollToOffset(target)
		d.maybeLoadNewerChat(view, projection.window, count, event)
		return true
	}
	rail.HandleInput(offsetKey).Children(func() {
		track := n.Box(ctx.Key("track")).Width(railWidth).Height(fullHeight).Shrink(0)
		track.Children(func() {
			if rail.FocusVisible() {
				n.Box(ctx).Absolute().Top(0).Left(0).Width(railWidth).Height(fullHeight).
					Radius(u.RadiusMD).Border(1, t.Tokens.Color("ring")).PassThrough()
			}
			var hover = -1
			if ctx.Preferences().Hover() {
				_, y, over := rail.PointerPosition()
				if over && y+m.rail.Y < fullHeight {
					hover = int((y + m.rail.Y) / minimapSlot)
				}
			}
			// Keep neighboring slots mounted for keyboard traversal. A pressed or
			// focused marker must keep its identity if the rail scrolls past it.
			first := max(0, int(m.rail.Y/minimapSlot)-1)
			end := min(len(anchors), int(math.Ceil(float64((m.rail.Y+railHeight)/minimapSlot)))+1)
			markerMotion := t.Tokens.Animation("motion-base", "easing-standard")
			previewIndex := -1
			var previewMarker n.Element
			markerAt := func(index int) {
				anchor := anchors[index]
				marker := n.ButtonBase(ctx.Key(anchor.id)).Absolute().Top(float32(index * minimapSlot)).
					Left(0).Width(railWidth).Height(minimapSlot).Radius(u.RadiusMD).
					Label(tr.ChatTimelineQuestion(strconv.Itoa(index + 1))).Busy(m.loadingID == anchor.id)
				if m.dragging {
					marker.Cursor(n.CursorGrabbing)
				} else {
					marker.Cursor(n.CursorPointer)
				}
				marker.HandleInput(func(event n.InputEvent) bool {
					switch event.Kind {
					case n.InputPointerDown:
						if event.Button != 0 {
							return false
						}
						m.pressed, m.pressedIndex, m.skipClick = anchor.id, index, ""
						m.cancelQuestionJump()
						m.startX, m.startY = event.X, event.Y
						return true
					case n.InputPointerMove:
						if m.pressed != anchor.id {
							return false
						}
						if !m.dragging && math.Hypot(float64(event.X-m.startX), float64(event.Y-m.startY)) < 4 {
							return true
						}
						m.dragging = true
						y := float32(index*minimapSlot) + event.Y
						railY := y - m.rail.Y
						if railY < minimapSlot {
							m.rail.Y = max(0, m.rail.Y-minimapSlot)
						} else if railY > railHeight-minimapSlot {
							m.rail.Y = min(railLimit, m.rail.Y+minimapSlot)
						}
						target := max(0, min(len(anchors)-1, int((railY+m.rail.Y)/minimapSlot)))
						if m.openID != anchors[target].id {
							selectAnchor(target, false)
							m.openID = anchors[target].id
						}
						return true
					case n.InputPointerUp:
						if m.pressed != anchor.id {
							return false
						}
						if m.dragging || event.Canceled {
							m.skipClick = anchor.id
						}
						if m.dragging && !event.Canceled {
							target := m.openID
							if i := slices.IndexFunc(anchors, func(a chatMinimapAnchor) bool { return a.id == target }); i >= 0 && anchors[i].row < 0 {
								d.jumpToChatQuestion(view, target)
							}
						}
						m.pressed, m.dragging = "", false
						return true
					}
					return offsetKey(event)
				})
				if marker.Clicked() {
					if m.skipClick != anchor.id {
						selectAnchor(index, true)
						m.previewID = ""
					}
					m.skipClick = ""
				}
				focused := marker.FocusVisible()
				if focused && m.focusedID != anchor.id {
					m.focusedID, m.focusedIndex, m.openID = anchor.id, index, anchor.id
					marker.ScrollIntoView()
				} else if !focused && m.focusedID == anchor.id {
					m.focusedID = ""
					if m.openID == anchor.id && hover != index {
						m.openID = ""
					}
				}

				length := float32(6)
				foreground := t.Tokens.Color("foreground")
				color := foreground.Alpha(.18)
				if anchor.row >= loaded[firstTurn].row && anchor.row <= loaded[lastTurn].row {
					color = foreground.Alpha(.6)
				}
				switch {
				case m.loadingID == anchor.id || hover == index || hover < 0 && (focused || m.openID == anchor.id):
					length, color = maxMarkerWidth, foreground
				case hover >= 0:
					switch index - hover {
					case -1, 1:
						length = 20
					case -2, 2:
						length = 14
					case -3, 3:
						length = 10
					}
				}
				marker.Children(func() {
					n.Box(ctx).Absolute().Top(4).Left(markerInset).Width(maxMarkerWidth).Height(2).Clip().PassThrough().Children(func() {
						bar := n.Box(ctx).Size(maxMarkerWidth, 2).Background(color).PassThrough()
						if m.dragging || ctx.Preferences().ReduceMotion {
							bar.Translate(length-maxMarkerWidth, 0)
						} else {
							bar.AnimatePose(n.Pose{X: length - maxMarkerWidth}, markerMotion)
						}
					})
				})

				previewing := m.dragging && m.openID == anchor.id
				if (previewing || !m.dragging && (hover == index || focused)) && m.previewID != anchor.id {
					m.preview = u.HoverCardState{}
					m.previewID = anchor.id
					if !focused && !previewing {
						m.openID = ""
					}
				}
				if m.previewID == anchor.id {
					previewIndex, previewMarker = index, marker
				}
			}
			for i := first; i < end; i++ {
				markerAt(i)
			}
			keepMounted := func(id string, hint *int) {
				if id == "" {
					return
				}
				if *hint >= len(anchors) || *hint < 0 || anchors[*hint].id != id {
					// A prepended page can move the captured question.
					*hint = slices.IndexFunc(anchors, func(a chatMinimapAnchor) bool { return a.id == id })
				}
				if *hint >= 0 && (*hint < first || *hint >= end) {
					markerAt(*hint)
				}
			}
			keepMounted(m.pressed, &m.pressedIndex)
			if m.focusedID != m.pressed {
				keepMounted(m.focusedID, &m.focusedIndex)
			}
			if previewIndex >= 0 {
				index := previewIndex
				anchor := anchors[index]
				previewing := m.dragging && m.openID == anchor.id
				open := m.openID == anchor.id
				t.HoverCard(ctx, &m.preview, previewMarker, &open, u.HoverCardOptions{
					Width: 320, Side: u.SheetRight, SideOffset: 14,
					OpenDelay: 250 * time.Millisecond, CloseDelay: 100 * time.Millisecond,
					Suppressed: m.dragging && !previewing, KeepAnchorFocus: true, KeepOpen: previewing,
					OnOpenChange: func(open bool) {
						if open {
							m.openID = anchor.id
						} else if m.openID == anchor.id {
							m.openID = ""
						}
					},
				}, func(panel n.Element) {
					panel.Gap(4)
					title := anchor.preview
					if anchor.row >= 0 {
						prompt, _, _ := core.ChatUserContent(rows[anchor.row-historyRows].entry.message.Content)
						title = strings.TrimSpace(prompt)
					}
					if title == "" {
						title = tr.ChatTimelineMessageWithoutText()
					}
					n.Text(ctx, title).FillWidth().MaxLines(1).FontWeight(500)
					if anchor.row < 0 {
						return
					}
					end := len(rows)
					if i := sort.Search(len(loaded), func(i int) bool { return loaded[i].row > anchor.row }); i < len(loaded) {
						end = loaded[i].row - historyRows
					}
					reply := chatMinimapReplies(rows[anchor.row-historyRows+1 : end])
					if reply != "" {
						n.Text(ctx, reply).FillWidth().MaxLines(3).TextColor(t.Tokens.Color("muted-foreground"))
					}
				})
			}
		})
	})
}
