package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

// Sending a message lands it in the transcript, whatever its Markdown: while
// its copy flies, the message is built twice in one window, which must not end
// the app. A pasted block reaches the Provider whole and shows apart from what
// was typed.
func TestSentMessageLands(t *testing.T) {
	const code = "Intro\n\n```go\nfmt.Println(1)\n```\n\n    indented code\n\n|a|b|\n|-|-|\n|1|2|"
	long := code + strings.Repeat("\n\nMore words to collapse the message.", 40) + "\n\nLast words."
	paste := func(text string) json.RawMessage {
		return withComposerPastes(nil, []composerPaste{{ID: "paste", Text: text}})
	}
	for _, test := range []struct {
		name, typed string
		document    json.RawMessage
	}{
		{"code", code, nil},
		{"long", long, nil},
		{"pasted", "typed words", paste(long)},
		{"only pasted", "", paste(long)},
	} {
		for _, first := range []bool{true, false} {
			const at = "2026-01-01T00:00:00Z"
			body, document := composerSubmissionText(test.typed, test.document)
			if pasted := test.document != nil; pasted && !strings.HasSuffix(body, long) {
				t.Fatalf("%s: the Provider is not sent the whole block", test.name)
			}
			snapshot := func(sent bool) *c.ChatThreadSnapshot {
				s := &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "thread", WorktreeID: "worktree", Status: "idle"}}
				if !first {
					s.Messages = append(s.Messages, c.ChatMessage{ID: "earlier", Role: "assistant", Content: "Earlier", CreatedAt: at, Status: "completed"})
				}
				if sent {
					s.Messages = append(s.Messages, c.ChatMessage{ID: "sent", Role: "user", Content: body, Document: document, CreatedAt: at, Status: "completed"})
				}
				return s
			}
			d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
			view := &chatView{worktreeID: "worktree", snapshot: snapshot(false)}
			d.chat.views = map[string]*chatView{"thread": view}
			window := n.NewTester(func(ctx *n.Context) {
				frame := n.Column(ctx).Fill()
				frame.Children(func() {
					if !view.emptyTimeline() {
						d.chatTimeline(ctx, view, 0, 120, 20)
					}
					d.chatSendCopy(ctx, view, frame)
				})
			}, 1000, 800)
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
							state.content, state.parsed, state.parsedDocument, state.busy = content, state.wanted, state.document, false
						}
					}
					window.Advance(16 * time.Millisecond)
				}
			}
			frames(5)
			view.composerGutter, view.composerHeight, view.composerChrome, view.composerLine = 20, 120, 60, 24
			view.composerBox = n.Rect{X: 120, Y: 660, W: 760, H: 120}
			view.composerText = n.Rect{X: 160, Y: 700, W: 680, H: 24}
			view.beforeSend, view.pendingSendID = view.snapshot, "sent"
			d.launchSendFlight(view, "sent", body, document, false)
			if view.flight == nil {
				t.Fatalf("%s: the message does not fly", test.name)
			}
			frames(4)
			view.snapshot = snapshot(true)
			view.settleSendTimeline(view.snapshot)
			frames(24)
			// The Runtime's snapshot settles by the wall clock, which the
			// window's frames have run ahead of.
			time.Sleep(time.Until(window.Now()))
			frames(30)
			if view.flight != nil || view.beforeSend != nil {
				t.Errorf("%s, first %v: the message has not landed", test.name, first)
			}
			if test.typed != "" && !window.HasText(strings.SplitN(test.typed, "\n", 2)[0]) {
				t.Errorf("%s, first %v: the message does not show", test.name, first)
			}
			if test.document != nil {
				if p, ok := view.sentPaste("paste"); !ok || p.Text != long {
					t.Errorf("%s: the block does not open as it was sent", test.name)
				}
				if window.HasText("Last words.") {
					t.Errorf("%s: the block shows expanded", test.name)
				}
			}
		}
	}
}

// Editing what was typed leaves a pasted block exactly as it was sent: the
// rich editor, which rewrites Markdown, never holds it.
func TestMessageEditKeepsPastedBlock(t *testing.T) {
	const block = "\tfunc x() {\n\t\ty\n\t}\n\n* one\n* two\n\n\nend"
	content, document := composerSubmissionText("typed", withComposerPastes(nil, []composerPaste{{ID: "paste", Text: block}}))
	state := messageEditState{draft: c.ChatMessageEditDraft{MessageID: "sent", Content: content, Document: document}}
	sent := state.typed()
	state.editor.load(sent.body, sent.typed)
	body, raw := composerEditorSnapshot(state.editor.doc.Text().Insert(0, richtext.NewText("Re")), sent.body, sent.typed)
	state.draft.Content, state.draft.Document = joinSentText(body, raw, sent.pastes)
	edited := state.typed()
	if edited.body != "Retyped" || len(edited.pastes) != 1 || edited.pastes[0].Text != block || !strings.HasSuffix(state.draft.Content, block) {
		t.Fatalf("typed %q, blocks %+v", edited.body, edited.pastes)
	}
}
