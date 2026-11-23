package main

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	n "github.com/egoist/mygo/ui"
	"github.com/yuin/goldmark/v2/ast"
)

const reviewPrefix = "::code-comment{"

var reviewAttribute = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_]*)=("(?:[^"\\]|\\.)*"|[0-9]+)(?:[ \t]+|$)`)

type chatReviewComment struct {
	title, body, file, priority string
	start, end                  int
}

// Parse the original paragraph source so Markdown escapes and code fences cannot
// turn an example into a navigable finding.
func parseReviewComment(line string) (chatReviewComment, bool) {
	var c chatReviewComment
	raw, ok := strings.CutPrefix(strings.TrimSpace(line), reviewPrefix)
	if !ok || !strings.HasSuffix(raw, "}") {
		return c, false
	}
	attrs := map[string]string{}
	for raw = strings.TrimSpace(raw[:len(raw)-1]); raw != ""; {
		m := reviewAttribute.FindStringSubmatch(raw)
		if m == nil {
			return c, false
		}
		if _, duplicate := attrs[m[1]]; duplicate {
			return c, false
		}
		value := m[2]
		if value[0] == '"' {
			var err error
			value, err = strconv.Unquote(value)
			if err != nil {
				return c, false
			}
		}
		attrs[m[1]] = value
		raw = raw[len(m[0]):]
	}
	c.title, c.body, c.file = attrs["title"], attrs["body"], attrs["file"]
	if c.title == "" || c.body == "" || c.file == "" {
		return c, false
	}
	for key, dst := range map[string]*int{"start": &c.start, "end": &c.end} {
		if s, exists := attrs[key]; exists {
			i, err := strconv.Atoi(s)
			if err != nil || i < 1 {
				return c, false
			}
			*dst = i
		}
	}
	if c.end != 0 && (c.start == 0 || c.end < c.start) {
		return c, false
	}
	if p := attrs["priority"]; len(p) == 1 && p >= "0" && p <= "3" {
		c.priority = "P" + p
	}
	if len(c.title) >= 4 && c.title[:2] == "[P" && c.title[2] >= '0' && c.title[2] <= '3' && c.title[3] == ']' {
		p := c.title[1:3]
		if c.priority == "" {
			c.priority = p
		}
		if c.priority == p {
			c.title = strings.TrimSpace(c.title[4:])
		}
	}
	return c, c.title != ""
}

func (part *chatMarkdownPart) prepareReviews() {
	if !strings.Contains(part.doc.Source, reviewPrefix) {
		return
	}
	var first ast.Node
	for node := part.first; node != nil; node = node.NextSibling() {
		p, ok := node.(*ast.Paragraph)
		if !ok || p.Pos() < 0 {
			first = nil
			continue
		}
		src := part.doc.Source[p.Pos():]
		var items []chatReviewComment
		// Adjacent directives without a blank separator share one paragraph.
		for _, seg := range p.Source() {
			c, ok := parseReviewComment(string(seg.Bytes(part.doc.Bytes)))
			if !ok {
				items = nil
				break
			}
			items = append(items, c)
		}
		if len(items) == 0 {
			if node.NextSibling() == nil && strings.HasPrefix(src, reviewPrefix) && !strings.HasSuffix(strings.TrimSpace(src), "}") {
				part.unfinishedReview = node
			}
			first = nil
			continue
		}
		if part.reviews == nil {
			part.reviews = make(map[ast.Node][]chatReviewComment)
		}
		if first == nil {
			first = node
		} else {
			part.reviews[node] = nil
		}
		part.reviews[first] = append(part.reviews[first], items...)
	}
}

func (d *desktop) chatReviewGroup(ctx *n.Context, s *chatMarkdownState, comments []chatReviewComment) {
	t := d.theme
	group := n.Column(ctx).FillWidth().Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("card"))
	expanded := n.Local(group, "expanded", func() bool { return false })
	group.Children(func() {
		n.Row(ctx).Padding(10, 14).AlignItems(n.Center).Gap(8).Children(func() {
			n.Icon(ctx, icons.Get("Message01Icon", false)).Size(16, 16).AccessHidden(true)
			n.Text(ctx, d.tr.ChatReviewCount(len(comments))).FontFeatures("tnum")
		})
		n.Box(ctx).FillWidth().Height(1).Background(t.Tokens.Color("edge"))
		n.Column(ctx).Padding(4).FillWidth().Children(func() {
			count := len(comments)
			if !*expanded {
				count = min(3, count)
			}
			for i, c := range comments[:count] {
				d.chatReviewRow(ctx.Key(i), s, c)
			}
			if len(comments) > 3 {
				label := d.tr.ChatReviewMore(len(comments) - 3)
				if *expanded {
					label = d.tr.ChatReviewLess()
				}
				if t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "sm", Children: func() { n.Text(ctx, label); d.sourceRowChevron(ctx, *expanded, 14) }}).AlignSelf(n.Start).Expanded(*expanded).Clicked() {
					*expanded = !*expanded
					ctx.Invalidate()
				}
			}
		})
	})
}

func (d *desktop) chatReviewRow(ctx *n.Context, s *chatMarkdownState, c chatReviewComment) {
	t := d.theme
	target, ok := resolveChatPath(c.file, s.workspacePath, false)
	location := c.file
	if ok && target.inside {
		location = target.relative
	}
	if c.start > 0 {
		target.line = c.start
		target.column = 1
		location += ":" + strconv.Itoa(c.start)
	}
	if c.end > c.start {
		location += "–" + strconv.Itoa(c.end)
	}
	badge := func() {
		if c.priority != "" {
			n.Text(ctx, c.priority).SingleLine().Shrink(0).Padding(1, 5).Radius(u.RadiusXS).Border(1, t.Tokens.Color("edge")).TextColor(t.Tokens.Color("muted-foreground")).FontFeatures("tnum")
		}
	}
	windowWidth, _ := ctx.Size()
	row := t.ButtonBase(ctx, false).FillWidth().MinWidth(0).MinHeight(32).Radius(u.RadiusSM).Padding(4, 10).Justify(n.Start).AlignItems(n.Center).Gap(8).Label(c.title).Description(location).FocusRing(true)
	if row.Hovered() {
		row.Background(t.Tokens.Color("state-hover"))
	}
	row.Children(func() {
		badge()
		n.Text(ctx, c.title).SingleLine().MinWidth(0).Shrink(1)
		n.Text(ctx, location).SingleLine().TruncateStart().MinWidth(0).MaxWidthPercent(47).Shrink(1).TextColor(t.Tokens.Color("muted-foreground"))
	})
	hover := n.Local(row, "details", func() u.HoverCardState { return u.HoverCardState{} })
	t.HoverCard(ctx, hover, row, nil, u.HoverCardOptions{Label: c.title, Width: min(640, windowWidth-24, max(200, s.width-12)), Side: u.SheetTop, KeepAnchorFocus: true, OpenDelay: 220 * time.Millisecond, CloseDelay: 150 * time.Millisecond}, func(panel n.Element) {
		panel.Gap(6).Selectable()
		n.Row(ctx).FillWidth().AlignItems(n.Center).Gap(8).Children(func() { badge(); n.Text(ctx, location).MinWidth(0).Grow(1).Wrap().FontSize(t.SmallFontSize()) })
		n.Box(ctx).FillWidth().Height(1).Background(t.Tokens.Color("edge"))
		n.Text(ctx, c.title).Wrap().FillWidth().FontWeight(600)
		n.Scroll(ctx).FillWidth().MaxHeight(240).Children(func() { n.Text(ctx, c.body).Wrap().FillWidth().Selectable() })
	})
	if row.Clicked() && ok && target.inside {
		d.openChatPath(s.workspace, target)
	}
}
