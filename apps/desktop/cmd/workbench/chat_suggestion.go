package main

import (
	"context"
	"slices"
	"sort"

	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// chatSuggestionState holds what the Runtime suggests the user sends after a
// Turn. It shows in the empty Composer and becomes the draft only when the user
// takes it.
type chatSuggestionState struct {
	turn    string
	text    string
	asked   bool
	pending *c.ChatSuggestionInput
	// The text as it fits the Composer, where its key goes and the lines both take.
	fitted string
	key    n.Point
	lines  int
	fit    chatSuggestionFit
}

type chatSuggestionFit struct {
	text        string
	font        string
	size, width float32
}

// follow drops what no longer follows the conversation in snapshot.
func (s *chatSuggestionState) follow(snapshot *c.ChatThreadSnapshot) {
	turn := ""
	if latest := snapshot.Thread.LatestTurn; latest != nil && latest.State == "done" {
		turn = latest.TurnID
	}
	if s.turn != turn {
		*s = chatSuggestionState{turn: turn}
	}
	if slices.ContainsFunc(snapshot.Activities, func(a c.ChatActivity) bool { return a.Kind == "compaction" && a.Status == "running" }) {
		// The Turn's context is being rewritten, and it gets no other suggestion.
		*s = chatSuggestionState{turn: turn, asked: true}
	}
}

// takesSuggestion tells whether the Chat waits for nothing but a new message.
func (view *chatView) takesSuggestion() bool {
	thread := &view.snapshot.Thread
	return view.suggestion.turn != "" && !view.unbound && !view.agentTranscript && !view.snapshot.Execution.TranscriptOnly() &&
		!thread.IsSideChat() && thread.CreatedBy != "agent" && thread.Status != "running" &&
		(thread.MessageQueue == nil || len(thread.MessageQueue.Items) == 0) &&
		view.snapshot.ActivePlan == nil && len(thread.PendingPlanRequest) == 0 &&
		!slices.ContainsFunc(view.snapshot.PendingInteractions, func(a c.ChatActivity) bool { return a.Status == "pending" }) &&
		!composerSubmitBlocked(view)
}

// composerSuggestion returns what the empty Composer suggests, asking for it
// the first time the Chat shows after its Turn.
func (d *desktop) composerSuggestion(view *chatView) string {
	if settings := d.settings.providers.settings; settings != nil && !settings.PromptSuggestions || !view.takesSuggestion() {
		return ""
	}
	s := &view.suggestion
	if !s.asked && d.client != nil {
		s.asked = true
		input := &c.ChatSuggestionInput{ThreadID: view.snapshot.Thread.ID, TurnID: s.turn}
		s.pending = input
		go func() {
			var suggestion c.ChatSuggestion
			err := d.client.Request(context.Background(), c.ChatSuggestionMethod, input, &suggestion)
			mygo.RunOnMain(func() {
				if view.suggestion.pending != input {
					return
				}
				view.suggestion.pending = nil
				if err == nil && suggestion.Text != "" {
					view.suggestion.text = suggestion.Text
					d.window.Invalidate()
				}
			})
		}()
	}
	return s.text
}

// dismissSuggestion gives up a suggestion still being written, once the user
// writes the message instead.
func (d *desktop) dismissSuggestion(view *chatView) {
	input := view.suggestion.pending
	if input == nil {
		return
	}
	view.suggestion.pending = nil
	go func() {
		_ = d.client.Request(context.Background(), c.ChatSuggestionCancelMethod, input, nil)
	}()
}

// suggestionKeyGap separates the suggestion from the key that takes it, and
// suggestionLines is how far a long one grows the empty Composer.
const (
	suggestionKeyGap = 8
	suggestionLines  = 4
)

// suggestionKey names the Tab key as keyboards of this platform print it.
func suggestionKey() string {
	if shortcuts.Current() == shortcuts.Darwin {
		return "⇥"
	}
	return "Tab"
}

// fitComposer wraps the suggestion as the Composer's placeholder does and
// shortens one that takes too many lines. Its key follows as a last word would.
func (s *chatSuggestionState) fitComposer(ctx *n.Context, t *u.Theme, width float32) string {
	fit := chatSuggestionFit{text: s.text, font: t.UIFont, size: t.UIFontSize, width: width}
	if s.fit == fit {
		return s.fitted
	}
	s.fit, s.fitted, s.key, s.lines = fit, s.text, n.Point{}, 1
	if width <= 0 {
		return s.fitted // Not laid out yet.
	}
	key, _ := ctx.MeasureText(0, n.Span{Text: suggestionKey(), Font: t.UIFont, Size: t.CaptionFontSize(), Weight: 500})
	room := width - max(22, key+10) // A key drawn as an icon is 22 wide.
	font := n.Font{Family: t.UIFont, Size: t.UIFontSize, LineHeight: composerLineHeight}
	place := func(text string) (n.Point, int) {
		lines := n.ShapeRichTextWith([]n.Span{{Text: text}}, font, n.TextShape{Width: width}).Lines()
		last := lines[len(lines)-1].Rect
		if x := last.X + last.W + suggestionKeyGap; x <= room {
			return n.Point{X: x, Y: last.Y}, len(lines)
		}
		return n.Point{Y: last.Y + last.H}, len(lines) + 1
	}
	s.key, s.lines = place(s.text)
	if s.lines > suggestionLines {
		runes := []rune(s.text)
		over := sort.Search(len(runes), func(i int) bool {
			_, lines := place(string(runes[:i+1]) + "…")
			return lines > suggestionLines
		})
		s.fitted = string(runes[:over]) + "…"
		s.key, s.lines = place(s.fitted)
	}
	return s.fitted
}

// composerSuggestionKey shows the key that takes the suggestion at its end.
// Like the suggestion, it gives way to text an input method composes, which
// moves the caret before the draft has any.
func (d *desktop) composerSuggestionKey(ctx *n.Context, view *chatView, line float32) {
	s := &view.suggestion
	if caret, ok := view.composerRich.editor.doc.CaretRect(); ok && caret.X > 1 {
		return
	}
	n.Row(ctx.Key("composer-suggestion")).Absolute().Top(s.key.Y).Left(s.key.X).Height(line).AlignItems(n.Center).
		PassThrough().Label(d.tr.ChatSuggestionHint(s.text)).Children(func() {
		d.theme.Kbd(ctx, suggestionKey(), false).AccessHidden(true)
	})
}
