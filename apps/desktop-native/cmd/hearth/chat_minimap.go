package main

import (
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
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
	highlightID                string
	highlightStart             time.Time
	jumpID                     string
	jumpFrom                   float64
	jumpStart                  time.Time
}

type chatMinimapAnchor struct {
	id  string
	row int
}

func chatMinimapAnchors(rows []chatTurnRow, historyRows int) []chatMinimapAnchor {
	anchors := []chatMinimapAnchor{}
	for i, row := range rows {
		if row.kind == "" && row.entry != nil && row.entry.message != nil && row.entry.message.Role == "user" {
			anchors = append(anchors, chatMinimapAnchor{id: row.id, row: i + historyRows})
		}
	}
	return anchors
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

// Each question gets the same space; rows within that turn divide its slot
// equally. Use the virtual list's heights, including estimates for unseen rows.
func chatMinimapPosition(anchors []chatMinimapAnchor, count int, top func(int) float64, offset float64) float32 {
	if offset <= 0 {
		return 0
	}
	if offset >= top(count) {
		return float32(len(anchors) * minimapSlot)
	}
	row := sort.Search(count, func(i int) bool { return top(i+1) > offset })
	turn := max(0, sort.Search(len(anchors), func(i int) bool { return anchors[i].row > row })-1)
	first, end := anchors[turn].row, count
	if turn == 0 {
		first = 0
	}
	if turn+1 < len(anchors) {
		end = anchors[turn+1].row
	}
	fraction := (offset - top(row)) / max(1, top(row+1)-top(row))
	return float32(float64(turn)+(float64(row-first)+fraction)/float64(end-first)) * minimapSlot
}

func (m *chatMinimapState) highlight(ctx *n.Context, surface n.Element, id string, row int, list *n.ListState, color n.Color) {
	if m.highlightID != id {
		return
	}
	if m.highlightStart.IsZero() {
		first, last := list.Visible()
		if row < first || row > last {
			return
		}
		m.highlightStart = ctx.Now()
	}
	start := m.highlightStart
	const duration = 800 * time.Millisecond
	if ctx.Now().Sub(start) >= duration {
		m.highlightID = ""
		return
	}
	reduced := ctx.Preferences().ReduceMotion
	surface.Draw(func(p *n.Painter, bounds n.Rect) {
		elapsed := p.Now().Sub(start)
		if elapsed >= duration {
			return
		}
		alpha := float32(1)
		if reduced {
			p.After(duration - elapsed)
		} else {
			alpha -= float32(elapsed) / float32(duration)
			p.AnimationFrameRate(60)
		}
		p.Fill(bounds, color.Alpha(alpha), 0)
	})
}

func (d *desktop) chatTimelineMinimap(ctx *n.Context, view *chatView, projection *chatTimelineProjection, width, height, detailsWidth float32) {
	m, list, t, tr := &view.minimap, &view.timeline, d.theme, d.tr
	const railWidth = 36
	const trackTop = 16

	contentWidth := width - detailsWidth
	available := height - trackTop - 16
	if width < 640 || (contentWidth-768)/2+20 < 48 || available < minimapSlot {
		return
	}
	rows, historyRows := projection.rows, projection.historyRows
	if projection.anchors == nil {
		projection.anchors = chatMinimapAnchors(rows, historyRows)
	}
	anchors := projection.anchors
	if len(anchors) < 4 {
		return
	}
	count := len(rows) + historyRows + 1 // Includes the send positioning spacer.
	top := func(row int) float64 { return list.RowsHeight(0, row) }
	total := top(count)
	row, inset, ready := list.ScrollAnchor()
	if !ready || total <= float64(height)+1 {
		return
	}
	scrollTop := max(0, top(row)+inset)
	scrollToOffset := func(target float64) {
		target = max(0, min(total-float64(height), target))
		next := min(count-1, sort.Search(count, func(i int) bool { return top(i+1) > target }))
		list.PreserveRowTop(next, top(next)-target)
	}
	if m.jumpID != "" {
		index := -1
		for i, anchor := range anchors {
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
			list.PreserveRowTop(anchors[index].row, 0)
			m.highlightID, m.highlightStart = m.jumpID, time.Time{}
			m.jumpID = ""
			ctx.AnimationFrame()
		default:
			// Recompute the destination as virtual rows are measured or prepended.
			target := min(total-float64(height), top(anchors[index].row))
			eased := 1 - math.Pow(1-max(0, progress), 3)
			scrollToOffset(m.jumpFrom + (target-m.jumpFrom)*eased)
			ctx.AnimationFrame()
		}
	}
	visibleStart := chatMinimapPosition(anchors, count, top, scrollTop)
	visibleEnd := chatMinimapPosition(anchors, count, top, scrollTop+float64(height))
	fullHeight := float32(len(anchors) * minimapSlot)
	railHeight := min(fullHeight, available)
	railLimit := fullHeight - railHeight
	rail := n.Scroll(ctx.Key("timeline-minimap")).Absolute().Left(0).Top(trackTop + (available-railHeight)/2).
		Width(railWidth).Height(railHeight).Scrollbars(false).Role(n.RoleGroup).Label(tr.ChatTimelineOverview())
	hoverOpacity := float32(.6)
	if rail.Hovered() || rail.FocusWithin() || m.dragging {
		hoverOpacity = 1
	} else {
		firstVisible := min(fullHeight-minimapSlot, float32(int(visibleStart/minimapSlot)*minimapSlot))
		m.rail.Y = min(railLimit, max(0, min(firstVisible, max(m.rail.Y, firstVisible+minimapSlot-railHeight))))
	}
	rail.AnimatePose(n.Pose{Fade: 1 - hoverOpacity}, n.Animation{Duration: 150 * time.Millisecond}).TrackScroll(&m.rail)
	selectAnchor := func(index int, flash bool) {
		view.sendScroll.interrupted = true
		m.openID, m.highlightID, m.jumpID = "", "", ""
		if flash {
			m.jumpID, m.jumpFrom, m.jumpStart = anchors[index].id, scrollTop, ctx.Now()
			ctx.AnimationFrame()
		} else {
			list.PreserveRowTop(anchors[index].row, 0)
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
		m.openID, m.highlightID, m.jumpID = "", "", ""
		scrollToOffset(target)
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
			previewIndex := -1
			var previewMarker n.Element
			markerAt := func(index int) {
				anchor := anchors[index]
				marker := n.ButtonBase(ctx.Key(anchor.id)).Absolute().Top(float32(index * minimapSlot)).
					Left(0).Width(railWidth).Height(minimapSlot).Radius(u.RadiusMD).
					Label(tr.ChatTimelineLoadedQuestion(strconv.Itoa(index + 1)))
				if m.dragging {
					marker.Cursor(n.CursorGrabbing)
				} else {
					marker.Cursor(n.CursorGrab)
				}
				marker.HandleInput(func(event n.InputEvent) bool {
					switch event.Kind {
					case n.InputPointerDown:
						if event.Button != 0 {
							return false
						}
						m.pressed, m.pressedIndex, m.skipClick = anchor.id, index, ""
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
				color := t.Tokens.Color("faint-foreground")
				slot := float32(index * minimapSlot)
				if slot+minimapSlot > visibleStart && slot < visibleEnd {
					color = t.Tokens.Color("muted-foreground")
				}
				switch {
				case hover == index || focused || m.openID == anchor.id:
					length, color = 26, t.Tokens.Color("foreground")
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
					n.Box(ctx).Absolute().Top(4).Left(10).Width(26).Height(2).Clip().PassThrough().Children(func() {
						bar := n.Box(ctx).Size(26, 2).Background(color).PassThrough()
						if m.dragging {
							bar.Translate(length-26, 0)
						} else {
							bar.AnimatePose(n.Pose{X: length - 26}, n.Animation{Duration: 150 * time.Millisecond, Ease: n.CubicBezier(.16, 1, .3, 1)})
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
					prompt, _, _ := core.ChatUserContent(rows[anchor.row-historyRows].entry.message.Content)
					title := strings.TrimSpace(prompt)
					if title == "" {
						title = tr.ChatTimelineMessageWithoutText()
					}
					n.Text(ctx, title).FillWidth().MaxLines(1).FontWeight(500)
					end := len(rows)
					if index+1 < len(anchors) {
						end = anchors[index+1].row - historyRows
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
