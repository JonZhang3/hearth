package main

import (
	"encoding/json"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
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
		if value[left:right] != token {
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
		if ref.context != nil {
			file := ref.context
			if file.Kind == "file" {
				if target, ok := resolveChatPath(file.Label, state.workspacePath, false); ok {
					label := path.Base(file.Label)
					if file.PathKind == "directory" {
						e := n.Text(ctx, "").Font(d.theme.UIMonospaceFont).TextColor(d.theme.Tokens.Color("primary"))
						d.chatInlineLinkContent(ctx, e, label, nil, icons.Get("Folder01Icon", false), d.theme.Tokens.Color("muted-foreground"))
					} else {
						d.chatInlineFile(ctx, state.workspace, label, target, true, strings.HasSuffix(file.Label, "/"))
					}
					return
				}
			}
			n.Text(ctx, file.Label).Font(d.theme.UIMonospaceFont).TextColor(d.theme.Tokens.Color("primary"))
			return
		}
		t := d.theme
		token := d.composerInlineObject(ref.skill, composerSkillIcon(ref.skill), nil, t.Tokens.Color("skill-foreground"), 30*t.UIFontSize*.6, true)
		n.RichText(ctx, n.Span{Text: "\uFFFC", ObjectWidth: token.Width, ObjectHeight: token.Height, ObjectDescent: token.Descent}).
			Label(ref.skill).DrawObjects(func(p *n.Painter, _ int, r n.Rect) { token.Draw(p, r) })
	})
}
