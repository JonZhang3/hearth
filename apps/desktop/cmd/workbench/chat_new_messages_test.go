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

// The divider stands above the replies that came while the user was in another Chat
// or window, and a reader who was at the end finds it in view. It goes once the user
// writes, and the whole answer to a question is not marked.
func TestNewMessagesDivider(t *testing.T) {
	const at = "2026-01-01T00:00:00Z"
	paragraphs := func(word string, count int) string {
		var text strings.Builder
		for i := range count {
			fmt.Fprintf(&text, "%s %d\n\n", word, i)
		}
		return text.String()
	}
	type step struct {
		away, back    string   // "chat" or "window": what the user leaves and returns to
		role, content string   // a message that arrives, or with "grow", what the last one becomes
		want          string   // the row under the divider in the end, "" for none
		shows, hides  []string // texts in view or out of it
	}
	question := step{role: "user", content: "Question"}
	first := step{role: "assistant", content: "First reply"}
	for name, steps := range map[string][]step{
		"another chat":           {question, first, {away: "chat"}, {role: "assistant", content: "Second reply"}, {back: "chat", want: "message:m2", shows: []string{"First reply", "Second reply"}}},
		"another window":         {question, first, {away: "window"}, {role: "assistant", content: "Second reply"}, {back: "window", want: "message:m2"}},
		"nothing new":            {question, first, {away: "chat"}, {back: "chat"}},
		"stays while reading":    {question, first, {role: "assistant", content: "Second reply"}},
		"answer to a question":   {question, {away: "chat"}, first, {back: "chat"}},
		"next question":          {question, first, question, {away: "chat"}, {role: "assistant", content: "Second reply"}, {back: "chat"}},
		"gone after writing":     {question, first, {away: "chat"}, {role: "assistant", content: "Second reply"}, {back: "chat", want: "message:m2"}, question},
		"gone after leaving":     {question, first, {away: "chat"}, {role: "assistant", content: "Second reply"}, {back: "chat", want: "message:m2"}, {away: "chat"}, {back: "chat"}},
		"stays after the window": {question, first, {away: "chat"}, {role: "assistant", content: "Second reply"}, {back: "chat", want: "message:m2"}, {away: "window"}, {back: "window", want: "message:m2"}},
		"long reply":             {question, first, {away: "chat"}, {role: "assistant", content: paragraphs("Long", 60)}, {back: "chat", want: "message:m2", shows: []string{"Long 0"}, hides: []string{"Long 59"}}},
		"rest of a long reply": {question, {role: "assistant", content: paragraphs("Long", 30)}, {away: "chat"}, {role: "grow", content: paragraphs("Long", 80)},
			{back: "chat", want: fmt.Sprint("message:m1:markdown:", len(paragraphs("Long", 30))), shows: []string{"Long 30"}, hides: []string{"Long 79"}}},
	} {
		t.Run(name, func(t *testing.T) {
			d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
			view := &chatView{worktreeID: "worktree", snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "thread", WorktreeID: "worktree", Status: "idle"}}}
			d.chat.views = map[string]*chatView{"thread": view}
			shown := true
			window := n.NewTester(func(ctx *n.Context) {
				n.Column(ctx).Fill().Children(func() {
					if shown {
						d.chatTimeline(ctx, view, 0, 0, 0)
					}
				})
			}, 800, 600)
			frames := func() {
				for range 30 {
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
			frames()
			for i, step := range steps {
				switch {
				case step.role != "":
					snapshot := *view.snapshot
					snapshot.Messages = append([]c.ChatMessage(nil), snapshot.Messages...)
					if step.role == "grow" {
						snapshot.Messages[len(snapshot.Messages)-1].Content = step.content
					} else {
						snapshot.Messages = append(snapshot.Messages, c.ChatMessage{ID: fmt.Sprint("m", len(snapshot.Messages)), Role: step.role, Content: step.content, CreatedAt: at, Status: "completed"})
					}
					view.snapshot = &snapshot
				case step.away+step.back == "chat":
					shown = step.back != ""
				default:
					window.SetWindowActive(step.back != "")
				}
				frames()
				if i < len(steps)-1 && step.want == "" {
					continue
				}
				got := ""
				for _, row := range view.timelineLayoutProjection().rows {
					if row.startsAt(view.newMessages.divider) {
						got += row.id
					}
				}
				if got != step.want || window.HasText("New") != (step.want != "") {
					t.Errorf("step %d: the divider is above %q, want %q (shown %v)", i, got, step.want, window.HasText("New"))
				}
				for _, text := range step.shows {
					if at, ok := window.Find(text); !ok || at.Y < 0 || at.Y > 600 {
						t.Errorf("step %d: %q is out of view", i, text)
					}
				}
				for _, text := range step.hides {
					if at, ok := window.Find(text); ok && at.Y < 600 {
						t.Errorf("step %d: %q is in view", i, text)
					}
				}
			}
		})
	}
}
