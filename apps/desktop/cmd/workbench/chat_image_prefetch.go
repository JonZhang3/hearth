package main

import (
	"slices"
	"time"

	"github.com/yuin/goldmark/v2/ast"
)

const (
	chatImagePrefetchRows  = 32
	chatImagePrefetchLimit = 8
)

// chatMarkdownImageRef is an image on its own line, which sets its row's height.
type chatMarkdownImageRef struct {
	offset int
	href   string
}

// blockImages lists the images on their own lines in source order.
func (content *chatMarkdownContent) blockImages() []chatMarkdownImageRef {
	if content.imagesIndexed {
		return content.images
	}
	content.imagesIndexed = true
	for _, part := range content.parts {
		for node := part.first; node != nil && node != part.stop; node = node.NextSibling() {
			_ = ast.Walk(node, func(node ast.Node, enter bool) (ast.WalkStatus, error) {
				paragraph, ok := node.(*ast.Paragraph)
				if !enter || !ok {
					return ast.WalkContinue, nil
				}
				if image, ok := paragraph.FirstChild().(*ast.Image); ok && paragraph.ChildCount() == 1 {
					if href := image.Destination.Value(part.doc.Bytes); href != "" && len(href) <= 8192 {
						content.images = append(content.images, chatMarkdownImageRef{part.offset + part.doc.Offset(paragraph.Pos()), href})
					}
				}
				return ast.WalkSkipChildren, nil
			})
		}
	}
	return content.images
}

// rowImages lists a row's images, if its reply is parsed.
func (view *chatView) rowImages(row chatTurnRow) []chatMarkdownImageRef {
	if row.markdown != nil {
		return row.markdown.images
	}
	if row.kind != "" || row.entry == nil || row.entry.message == nil {
		return nil
	}
	id := row.entry.message.ID
	if state := view.markdown[id]; state != nil {
		if state.content == nil {
			return nil
		}
		return state.content.blockImages()
	}
	if content := view.markdownNearby[id].content; content != nil {
		return content.blockImages()
	}
	return nil
}

// prefetchChatImages loads the images around the viewport, so their rows have
// their final height before the reader reaches them.
func (d *desktop) prefetchChatImages(view *chatView, g chatTimelineGeometry, rows []chatTurnRow, header int, now time.Time) {
	if !g.ready || g.last < g.first || d.client == nil {
		return
	}
	media := view.chatMedia()
	nearby := &media.nearby
	nearby.mediaFrame++
	nearby.worktree = view.snapshot.Thread.WorktreeID
	available, maxHeight := chatMarkdownImageRoom(d.theme.UIFontSize, max(0, min(view.scroll.layoutWidth, chatColumnMaxWidth)-40))
	pixels := media.imagePixels(d, now, max(available, maxHeight))
	ahead := g.height * chatTimelineAhead
	var wanted []chatMarkdownMediaKey
	resolved := false
	add := func(row int) {
		index := row - header
		if index < 0 || index >= len(rows) {
			return
		}
		images := view.rowImages(rows[index])
		for i := range images {
			if len(wanted) == chatImagePrefetchLimit {
				return
			}
			image := images[i]
			if row <= g.first {
				image = images[len(images)-1-i] // The last is nearest from below.
			}
			if !resolved {
				resolved = true
				nearby.worktreePath = d.chatWorktreePath(nearby.worktree)
				nearby.localImages = d.chatWorktreeIsLocal(nearby.worktree)
			}
			source, local := chatMarkdownImageTarget(image.href, nearby)
			key := chatMarkdownMediaKey{source: source, worktree: nearby.worktree, pixels: pixels, local: local}
			if media.loadsAhead(key) && !slices.Contains(wanted, key) {
				wanted = append(wanted, key)
			}
		}
	}
	// Nearest first, and what is above before what is below.
	for row := g.first; row <= g.last; row++ {
		add(row)
	}
	for distance := 1; distance <= chatImagePrefetchRows && len(wanted) < chatImagePrefetchLimit; distance++ {
		above, below := g.first-distance, g.last+distance
		if above >= 0 && g.list.RowsHeight(above+1, g.first) < ahead {
			add(above)
		}
		if below < g.count && g.list.RowsHeight(g.last+1, below) < ahead {
			add(below)
		}
	}
	// The latest request loads first, so ask for the nearest last, and start
	// only once all are known.
	for _, key := range slices.Backward(wanted) {
		media.want(nearby, key)
	}
	if len(nearby.mediaKeys) != 0 {
		media.dropInterest(nearby, false)
	}
	if len(wanted) != 0 {
		media.start(d)
	}
}
