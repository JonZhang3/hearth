package main

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	md "github.com/JonZhang3/hearth/apps/desktop-native/internal/markdown"
	"github.com/JonZhang3/hearth/internal/core"
	n "github.com/egoist/mygo/ui"
	"github.com/yuin/goldmark/v2/ast"
)

// Previously published blocks and the visible suffix must describe the same
// message as a full parse, even when an append changes the meaning of old text.
func TestChatMarkdownStreamingMatchesCompleteMessage(t *testing.T) {
	inputs := []string{
		"第一段 😀\n\nSecond with **emphasis**.\n\nA heading\n---\n\n| a | b |\n| --- | --- |\n| x | y |\n\n\x60\x60\x60go\nstring\n\x60\x60\x60\n\nDone.",
		"Intro\n\nNext\n\n- one\n\n- two\n\nThird\n\n> a quote\n> more lines\n\nLast.",
		"Earlier paragraph\n\nAn unresolved [link][later].\n\n> nested\n\n[later]: https://example.invalid/destination\n\nEnd.",
		"Earlier **markdown**\n\nAn open formula\n\n$$\na + b\n$$\n\nRendered.",
		"Earlier\n\n  leading whitespace\n\nOne more\n\n---\n\nEnd",
	}
	for _, final := range inputs {
		var parser md.Parser
		var previous *chatMarkdownContent
		for end := 0; end <= len(final); end++ {
			if end < len(final) && !utf8.RuneStart(final[end]) {
				continue
			}
			source := final[:end]
			incremental, err := parseChatMarkdownContent(&parser, source, previous, true)
			if err != nil {
				t.Fatal(err)
			}
			full, err := parseChatMarkdownContent(&parser, source, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := markdownContentSignature(incremental), markdownContentSignature(full); !reflect.DeepEqual(got, want) {
				t.Fatalf("append changed message semantics at %q:\n got %v\nwant %v", source, got, want)
			}
			previous = incremental
		}
	}
}

func markdownContentSignature(content *chatMarkdownContent) []string {
	var result []string
	var walk func(chatMarkdownPart, ast.Node)
	walk = func(part chatMarkdownPart, node ast.Node) {
		value := ""
		switch v := node.(type) {
		case *ast.Text:
			value = fmt.Sprintf("%q:%t:%t", v.Value.Value(part.doc.Bytes), v.HardLineBreak(), v.SoftLineBreak())
		case *ast.Link:
			value = v.Destination.Value(part.doc.Bytes)
		case *ast.CodeBlock:
			code, lang := part.doc.Code(v)
			value = lang + ":" + code
		default:
			if formula, _, _, complete, ok := part.doc.Math(node); ok {
				value = fmt.Sprintf("%q:%t", formula, complete)
			}
		}
		at := part.doc.Offset(node.Pos())
		if node.Pos() >= 0 {
			byteOffset := part.offset + at
			utf16Offset := part.utf16Offset + core.UTF16Length(part.doc.Source[:min(len(part.doc.Source), node.Pos())])
			result = append(result, fmt.Sprintf("%v@%d/%d=%s", node.Kind(), byteOffset, utf16Offset, value))
		} else {
			result = append(result, fmt.Sprintf("%v=%s", node.Kind(), value))
		}
		for child := range node.Children() {
			walk(part, child)
		}
	}
	content.blocks(walk)
	return result
}

func TestChatMarkdownViewportReleasePreservesCodeInteraction(t *testing.T) {
	var view chatView
	var parser md.Parser
	now := time.Now()
	state := view.chatMarkdownState("message", now)
	var err error
	state.content, err = parseChatMarkdownContent(&parser, "Visible reply", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	state.wrap[20] = true
	state.scroll[20] = &n.ScrollState{X: 17}
	newFrame := now.Add(time.Millisecond)
	view.chatMarkdownState("message", newFrame)
	view.unmountChatMarkdown("message", state, now)
	if state.disposed || state.content == nil {
		t.Fatal("repositioning the row disposed the currently rendered message")
	}
	view.unmountChatMarkdown("message", state, newFrame)
	if !state.disposed || state.content != nil || len(view.markdown) != 0 {
		t.Fatal("the unmounted message kept its Markdown AST")
	}
	next := view.chatMarkdownState("message", now)
	view.releaseChatMarkdown("message", state)
	if next.disposed || next.content != nil || !next.wrap[20] || next.scroll[20].X != 17 {
		t.Fatal("remount lost code interaction or was disposed by a stale unmount")
	}
}

func TestChatMarkdownKeepsOnlyNearbyRenderData(t *testing.T) {
	var view chatView
	var parser md.Parser
	now := time.Now()
	view.markChatMarkdownViewport(10, 18)
	view.markdownRow = 10
	state := view.chatMarkdownState("nearby", now)
	content, err := parseChatMarkdownContent(&parser, "Message **just above** the viewport.", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	state.content = content
	view.releaseChatMarkdown("nearby", state)
	next := view.chatMarkdownState("nearby", now)
	if next.content != content || !state.disposed {
		t.Fatal("a quick scroll reversal needed to rebuild a settled nearby message")
	}
	view.releaseChatMarkdown("nearby", next)
	view.markChatMarkdownViewport(50, 58)
	if len(view.markdownNearby) != 0 {
		t.Fatal("history outside the new viewport still owned a Markdown AST")
	}
}

func BenchmarkChatMarkdownStreaming(b *testing.B) {
	var message strings.Builder
	var snapshots []string
	for i := range 128 {
		fmt.Fprintf(&message, "Section %d\n\nThe assistant response has **emphasis** and contains plain text that streams in chunks.\n\n", i)
		snapshots = append(snapshots, message.String())
	}
	benchmarkChatMarkdownStream(b, snapshots)
}

func BenchmarkChatMarkdownStreamFragments(b *testing.B) {
	source := strings.Repeat("A paragraph of assistant prose with a **bold phrase**, a soft\nline break and a short instruction.\n\n", 80)
	var snapshots []string
	for end := 31; end <= len(source); end += 31 {
		snapshots = append(snapshots, source[:end])
	}
	benchmarkChatMarkdownStream(b, snapshots)
}

func benchmarkChatMarkdownStream(b *testing.B, snapshots []string) {
	b.Helper()
	var parser md.Parser
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var prior *chatMarkdownContent
		for _, snapshot := range snapshots {
			next, err := parseChatMarkdownContent(&parser, snapshot, prior, true)
			if err != nil {
				b.Fatal(err)
			}
			prior = next
		}
	}
}

func BenchmarkChatMarkdownHistory(b *testing.B) {
	var messages []string
	for i := range 128 {
		messages = append(messages, fmt.Sprintf("Message %d with **bold** and [a reference][target].\n\n[target]: https://example.invalid/path", i))
	}
	var parser md.Parser
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, message := range messages {
			if _, err := parseChatMarkdownContent(&parser, message, nil, false); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// Only a standalone finding may offer file navigation. Quoted examples and
// ambiguous destinations must remain part of the message text.
func TestChatReviewNavigationKeepsTheReportedLocation(t *testing.T) {
	const finding = `::code-comment{title="[P1] Keep the location" body="Read the \"source\"." file="dir/a b.go" start=88 end=90 priority=1}`
	source := strings.Join([]string{finding, finding, "", "```", finding, "```", "", strings.Replace(finding, "start=88", "start=88 start=99", 1)}, "\n")
	var parser md.Parser
	content, err := parseChatMarkdownContent(&parser, source, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	part := content.parts[0]
	group := part.reviews[part.first]
	if len(part.reviews) != 1 || len(group) != 2 {
		t.Fatalf("unexpected navigable findings: %+v", part.reviews)
	}
	want := chatReviewComment{title: "Keep the location", body: `Read the "source".`, file: "dir/a b.go", start: 88, end: 90, priority: "P1"}
	for _, c := range group {
		if c != want {
			t.Fatalf("navigation or text changed: %+v", c)
		}
	}
}
