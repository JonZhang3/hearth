package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"path"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	md "github.com/JonZhang3/hearth/apps/desktop-native/internal/markdown"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
)

type chatMarkdownState struct {
	compact, streaming       bool
	scroll                   map[int]*n.ScrollState
	wanted, parsed           string
	root                     *md.Node
	busy                     bool
	failure                  error
	workspace, workspacePath string
	document, parsedDocument json.RawMessage
	definitions              map[string]string
	copied                   map[int]time.Time
	wrap                     map[int]bool
}

func (d *desktop) chatMarkdown(ctx *n.Context, view *chatView, message c.ChatMessage) {
	if view.markdown == nil {
		view.markdown = map[string]*chatMarkdownState{}
	}
	state := view.markdown[message.ID]
	if state == nil {
		state = &chatMarkdownState{copied: map[int]time.Time{}, wrap: map[int]bool{}, scroll: map[int]*n.ScrollState{}}
		view.markdown[message.ID] = state
	}
	state.compact = message.Role == "user"
	state.streaming = message.Status == "streaming"
	state.workspace = view.snapshot.Thread.WorkspaceID
	state.workspacePath = d.chatWorkspacePath(state.workspace)
	state.wanted = message.Content
	state.document = message.Document
	if (state.parsed != state.wanted || !bytes.Equal(state.parsedDocument, state.document)) && !state.busy {
		d.parseChatMarkdown(state)
	}
	if state.root == nil || state.failure != nil {
		n.Text(ctx, message.Content).FillWidth().FontSize(d.theme.UIFontSize).LineHeight(24 / d.theme.UIFontSize)
		return
	}
	n.Column(ctx).FillWidth().Gap(14).Selectable().CopyData(func(parts []n.SelectedText) transfer.Data {
		var selected []string
		for _, part := range parts {
			runes := []rune(part.Text)
			start := min(max(part.Start, 0), len(runes))
			end := min(max(part.End, start), len(runes))
			selected = append(selected, strings.ReplaceAll(strings.ReplaceAll(string(runes[start:end]), "\uFFFC", ""), "\u2060", ""))
		}
		return transfer.TextData(strings.Join(selected, "\n"))
	}).Children(func() { d.markdownBlocks(ctx, state, state.root.Children) })
}
func (d *desktop) parseChatMarkdown(state *chatMarkdownState) {
	state.busy = true
	text, document := state.wanted, state.document
	go func() {
		root, err := d.chat.parser.Parse(text)
		var definitions map[string]string
		if err == nil {
			markChatReferences(root, text, document)
			definitions = chatMarkdownDefinitions(root)
		}
		mygo.RunOnMain(func() {
			state.busy = false
			state.parsed, state.parsedDocument = text, document
			state.failure = err
			if err == nil {
				state.root, state.definitions = root, definitions
			}
			if state.wanted != text || !bytes.Equal(state.document, document) {
				d.parseChatMarkdown(state)
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}
func (d *desktop) markdownBlocks(ctx *n.Context, state *chatMarkdownState, nodes []md.Node) {
	t := d.theme
	for _, node := range nodes {
		node := node
		switch node.Type {
		case "paragraph", "heading":
			text := n.Text(ctx.Key(node.Position.Start.Offset), "").FillWidth().FontSize(t.UIFontSize).LineHeight(24 / t.UIFontSize)
			if node.Type == "heading" {
				scale, lineHeight, weight := float32(1), float32(1.4285714), 600
				switch node.Depth {
				case 1:
					scale, lineHeight, weight = 30.0/14, 1.2, 800
				case 2:
					scale, lineHeight, weight = 20.0/14, 1.4, 700
				case 3:
					scale, lineHeight = 18.0/14, 1.5555556
				}
				text.FontSize(t.UIFontSize * scale).LineHeight(lineHeight).FontWeight(weight).Role(n.RoleHeading).Level(node.Depth)
			}
			text.Children(func() { d.markdownInline(ctx, state, node.Children) })
		case "code":
			d.markdownCode(ctx, state, node)
		case "list":
			list := n.Column(ctx.Key(node.Position.Start.Offset)).FillWidth().Gap(4).Role(n.RoleList)
			gap := float32(8)
			markerWidth := float32(20)
			if state.compact {
				// Match the outside markers and hanging indent of the desktop message.
				list.PaddingStart(t.UIFontSize * (10.0 / 14))
				gap = t.UIFontSize * (6.0 / 14)
				markerWidth = t.UIFontSize * (12.0 / 14)
				if node.Ordered {
					lastMarker := fmt.Sprintf("%d.", node.Start+len(node.Children)-1)
					width, _ := ctx.MeasureText(0, n.Span{Text: lastMarker, Font: t.UIFont, Size: t.UIFontSize})
					markerWidth = max(markerWidth, float32(math.Ceil(float64(width))))
				}
			}
			list.Children(func() {
				for index, item := range node.Children {
					n.Row(ctx).FillWidth().Gap(gap).Role(n.RoleListItem).Children(func() {
						marker := "•"
						if node.Ordered {
							start := node.Start
							marker = fmt.Sprintf("%d.", start+index)
						}
						if item.Checked != nil {
							if *item.Checked {
								marker = "☑"
							} else {
								marker = "☐"
							}
						}
						label := n.Text(ctx, marker).MinWidth(markerWidth).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
						if state.compact {
							label.TextAlign(n.End).LineHeight(24 / t.UIFontSize)
						}
						n.Column(ctx).Grow(1).MinWidth(0).Gap(6).Children(func() { d.markdownBlocks(ctx, state, item.Children) })
					})
				}
			})
		case "blockquote":
			n.Row(ctx.Key(node.Position.Start.Offset)).FillWidth().Gap(12).Children(func() {
				n.Box(ctx).Width(3).AlignSelf(n.Stretch).Background(t.Tokens.Color("edge"))
				n.Column(ctx).Grow(1).MinWidth(0).Gap(8).Italic().FontWeight(500).Children(func() {
					quoted := append([]md.Node(nil), node.Children...)
					first, last := -1, -1
					for i := range quoted {
						if quoted[i].Type == "paragraph" {
							if first < 0 {
								first = i
							}
							last = i
						}
					}
					if first >= 0 {
						quoted[first].Children = append([]md.Node{{Type: "text", Value: "“"}}, quoted[first].Children...)
						quoted[last].Children = append(append([]md.Node(nil), quoted[last].Children...), md.Node{Type: "text", Value: "”"})
					}
					d.markdownBlocks(ctx, state, quoted)
				})
			})
		case "thematicBreak":
			n.Box(ctx.Key(node.Position.Start.Offset)).FillWidth().Height(1).Background(t.Tokens.Color("edge"))
		case "table":
			d.markdownTable(ctx, state, node)
		case "definition": // Definitions are consumed by the original reference resolver.
		default:
			if len(node.Children) > 0 {
				d.markdownBlocks(ctx, state, node.Children)
			} else if node.Raw != "" || node.Value != "" {
				text := node.Raw
				if text == "" {
					text = node.Value
				}
				n.Text(ctx, text).FillWidth().FontSize(t.UIFontSize)
			}
		}
	}
}
func (d *desktop) markdownInline(ctx *n.Context, state *chatMarkdownState, nodes []md.Node) {
	t := d.theme
	for _, node := range nodes {
		switch node.Type {
		case "link", "linkReference":
			href := node.URL
			if node.Type == "linkReference" {
				href = state.definitions[strings.ToLower(node.Identifier)]
			}
			label := markdownPlain(node)
			if label == "" {
				label = href
			}
			plainLabel := true
			for _, child := range node.Children {
				plainLabel = plainLabel && child.Type == "text"
			}
			if d.chatWebsiteLink(ctx, state.workspace, href, label, state.streaming, plainLabel) {
				continue
			}
			if target, ok := resolveChatPath(href, state.workspacePath, true); ok {
				d.chatInlineFile(ctx, state.workspace, label, target, false, strings.HasSuffix(href, "/"))
			} else {
				n.Text(ctx, label)
			}
			continue
		case "chatSkill":
			t := d.theme
			token := d.composerInlineObject(node.Value, composerSkillIcon(node.Value), nil, t.Tokens.Color("skill-foreground"), 30*t.UIFontSize*.6, true)
			n.RichText(ctx, n.Span{Text: "\uFFFC", ObjectWidth: token.Width, ObjectHeight: token.Height, ObjectDescent: token.Descent}).
				Label(node.Value).DrawObjects(func(p *n.Painter, _ int, r n.Rect) { token.Draw(p, r) })
			continue
		case "chatContext":
			n.Text(ctx, node.Value).Font(d.theme.UIMonospaceFont).TextColor(d.theme.Tokens.Color("primary"))
			continue
		case "chatFileReference", "inlineCode":
			semantic := node.Type == "chatFileReference"
			if semantic || chatInlineLooksLikePath(node.Value, state.workspacePath) {
				if target, ok := resolveChatPath(node.Value, state.workspacePath, !semantic); ok {
					label := node.Value
					if semantic {
						label = path.Base(label)
					}
					if semantic && node.Lang == "directory" {
						e := n.Text(ctx, "").Font(d.theme.UIMonospaceFont).TextColor(d.theme.Tokens.Color("primary"))
						d.chatInlineLinkContent(ctx, e, label, nil, icons.Get("Folder01Icon", false), d.theme.Tokens.Color("muted-foreground"))
					} else {
						d.chatInlineFile(ctx, state.workspace, label, target, true, strings.HasSuffix(node.Value, "/"))
					}
					continue
				}
			}
		}
		text := node.Value
		if node.Type == "break" {
			text = "\n"
		}
		if node.Raw != "" {
			text = node.Raw
		}
		if node.Type == "inlineCode" && state.compact {
			// Inline text children only pass their span styles to the paragraph.
			// Use span geometry so padding is included in shaping and wrapping.
			n.RichText(ctx, n.Span{
				Text: text, Font: t.CodeFont, Size: t.UIFontSize, Weight: 500,
				Background: t.Tokens.Color("sunken"), Radius: t.UIFontSize * .375,
				PaddingX: t.UIFontSize * .375, PaddingY: t.UIFontSize * .125,
			})
			continue
		}
		e := n.Text(ctx, text)
		switch node.Type {
		case "strong":
			e.FontWeight(600)
		case "emphasis":
			e.Italic()
		case "delete":
			e.Strikethrough()
		case "inlineCode":
			e.Font(t.CodeFont).FontSize(t.UIFontSize).FontWeight(500).Background(t.Tokens.Color("muted")).Radius(t.UIFontSize*.375).Padding(t.UIFontSize*.125, t.UIFontSize*.375)
		}
		if len(node.Children) > 0 {
			e.Children(func() { d.markdownInline(ctx, state, node.Children) })
		}
	}
}
func markdownPlain(node md.Node) string {
	var b strings.Builder
	b.WriteString(node.Value)
	for _, child := range node.Children {
		b.WriteString(markdownPlain(child))
	}
	return b.String()
}
func (d *desktop) markdownTable(ctx *n.Context, state *chatMarkdownState, node md.Node) {
	t := d.theme
	columns := 0
	for _, row := range node.Children {
		columns = max(columns, len(row.Children))
	}
	widths := make([]float32, columns)
	for rowIndex, row := range node.Children {
		for i, cell := range row.Children {
			weight := 400
			if rowIndex == 0 {
				weight = 600
			}
			w, _ := ctx.MeasureText(math.MaxFloat32, n.Span{Text: markdownPlain(cell), Size: t.UIFontSize, Weight: weight})
			widths[i] = max(widths[i], w+24)
		}
	}
	scroller := n.ScrollHorizontal(ctx.Key(node.Position.Start.Offset)).FillWidth()
	width := float32(0)
	for _, column := range widths {
		width += column
	}
	viewport := scroller.Bounds().W
	if viewport <= 0 {
		ctx.AnimationFrame()
	}
	scroller.Children(func() {
		n.Column(ctx).Width(max(width, viewport)).Role(n.RoleTable).Children(func() {
			for index, row := range node.Children {
				n.Row(ctx).FillWidth().Role(n.RoleRow).Children(func() {
					for i, cell := range row.Children {
						e := n.Text(ctx, "").Width(widths[i]).MinWidth(widths[i]).Grow(widths[i]).Shrink(0).Padding(8, 12).FontSize(t.UIFontSize).Role(n.RoleCell)
						if index == 0 {
							e.FontWeight(600).Role(n.RoleColumnHeader)
						}
						if i < len(node.Align) {
							switch node.Align[i] {
							case "center":
								e.TextAlign(n.Center)
							case "right":
								e.TextAlign(n.End)
							}
						}
						e.Children(func() { d.markdownInline(ctx, state, cell.Children) })
					}
				})
				n.Box(ctx).FillWidth().Height(1).Background(t.Tokens.Color("edge"))
			}
		})
	})
}
func (d *desktop) markdownCode(ctx *n.Context, state *chatMarkdownState, node md.Node) {
	t, tr := d.theme, d.tr
	key := node.Position.Start.Offset
	n.Column(ctx.Key(key)).FillWidth().Radius(16).Background(t.Tokens.Color("sunken")).Clip().Children(func() {
		if !state.compact {
			n.Row(ctx).FillWidth().Height(48).Padding(0, 20).Gap(8).AlignItems(n.Center).Children(func() {
				n.Icon(ctx, icons.Get("SourceCodeIcon", false)).Size(16, 16)
				n.Text(ctx, markdownLanguageLabel(node.Lang)).Grow(1).FontSize(t.UIFontSize).FontWeight(500)
				wrapLabel := tr.SourceControlDiffToolbarEnableWordWrap()
				if state.wrap[key] {
					wrapLabel = tr.SourceControlDiffToolbarDisableWordWrap()
				}
				if t.Button(ctx, u.ButtonOptions{Label: wrapLabel, Variant: u.ButtonToggle, Selected: state.wrap[key], Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get("TextWrapIcon", false)).Size(14, 14) }}).Clicked() {
					state.wrap[key] = !state.wrap[key]
					if scroll := state.scroll[key]; scroll != nil {
						scroll.X = 0
					}
				}
				copyLabel := "Copy code"
				icon := "Copy01Icon"
				if until := state.copied[key]; ctx.Now().Before(until) {
					icon = "Tick02Icon"
					copyLabel = "Copied"
				}
				if t.Button(ctx, u.ButtonOptions{Label: copyLabel, Variant: u.ButtonGhost, Size: "icon-xs", Children: func() { n.Icon(ctx, icons.Get(icon, false)).Size(14, 14) }}).Clicked() {
					if err := mygo.Clipboard.Write(transfer.TextData(node.Value)); err != nil {
						d.toasts.Show(u.ToastError, tr.UserError(err, "userErrors.copy"), u.ToastOptions{})
					} else {
						state.copied[key] = ctx.Now().Add(1600 * time.Millisecond)
						time.AfterFunc(1600*time.Millisecond, func() {
							mygo.RunOnMain(func() {
								if d.window != nil {
									d.window.Invalidate()
								}
							})
						})
					}
				}
			})
		}
		scroll := state.scroll[key]
		if scroll == nil {
			scroll = &n.ScrollState{}
			state.scroll[key] = scroll
		}
		var scroller n.Element
		if state.wrap[key] {
			scroller = n.Scroll(ctx)
		} else {
			scroller = n.ScrollHorizontal(ctx)
		}
		scroller.TrackScroll(scroll).FillWidth().Padding(0, 20, 20, 20).Children(func() {
			text := n.Text(ctx, node.Value).Font(t.CodeFont).FontSize(t.CodeFontSize).LineHeight((t.CodeFontSize + 8) / t.CodeFontSize).Selectable()
			if state.wrap[key] {
				text.FillWidth()
			} else {
				text.NoWrap()
			}
		})
	})
}

func markdownLanguageLabel(language string) string {
	switch language {
	case "sh", "shell", "bash":
		return "Shell"
	case "ts", "typescript":
		return "TypeScript"
	case "js", "jsx", "tsx":
		return "TSX"
	case "json":
		return "JSON"
	}
	if strings.EqualFold(language, "diff") || strings.EqualFold(language, "patch") {
		return "Diff"
	}
	return "Plain Text"
}
