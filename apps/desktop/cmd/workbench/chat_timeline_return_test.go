package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// A reader who leaves a Chat, as for a file, returns to the passage they left,
// though its parsed replies were released. A reply rewritten meanwhile copies
// as its new text, never the one from before.
func TestChatReturnsToTheReadersPlace(t *testing.T) {
	reply := func(word string) string {
		var text strings.Builder
		for i := range 60 {
			fmt.Fprintf(&text, "%s %d with **some** words.\n\n", word, i)
		}
		return text.String()
	}
	for _, rewritten := range []bool{false, true} {
		const at = "2026-01-01T00:00:00Z"
		snapshot := func(last string) *c.ChatThreadSnapshot {
			s := &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "thread", WorktreeID: "worktree", Status: "idle"}}
			for i, text := range []string{reply("Earlier"), last} {
				s.Messages = append(s.Messages,
					c.ChatMessage{ID: fmt.Sprint("question", i), Role: "user", Content: "Question", CreatedAt: at, Status: "completed"},
					c.ChatMessage{ID: fmt.Sprint("reply", i), Role: "assistant", Content: text, CreatedAt: at, Status: "completed"})
			}
			return s
		}
		d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
		view := &chatView{worktreeID: "worktree", snapshot: snapshot(reply("Paragraph"))}
		d.chat.views = map[string]*chatView{"thread": view}
		shown := true
		window := n.NewTester(func(ctx *n.Context) {
			n.Column(ctx).Fill().Children(func() {
				if shown {
					d.chatTimeline(ctx, view, 0, 0, 0)
				}
			})
		}, 800, 600)
		frames := func(count int) {
			for range count {
				window.Frame()
				// Deliver parses as the main thread would, after the frame.
				for _, state := range view.markdown {
					if state.parsed != state.wanted {
						content, err := parseChatMarkdownContent(&d.chat.parser, state.wanted, nil, false)
						if err != nil {
							t.Fatal(err)
						}
						state.content, state.parsed, state.busy = content, state.wanted, false
					}
				}
				window.Advance(20 * time.Millisecond)
			}
		}
		place := func() string {
			row, inset, _ := view.timeline.ScrollAnchor()
			return fmt.Sprintf("%s+%.0f", view.scroll.layoutRows[row-view.scroll.layoutHeader].id, inset)
		}
		frames(40)
		for range 4 {
			window.Scroll(400, 300, 0, -200)
			frames(15)
		}
		before := place()
		if !strings.Contains(before, ":markdown:") || view.timeline.AtEnd() {
			t.Fatalf("the reader is not inside a long reply: %s", before)
		}
		shown = false
		frames(10)
		if len(view.markdown) != 0 {
			t.Fatal("a Chat out of view kept its parsed replies")
		}
		if rewritten {
			view.snapshot = snapshot(reply("Rewritten"))
		}
		shown = true
		window.Frame()
		if rewritten {
			for i := range view.scroll.layoutRows {
				if text := view.timeline.CopyText(i + view.scroll.layoutHeader); strings.Contains(text, "Paragraph") {
					t.Fatalf("copies a reply from before it was rewritten: %.40q", text)
				}
			}
			continue
		}
		if got := place(); got != before {
			t.Errorf("returned to %s, left at %s", got, before)
		}
		frames(40)
		if got := place(); got != before {
			t.Errorf("settled at %s, left at %s", got, before)
		}
	}
}

// A Chat that runs on its SSH host still shows as one, with its earlier
// history, when an update arrives while it is being opened.
func TestChatUpdatedWhileOpeningKeepsItsHost(t *testing.T) {
	d := &desktop{}
	d.chat.views = map[string]*chatView{}
	release := d.awaitOpenedChat("thread", "worktree")
	view := d.chat.views["thread"]
	thread := c.ChatThread{ID: "thread", WorktreeID: "worktree", Status: "running"}
	d.applyChatWindowEvent(c.RuntimeEvent{ChatUpdated: &c.ChatUpdatedEvent{ThreadID: "thread", WorktreeID: "worktree", Sequence: 5, Thread: thread}})
	view.loading = true // Stands in for the read that catches up.
	d.acceptOpenedChat(&c.ChatThreadSnapshot{Thread: thread, SnapshotSequence: 4, Execution: c.ChatExecutionHostRun, Page: &c.ChatPage{HasMore: true}})
	release()
	if s := d.chat.views["thread"].snapshot; s == nil || s.Execution != c.ChatExecutionHostRun || s.Page == nil || !s.Page.HasMore {
		t.Fatalf("the opened Chat lost its host or earlier history: %+v", s)
	}
}
