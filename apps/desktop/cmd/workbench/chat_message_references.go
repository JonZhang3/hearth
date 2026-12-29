package main

import (
	"cmp"
	"context"
	"encoding/json"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	md "github.com/JonZhang3/hearth/apps/desktop/internal/markdown"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/yuin/goldmark/v2/ast"
)

func chatInlineContextIDs(content string, raw json.RawMessage) map[string]bool {
	ids := map[string]bool{}
	for _, span := range core.ReadChatDocument(content, raw).Inline {
		if span.ContextID != "" {
			ids[span.ContextID] = true
		}
	}
	return ids
}

type chatMarkdownReference struct {
	start, end int
	skill      string
	context    *c.ChatFileContext
}

// named reports whether the label is free text, as the title of a Chat is, and
// not a path or a skill's name.
func (ref *chatMarkdownReference) named() bool {
	return ref.context != nil && ref.context.Named()
}

// maskMarkdown replaces every character with a letter of the same length in
// UTF-8 and UTF-16, so that text means nothing to Markdown while offsets stay.
func maskMarkdown(text string) string {
	return strings.Map(func(r rune) rune {
		switch utf8.RuneLen(r) {
		case 1:
			return 'x'
		case 2:
			return 'é'
		case 4:
			return '𝑥'
		}
		return '中'
	}, text)
}

// parseReferencedMarkdown parses a message with its references. Titles of Chats
// and names of accounts are free text, in which a pair of backticks or stars
// would otherwise take the reference apart. Paths and skills keep their rules.
func parseReferencedMarkdown(parser *md.Parser, source string, raw json.RawMessage, prior *chatMarkdownContent, streaming bool) (*chatMarkdownContent, []chatMarkdownReference, error) {
	references := markdownReferences(source, raw)
	var masked strings.Builder
	last := 0
	for i := range references {
		if ref := &references[i]; ref.named() {
			masked.WriteString(source[last:ref.start])
			masked.WriteString(maskMarkdown(source[ref.start:ref.end]))
			last = ref.end
		}
	}
	if last == 0 {
		content, err := parseChatMarkdownContent(parser, source, prior, streaming)
		return content, references, err
	}
	masked.WriteString(source[last:])
	content, err := parseChatMarkdownContent(parser, masked.String(), nil, false)
	if content != nil {
		content.source, content.safeAppend = source, false
	}
	return content, references, err
}

func markdownReferences(source string, raw json.RawMessage) []chatMarkdownReference {
	if len(raw) == 0 {
		return nil
	}
	doc := core.ReadChatDocument(source, raw)
	if len(doc.Inline) == 0 {
		return nil
	}
	refs := make([]chatMarkdownReference, 0, len(doc.Inline))
	at, units := 0, 0
	offset := func(target int) int {
		for units < target && at < len(source) {
			r, size := utf8.DecodeRuneInString(source[at:])
			at += size
			units++
			if r > 0xffff {
				units++
			}
		}
		return at
	}
	for _, span := range doc.Inline {
		start, end := offset(span.Start), offset(span.End)
		refs = append(refs, chatMarkdownReference{start, end, span.Invocation, doc.Context(span.ContextID)})
	}
	return refs
}

// Walk only a parsed text node. Links, code and image labels never call this path.
func markdownTextParts(part chatMarkdownPart, node *ast.Text, refs []chatMarkdownReference, emit func(string, *chatMarkdownReference)) {
	value := node.Value.Value(part.doc.Bytes)
	if len(refs) == 0 || node.Value.IsOwned() {
		emit(value, nil)
		return
	}
	index := node.Value.Index()
	start, end := part.offset+part.doc.Offset(index.Start), part.offset+part.doc.Offset(index.Stop)
	i := sort.Search(len(refs), func(i int) bool { return refs[i].end > start })
	cursor := 0
	for ; i < len(refs) && refs[i].start < end; i++ {
		ref := &refs[i]
		if ref.start < start || ref.end > end {
			continue
		}
		left, right := ref.start-start, ref.end-start
		if index.Stop-index.Start != len(value) {
			left = len(node.Value.WithStop(index.Start + left).Value(part.doc.Bytes))
			right = len(node.Value.WithStop(index.Start + right).Value(part.doc.Bytes))
		}
		if left < cursor || right > len(value) || left >= right {
			continue
		}
		token := "/" + ref.skill
		if ref.context != nil {
			token = "@" + ref.context.Label
		}
		parsed := token
		if ref.named() {
			parsed = maskMarkdown(token)
		}
		if value[left:right] != parsed {
			continue
		}
		if left > cursor {
			emit(value[cursor:left], nil)
		}
		emit(token, ref)
		cursor = right
	}
	if cursor < len(value) {
		emit(value[cursor:], nil)
	}
}

func (d *desktop) markdownText(ctx *n.Context, state *chatMarkdownState, part chatMarkdownPart, node *ast.Text) {
	markdownTextParts(part, node, state.references, func(value string, ref *chatMarkdownReference) {
		if ref == nil {
			if value != "" {
				n.Text(ctx, strings.ReplaceAll(value, "\x00", "\ufffd"))
			}
			return
		}
		if ref.named() {
			switch ref.context.Kind {
			case c.ChatContextPlugin:
				d.chatInlinePlugin(ctx, state, ref.context)
			case c.ChatContextAgent:
				d.chatInlineAgent(ctx, state, ref.context)
			default:
				d.chatInlineChat(ctx, state, ref.context)
			}
			return
		}
		if ref.context != nil {
			file := ref.context
			if file.Kind == "file" {
				if target, ok := resolveChatPath(cmp.Or(file.Path, file.Label), state.worktreePath, false); ok {
					label := path.Base(file.Label)
					d.chatInlineFile(ctx, state, label, target, true, file.PathKind == "directory" || strings.HasSuffix(file.Label, "/"))
					return
				}
			}
			n.Text(ctx, file.Label).Font(d.theme.UIMonospaceFont).TextColor(d.theme.Tokens.Color("primary-text"))
			return
		}
		t := d.theme
		token := d.composerInlineObject(ref.skill, composerSkillIcon(ref.skill), nil, t.Tokens.Color("user-bubble-foreground"), 30*t.UIFontSize*.6, t.Tokens.Color("user-bubble-chip"))
		n.RichText(ctx, n.Span{Text: "\uFFFC", ObjectWidth: token.Width, ObjectHeight: token.Height - token.Descent, ObjectDescent: token.Descent}).
			Label(ref.skill).DrawObjects(func(p *n.Painter, _ int, r n.Rect) { token.Draw(p, r, r.Y+r.H-token.Descent) })
	})
}

// chatReferenceState is what is known of the Chat a sent message references.
type chatReferenceState struct {
	known bool
	chat  *c.ChatReferenceMatch // nil once the Chat was archived or deleted
}

// chatReferenceState looks up a referenced Chat, which the person can archive or
// delete at any time. A mounted reference looks again as the window rebuilds.
func (d *desktop) chatReferenceState(owner n.Element, thread string) chatReferenceState {
	type check struct {
		at      time.Time
		running bool
	}
	state := n.Local(owner, "chat-reference", func() check { return check{} })
	if d.client != nil && !state.running && time.Since(state.at) > attachmentSourceCheck {
		state.running = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			var chat *c.ChatReferenceMatch
			err := d.client.Request(ctx, c.ChatReferenceStateMethod, map[string]string{"threadId": thread}, &chat)
			mygo.RunOnMain(func() {
				state.running, state.at = false, time.Now()
				if err != nil {
					return
				}
				previous := d.chat.references[thread]
				if d.chat.references == nil {
					d.chat.references = map[string]chatReferenceState{}
				}
				d.chat.references[thread] = chatReferenceState{known: true, chat: chat}
				if d.window != nil && (!previous.known || (previous.chat == nil) != (chat == nil)) {
					d.window.Invalidate()
				}
			})
		}()
	}
	return d.chat.references[thread]
}

// chatInlineChat draws a reference to another Chat in a sent message. Clicking it
// opens that Chat; one that is gone is dimmed and does nothing.
func (d *desktop) chatInlineChat(ctx *n.Context, state *chatMarkdownState, reference *c.ChatFileContext) {
	t := d.theme
	link := n.Text(ctx, "").Role(n.RoleLink).Label(reference.Label)
	source := d.chatReferenceState(link, reference.ThreadID)
	surface, foreground, icon := t.Tokens.Color("secondary"), t.Tokens.Color("foreground"), t.Tokens.Color("muted-foreground")
	if state.bubble {
		surface, foreground = t.Tokens.Color("user-bubble-chip"), t.Tokens.Color("user-bubble-foreground")
	}
	if source.known && source.chat == nil {
		foreground, icon = t.Tokens.Color("faint-foreground"), t.Tokens.Color("faint-foreground")
		link.AccessDisabled(true).Cursor(n.CursorDefault)
		t.Tooltip(ctx, link, d.tr.ChatReferenceUnavailable())
	} else {
		link.Focusable().Cursor(t.ActionCursor(false)).FocusRingColor(t.Tokens.Color("ring"))
		if link.Hovered() || link.FocusVisible() {
			surface = surface.MixOklab(foreground, .06)
		}
		t.Tooltip(ctx, link, reference.Label)
	}
	d.chatInlinePill(ctx, link, d.composerPill(reference.Label, "", icons.Get(chatReferenceIcon, false), surface, foreground, icon, 300))
	if link.Clicked() && source.chat != nil {
		d.openSidebarChat(c.ChatSummary{Kind: "chat", ThreadID: source.chat.ThreadID, WorktreeID: source.chat.WorktreeID})
	}
}

// chatInlinePlugin draws a plugin the user picked for a sent message. Clicking it
// opens the plugin's page.
func (d *desktop) chatInlinePlugin(ctx *n.Context, state *chatMarkdownState, reference *c.ChatFileContext) {
	t := d.theme
	link := n.Text(ctx, "").Role(n.RoleLink).Label(reference.Label).Focusable().Cursor(t.ActionCursor(false)).FocusRingColor(t.Tokens.Color("ring"))
	t.Tooltip(ctx, link, reference.Label)
	surface, foreground := t.Tokens.Color("secondary"), t.Tokens.Color("foreground")
	if state.bubble {
		surface, foreground = t.Tokens.Color("user-bubble-chip"), t.Tokens.Color("user-bubble-foreground")
	}
	if link.Hovered() || link.FocusVisible() {
		surface = surface.MixOklab(foreground, .06)
	}
	mark, brand := d.pluginGlyph(reference.PluginID, foreground)
	d.chatInlinePill(ctx, link, d.composerPill(reference.Label, "", mark, surface, foreground, brand, 300))
	if link.Clicked() {
		d.showPlugin(ctx, reference.PluginID)
	}
}

// chatInlineAgent draws an agent the user picked for a sent message.
func (d *desktop) chatInlineAgent(ctx *n.Context, state *chatMarkdownState, reference *c.ChatFileContext) {
	t := d.theme
	surface, foreground := t.Tokens.Color("secondary"), t.Tokens.Color("foreground")
	if state.bubble {
		surface, foreground = t.Tokens.Color("user-bubble-chip"), t.Tokens.Color("user-bubble-foreground")
	}
	mark, color := d.referenceMark(reference, foreground)
	name, detail := d.agentLabel(reference)
	d.chatInlinePill(ctx, n.Text(ctx, "").Label(reference.Label), d.composerPill(name, detail, mark, surface, foreground, color, 300))
}

// chatInlinePill puts a pill into the line of text that link is part of. The box
// stays within the line's own text, so the line keeps its height.
func (d *desktop) chatInlinePill(ctx *n.Context, link n.Element, art composerObjectArt) {
	const descent = 2
	link.Children(func() {
		n.RichText(ctx, n.Span{Text: "\uFFFC", ObjectWidth: art.Width, ObjectHeight: art.Height - descent, ObjectDescent: descent}).
			AccessHidden(true).DrawObjects(func(p *n.Painter, _ int, r n.Rect) { art.Draw(p, r, r.Y+r.H-descent) })
	})
}
