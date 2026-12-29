package main

import (
	"context"
	"fmt"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	"math"
	"net/url"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	render "github.com/JonZhang3/hearth/apps/desktop/internal/markdownrender"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	md "github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const markdownPreviewLimit = 300 * 1024
const fileMarkdownExtensions = parser.Default | parser.ExtDollarMath

type markdownInput struct {
	source string
	theme  render.DiagramTheme
}

type markdownFigureKey struct {
	source string
	kind   parser.Kind
}

type markdownFigure struct {
	value *render.Figure
	err   error
}

type fileMarkdownState struct {
	renderedTheme      render.DiagramTheme
	split              float32
	scroll             n.ScrollState
	options            *md.Options
	imagePath          string
	pictures           map[string]*fileMarkdownPicture // by destination
	input              markdownInput
	requested, running bool
	cancel             context.CancelFunc
	document           *parser.Document
	figures            map[markdownFigureKey]markdownFigure
	lines              []int
	anchors            []markdownAnchor
	previewTop         float32
	editorY            float64
	previewY           float32
	synced             bool
	editingMode        bool
	anchor             string
	anchorVersion      uint64
}

type markdownAnchor struct {
	line int
	y    float32
}

func isMarkdownFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".mdx":
		return true
	default:
		return false
	}
}

func (d *desktop) fileEditorToolbar(ctx *n.Context, tab *c.FileTab, v *fileView) {
	t, tr := d.theme, d.tr
	n.Row(ctx).FillWidth().Height(39).Shrink(0).Padding(4, 8).Gap(4).AlignItems(n.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(t.Tokens.Color("edge")).Children(func() {
		location := tab.RelativePath
		if tab.ExternalPath != nil {
			location = *tab.ExternalPath
		} else if root, ok := d.explorerWorktree(tab.In()); ok {
			location = strings.TrimRight(root, "/") + "/" + location
		}
		n.Box(ctx).Grow(1).MinWidth(0).Clip().Children(func() {
			text := n.Text(ctx, location).FillWidth().MinWidth(0).SingleLine().Ellipsis("…").
				FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			t.TooltipIfTruncated(ctx, text, text, location)
		})
		if tab.ExternalPath != nil {
			n.Text(ctx, tr.ChatFileLinkReadOnly()).FontSize(t.CaptionFontSize()).
				TextColor(t.Tokens.Color("muted-foreground")).NoWrap()
		}
		if !hasFilePreview(tab.RelativePath) {
			return
		}
		overLimit := isMarkdownFile(tab.RelativePath) && len(v.content) > markdownPreviewLimit
		if overLimit {
			n.Text(ctx, tr.EditorPreviewTooLarge()).FontSize(t.CaptionFontSize()).
				TextColor(t.Tokens.Color("muted-foreground")).NoWrap().Ellipsis("…")
		}
		mode := tab.ViewMode
		if overLimit {
			mode = "source"
		}
		for _, item := range []struct{ value, label, icon string }{
			{"source", tr.EditorSourceView(), "SourceCodeIcon"},
			{"preview", tr.EditorPreviewView(), "ViewIcon"},
			{"split", tr.EditorSplitView(), ""},
		} {
			if item.value == "split" && !isMarkdownFile(tab.RelativePath) {
				continue
			}
			opt := u.ButtonOptions{Label: item.label, Size: "icon-sm", Variant: u.ButtonToggle, Selected: mode == item.value,
				Disabled: v.markdown.editingMode || overLimit && item.value != "source",
				Children: func() {
					if item.icon != "" {
						n.Icon(ctx, icons.Get(item.icon, true)).Size(16, 16)
					} else {
						n.Box(ctx).Size(15, 13).Radius(u.RadiusXS).Border(1, t.Tokens.Color("foreground")).Children(func() {
							n.Box(ctx).Absolute().Top(0).Bottom(0).Left(6).Width(1).Background(t.Tokens.Color("foreground"))
						})
					}
				}}
			if t.Tooltip(ctx, t.Button(ctx.Key(item.value), opt), item.label).Clicked() && item.value != tab.ViewMode {
				d.setMarkdownMode(tab, v, item.value)
			}
		}
	})
}

func (d *desktop) explorerWorktree(id string) (string, bool) {
	for _, project := range d.data.Projects {
		for _, w := range project.Worktrees {
			if w.ID == id {
				return w.Path, true
			}
		}
	}
	return "", false
}

func (d *desktop) setMarkdownMode(tab *c.FileTab, v *fileView, mode string) {
	id := tab.ID
	v.markdown.editingMode = true
	d.reconcileChatView(tab.WorktreeID, func(latest *c.ChatView) *c.ChatView {
		if latest == nil {
			return nil
		}
		for i, item := range latest.Tabs {
			if file, ok := item.(*c.FileTab); ok && file.ID == id && hasFilePreview(file.RelativePath) {
				next := *latest
				next.Tabs = append([]c.ViewTab(nil), latest.Tabs...)
				copy := *file
				copy.ViewMode = mode
				next.Tabs[i] = &copy
				return &next
			}
		}
		return latest
	}, func() { v.markdown.editingMode = false })
}

func (d *desktop) fileEditorBody(ctx *n.Context, tab *c.FileTab, v *fileView) {
	if isNotebook(tab.RelativePath) && tab.ViewMode != "source" {
		d.fileNotebook(ctx, tab, v)
		return
	}
	if isNotebook(tab.RelativePath) {
		v.notebook.confirm = false
		if !d.syncNotebookSource(v) {
			d.theme.Skeleton(ctx).FillWidth().Height(24)
			return
		}
	}
	if isDelimitedFile(tab.RelativePath) && tab.ViewMode != "source" {
		d.fileTablePreview(ctx, tab, v)
		return
	}
	m := &v.markdown
	mode := tab.ViewMode
	if !isMarkdownFile(tab.RelativePath) || len(v.content) > markdownPreviewLimit {
		mode = "source"
	}
	switch mode {
	case "split":
		if m.split == 0 {
			m.split = 50
		}
		m.sync(v.code)
		n.SplitPercent(ctx.Key("markdown-split"), &m.split, func() {
			d.fileSource(ctx, tab, v)
		}, func() {
			d.fileMarkdownPreview(ctx, tab, v)
		}).Fill().MinWidth(0).MinHeight(0)
	case "preview":
		m.synced = false
		d.fileMarkdownPreview(ctx, tab, v)
		if saved, _ := d.contextShortcut(ctx, shortcuts.FileSave); saved {
			d.saveFile(tab, v)
		}
	default:
		m.synced = false
		d.fileSource(ctx, tab, v)
	}
}

func (m *fileMarkdownState) sync(code interface {
	ScrollY() float64
	LineTop(int) float64
	SetScrollY(float64)
}) {
	e, p := code.ScrollY(), m.scroll.Y
	if m.synced && len(m.anchors) > 1 {
		if p != m.previewY {
			m.editorY = markdownMap(p, m.anchors, func(a markdownAnchor) float32 { return a.y },
				func(a markdownAnchor) float64 { return code.LineTop(a.line) })
			code.SetScrollY(m.editorY)
			m.editorY = code.ScrollY()
		} else if e != m.editorY {
			y := markdownMap(e, m.anchors, func(a markdownAnchor) float64 { return code.LineTop(a.line) },
				func(a markdownAnchor) float32 { return a.y })
			m.scroll.Y = max(0, min(y, m.scroll.MaxY))
			p = m.scroll.Y
			m.editorY = e
		}
	} else {
		m.editorY = e
	}
	m.previewY = p
	m.synced = true
}

func markdownMap[A, B ~float32 | ~float64](value A, anchors []markdownAnchor, from func(markdownAnchor) A, to func(markdownAnchor) B) B {
	i := sort.Search(len(anchors), func(i int) bool { return from(anchors[i]) > value })
	if i == 0 {
		return to(anchors[0])
	}
	if i == len(anchors) {
		return to(anchors[i-1])
	}
	a, b := anchors[i-1], anchors[i]
	lo, hi := from(a), from(b)
	if hi <= lo {
		return to(a)
	}
	return to(a) + (to(b)-to(a))*B((value-lo)/(hi-lo))
}

func (d *desktop) markdownDiagramTheme() render.DiagramTheme {
	t := d.theme
	p := t.Tokens
	return render.DiagramTheme{
		Background: p.Color("background"), Text: p.Color("foreground"), Muted: p.Color("muted-foreground"),
		Surface: p.Color("well"), Edge: p.Color("edge"), Accent: p.Color("primary"), Error: p.Color("destructive"),
		Font: t.UIFont, CodeFont: t.CodeFont}
}

func markdownDiagram(element n.Element, fig *render.Figure, source string, color n.Color) {
	element.Width(fig.Width).MaxWidthPercent(100).AspectRatio(fig.Width / fig.Height).AlignSelf(n.Center).
		Role(n.RoleImage).Label(source).Draw(func(p *n.Painter, r n.Rect) { fig.Draw(p, r, color) })
}

func (d *desktop) fileMarkdownPreview(ctx *n.Context, tab *c.FileTab, v *fileView) {
	t := d.theme
	p := t.Tokens
	m := &v.markdown
	input := markdownInput{v.content, d.markdownDiagramTheme()}
	d.prepareMarkdown(m, input)
	if m.options == nil || m.imagePath != tab.RelativePath {
		file := *tab
		m.options = &md.Options{Extensions: fileMarkdownExtensions,
			Block: func(ctx *n.Context, doc *parser.Document, block int) bool {
				return d.fileMarkdownImages(ctx, &file, m, m.options.Theme, doc, block)
			},
			OnLink: func(dest string) { d.fileMarkdownLink(&file, m, dest) },
		}
		m.imagePath, m.pictures = file.RelativePath, map[string]*fileMarkdownPicture{}
		m.anchor = ""
	}
	opts := m.options
	opts.Anchor, opts.AnchorVersion = m.anchor, m.anchorVersion
	theme := md.DefaultTheme(ctx.Theme())
	theme.FontSize, theme.Font, theme.CodeFont = t.UIFontSize, t.UIFont, t.CodeFont
	theme.Text, theme.Muted, theme.Link = p.Color("foreground"), p.Color("muted-foreground"), p.Color("primary-text")
	theme.CodeSize = 1
	theme.TableRowRules = true
	theme.CodeBlockSize = t.CodeFontSize / t.UIFontSize
	theme.CodeBackground, theme.CodeBlockBackground, theme.CodeBlockBorder = p.Color("well"), p.Color("well"), p.Color("edge")
	theme.Rule, theme.TableBorder, theme.TableHeader = p.Color("edge"), p.Color("edge"), p.Color("well")
	theme.CodeColors = v.code.Theme
	theme.Checkbox = p.Color("muted-foreground")
	for i, size := range []float32{30.0 / 14, 20.0 / 14, 18.0 / 14, 1, 1, 1} {
		theme.Headings[i].Size = size
		theme.Headings[i].Rule = false
		theme.Headings[i].Bottom = 1
	}
	opts.Theme = theme
	opts.Document = m.document
	opts.BlockElement = func(block *parser.Block, e n.Element) {
		r := e.Bounds()
		if r.H <= 0 {
			return
		}
		line := sort.Search(len(m.lines), func(i int) bool { return m.lines[i] > block.Start }) - 1
		m.anchors = append(m.anchors, markdownAnchor{max(0, line), max(0, r.Y-m.previewTop+m.scroll.Y)})
	}
	opts.Math = func(c *n.Context, tex string) {
		d.markdownFigure(c, m, markdownFigureKey{tex, parser.MathBlock}, t.UIFontSize)
	}
	opts.InlineMath = func(tex string, size float32) (md.InlineObject, bool) {
		f := m.figures[markdownFigureKey{tex, parser.Paragraph}].value
		if f == nil {
			return md.InlineObject{}, false
		}
		color := p.Color("foreground")
		return md.InlineObject{Width: f.Width * size, Height: f.Ascent * size, Depth: f.Depth * size,
			Draw: func(p *n.Painter, r n.Rect) { f.Draw(p, r, color) }}, true
	}
	u.UseMarkdownCodeBlocks(opts, p.Color("well"), u.RadiusXS)
	opts.Code = map[string]func(*n.Context, *md.CodeBlockView){
		"mermaid": func(c *n.Context, b *md.CodeBlockView) {
			d.markdownFigure(c, m, markdownFigureKey{strings.TrimRight(b.Code(), "\n"), parser.CodeBlock}, 1)
		},
	}
	scroll := n.Scroll(ctx.Key("markdown-preview")).TrackScroll(&m.scroll).Fill().MinWidth(0).MinHeight(0).
		Background(p.Color("background")).Label(d.tr.EditorPreviewView())
	m.previewTop = scroll.Bounds().Y
	m.anchors = m.anchors[:0]
	scroll.Children(func() {
		if m.document == nil {
			t.Skeleton(ctx).FillWidth().Height(32).Margin(24)
			return
		}
		n.Column(ctx).FillWidth().MinWidth(0).Padding(24).Children(func() {
			md.View(ctx, m.document.Source(), opts).FillWidth().MinWidth(0)
		})
	})
}

func (d *desktop) prepareMarkdown(m *fileMarkdownState, input markdownInput) {
	if !m.requested || m.input != input {
		m.requested, m.input = true, input
		if m.cancel != nil {
			m.cancel()
		}
	} else if m.document != nil && m.cancel == nil {
		return
	}
	if m.running {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel, m.running = cancel, true
	previous := m.figures
	if m.renderedTheme != input.theme {
		previous = nil
	}
	go func() {
		defer cancel()
		doc := parser.New(fileMarkdownExtensions)
		doc.Set(input.source)
		lines := []int{0}
		for i, c := range input.source {
			if c == '\n' {
				lines = append(lines, i+1)
			}
		}
		figures := map[markdownFigureKey]markdownFigure{}
		add := func(key markdownFigureKey) {
			if _, ok := figures[key]; ok || ctx.Err() != nil {
				return
			}
			if cached, ok := previous[key]; ok {
				figures[key] = cached
				return
			}
			var f markdownFigure
			switch key.kind {
			case parser.CodeBlock:
				f.value, f.err = render.RenderDiagram(ctx, key.source, input.theme)
			case parser.MathBlock:
				f.value, f.err = render.RenderMath(key.source, true)
			default:
				f.value, f.err = render.RenderMath(key.source, false)
			}
			figures[key] = f
		}
		for i := 1; i < doc.Len() && ctx.Err() == nil; i++ {
			block := doc.Block(i)
			switch {
			case block.Kind == parser.MathBlock:
				add(markdownFigureKey{strings.TrimRight(doc.Lines(i), "\n"), parser.MathBlock})
			case block.Kind == parser.CodeBlock && strings.EqualFold(block.Language(), "mermaid"):
				add(markdownFigureKey{strings.TrimRight(doc.Lines(i), "\n"), parser.CodeBlock})
			}
			for _, inline := range doc.Inlines(i) {
				if inline.Kind == parser.Math {
					add(markdownFigureKey{inline.Text, parser.Paragraph})
				}
			}
		}
		valid := ctx.Err() == nil
		mygo.RunOnMain(func() {
			m.running = false
			if valid && m.input == input {
				m.document, m.figures, m.lines = doc, figures, lines
				m.renderedTheme = input.theme
				m.cancel = nil
			}
			d.window.Invalidate()
		})
	}()
}

func (d *desktop) markdownFigure(ctx *n.Context, m *fileMarkdownState, key markdownFigureKey, size float32) {
	f := m.figures[key]
	t := d.theme
	if f.value == nil {
		n.Text(ctx, key.source).FillWidth().Font(t.CodeFont).FontSize(t.CodeFontSize)
		if f.err != nil {
			message := n.Text(ctx, d.tr.EditorPreviewFigureError()).FillWidth().TextColor(t.Tokens.Color("destructive"))
			t.Tooltip(ctx, message, f.err.Error())
		}
		return
	}
	fig := f.value
	w, h := fig.Width*size, fig.Height*size
	if w <= 0 || h <= 0 || math.IsInf(float64(w+h), 0) {
		return
	}
	color := t.Tokens.Color("foreground")
	if key.kind == parser.CodeBlock {
		markdownDiagram(n.Box(ctx), fig, key.source, color)
		return
	}
	n.ScrollHorizontal(ctx).Width(w).MaxWidthPercent(100).AlignSelf(n.Center).Children(func() {
		n.Box(ctx).Size(w, h).Shrink(0).
			Role(n.RoleImage).Label(key.source).Draw(func(p *n.Painter, r n.Rect) { fig.Draw(p, r, color) })
	})
}

func markdownRelative(filename, dest string) (string, error) {
	parsed, err := url.Parse(dest)
	if err != nil || parsed.IsAbs() || parsed.Host != "" || parsed.Path == "" || strings.ContainsAny(parsed.Path, "\\\x00") {
		return "", fmt.Errorf("invalid worktree link")
	}
	target := path.Clean(path.Join(path.Dir(filename), strings.TrimLeft(parsed.Path, "/")))
	if target == "." || !c.ValidFileRelativePath(target) {
		return "", fmt.Errorf("invalid worktree link")
	}
	return target, nil
}

func (d *desktop) fileMarkdownLink(tab *c.FileTab, m *fileMarkdownState, dest string) {
	if strings.HasPrefix(dest, "#") {
		anchor, err := url.PathUnescape(dest)
		if err == nil {
			m.anchor = anchor
			m.anchorVersion++
			d.window.Invalidate()
		}
		return
	}
	if p, err := url.Parse(dest); err == nil && (p.Scheme == "http" || p.Scheme == "https") && p.Host != "" {
		d.openBrowserExternal(tab.WorktreeID, dest)
		return
	}
	// The grant covers this file only. A local reference needs its own grant.
	if tab.ExternalPath != nil {
		if d.data == nil || d.data.Session == nil || d.data.Session.WorktreeID != tab.WorktreeID || !d.chatWorktreeIsLocal(tab.WorktreeID) {
			return
		}
		base := filepath.ToSlash(*tab.ExternalPath)
		if !strings.HasPrefix(base, "/") {
			base = "/" + base
		}
		href := strings.ReplaceAll(dest, "\\", "/")
		if runtime.GOOS == "windows" && filepath.IsAbs(dest) && filepath.VolumeName(dest) != "" && !strings.HasPrefix(href, "//") {
			href = "file:///" + href
		}
		ref, err := url.Parse(href)
		if err != nil {
			return
		}
		resolved := (&url.URL{Scheme: "file", Path: base}).ResolveReference(ref)
		if resolved.Scheme != "file" || resolved.User != nil || resolved.Host != "" && !strings.EqualFold(resolved.Host, "localhost") || strings.ContainsRune(resolved.Path, 0) {
			return
		}
		name := resolved.Path
		if runtime.GOOS == "windows" {
			name = strings.TrimPrefix(name, "/")
		}
		target := filepath.FromSlash(name)
		if filepath.IsAbs(target) {
			d.openExternalChatFile(tab.WorktreeID, chatPathTarget{full: target}, "", d.fileInSidebar(tab))
		}
		return
	}
	target, err := markdownRelative(tab.RelativePath, dest)
	if err == nil && d.data.Session != nil && d.data.Session.WorktreeID == tab.WorktreeID {
		d.openExplorerFileAt(d.explorerViewOf(tab.In()), target, 0, 0, d.fileInSidebar(tab))
	}
}
