package main

import (
	"encoding/json"
	"strings"
	"unicode/utf16"

	md "github.com/JonZhang3/hearth/apps/desktop-native/internal/markdown"
	core "github.com/JonZhang3/hearth/internal/core"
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

// markChatReferences only projects ranges that still identify ordinary Markdown
// text. Literal code and explicit links keep their existing semantics.
func markChatReferences(root *md.Node, text string, raw json.RawMessage) {
	doc := core.ReadChatDocument(text, raw)
	if len(doc.Inline) == 0 {
		return
	}
	var visit func(*md.Node)
	visit = func(parent *md.Node) {
		var children []md.Node
		for _, child := range parent.Children {
			switch child.Type {
			case "link", "linkReference", "code", "inlineCode":
			case "text":
				start := child.Position.Start.Offset
				value := utf16.Encode([]rune(child.Value))
				cursor := 0
				for _, span := range doc.Inline {
					left, right := span.Start-start, span.End-start
					if left < cursor || right > len(value) || right <= left {
						continue
					}
					current := string(utf16.Decode(value[left:right]))
					var node md.Node
					if ref := doc.Context(span.ContextID); ref != nil && current == "@"+ref.Label {
						kind := "chatContext"
						if ref.Kind == "file" {
							kind = "chatFileReference"
						}
						node = md.Node{Type: kind, Value: ref.Label, Lang: ref.PathKind}
					} else if span.Invocation != "" && current == "/"+span.Invocation {
						node = md.Node{Type: "chatSkill", Value: span.Invocation}
					} else {
						continue
					}
					if left > cursor {
						children = append(children, md.Node{Type: "text", Value: string(utf16.Decode(value[cursor:left]))})
					}
					children = append(children, node)
					cursor = right
				}
				if cursor > 0 {
					if cursor < len(value) {
						children = append(children, md.Node{Type: "text", Value: string(utf16.Decode(value[cursor:]))})
					}
					continue
				}
			default:
				visit(&child)
			}
			children = append(children, child)
		}
		if len(children) > 0 {
			parent.Children = children
		}
	}
	visit(root)
}

func chatMarkdownDefinitions(root *md.Node) map[string]string {
	definitions := map[string]string{}
	var visit func(md.Node)
	visit = func(node md.Node) {
		if node.Type == "definition" {
			key := strings.ToLower(node.Identifier)
			if _, exists := definitions[key]; !exists {
				definitions[key] = node.URL
			}
		}
		for _, child := range node.Children {
			visit(child)
		}
	}
	visit(*root)
	return definitions
}
