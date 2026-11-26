package main

import (
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
	"github.com/yuin/goldmark/v2/ast"
)

// A streaming reply fades its newest text in, as text arriving in Codex's
// Chat does: each piece of text that arrives is built as its own inline run,
// which fades in over chatStreamFadeDuration from when it came.
//
// It costs no view rebuilds beyond the one that shows a piece: an inline
// run's AnimatePoseFrom fades its glyphs in frames that only paint, and
// splitting a paragraph into runs leaves its shaping and layout as they are.
// Once a piece has faded in, it joins the text around it again.
const chatStreamFadeDuration = 400 * time.Millisecond

type chatStreamArrival struct {
	offset int
	at     time.Time
}

// chatStreamFade is a streaming reply's fade: where each piece of text that
// is still fading in starts, and when it arrived. A reply fades pieces in
// while it has any.
type chatStreamFade struct {
	length   int
	arrivals []chatStreamArrival
	// now is when the build observing the reply began.
	now time.Time
}

// chatFadeRunKey names a fading run: where its piece and this run's part of
// it start, so that its fade goes on as the text after it arrives.
type chatFadeRunKey struct{ piece, run int }

// observe records the text that arrived since the last build while the reply
// streams, and forgets the pieces that have faded in. A reply shown complete
// the first time fades nothing in.
func (f *chatStreamFade) observe(source string, now time.Time, streaming bool) {
	switch {
	case len(source) < f.length:
		*f = chatStreamFade{}
	case len(source) > f.length && streaming:
		f.arrivals = append(f.arrivals, chatStreamArrival{offset: f.length, at: now})
	}
	f.length, f.now = len(source), now
	drop := 0
	for drop < len(f.arrivals) && now.Sub(f.arrivals[drop].at) >= chatStreamFadeDuration {
		drop++
	}
	f.arrivals = f.arrivals[drop:]
}

// piece returns the index of the fading piece holding source offset at, or
// -1 when the text there has faded in.
func (f *chatStreamFade) piece(at int) int {
	i := -1
	for j, a := range f.arrivals {
		if a.offset > at {
			break
		}
		i = j
	}
	return i
}

// markdownFadeText builds a text run that holds fading pieces as one inline
// run for each, fading in from when it arrived, and reports whether it did.
// A run with references or decoded entities, which do not map byte for byte
// to the source, shows at once.
func (d *desktop) markdownFadeText(ctx *n.Context, state *chatMarkdownState, part chatMarkdownPart, node *ast.Text) bool {
	fade := &state.fade
	if len(fade.arrivals) == 0 || node.Value.IsOwned() || len(state.references) != 0 {
		return false
	}
	index := node.Value.Index()
	start, end := part.offset+part.doc.Offset(index.Start), part.offset+part.doc.Offset(index.Stop)
	value := node.Value.Value(part.doc.Bytes)
	if len(value) != end-start || end <= start || fade.piece(end-1) < 0 {
		return false
	}
	for at := start; at < end; {
		i := fade.piece(at)
		next := end
		if i+1 < len(fade.arrivals) {
			next = min(end, fade.arrivals[i+1].offset)
		}
		text := strings.ReplaceAll(value[at-start:next-start], "\x00", "\ufffd")
		if i < 0 {
			n.Text(ctx, text)
		} else {
			run := n.Text(ctx.Key(chatFadeRunKey{fade.arrivals[i].offset, at}), text)
			// A run built for the first time starts where its piece's fade
			// is by now: faded out when the piece just arrived, partly in
			// when closing syntax rebuilds the piece's text in another run.
			age := min(1, float32(fade.now.Sub(fade.arrivals[i].at))/float32(chatStreamFadeDuration))
			run.AnimatePoseFrom(n.Pose{Fade: 1 - n.EaseOut(age)}, n.Pose{},
				n.Animation{Duration: max(time.Millisecond, chatStreamFadeDuration-fade.now.Sub(fade.arrivals[i].at)), Ease: n.EaseOut})
		}
		at = next
	}
	return true
}
