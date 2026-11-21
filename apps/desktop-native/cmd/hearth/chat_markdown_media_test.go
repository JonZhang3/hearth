package main

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	md "github.com/JonZhang3/hearth/apps/desktop-native/internal/markdown"
	render "github.com/JonZhang3/hearth/apps/desktop-native/internal/markdownrender"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	n "github.com/egoist/mygo/ui"
	"github.com/yuin/goldmark/v2/ast"
)

func TestChatMarkdownPresentsMediaAndFallbackInNativeMessage(t *testing.T) {
	const source = "Before $x+1$ after\n\n$$\nx^2\n$$\n\n![Workspace plot][plot]\n\n![Broken image](missing.png)\n\n[View *![Linked plot][plot]*](https://example.com)\n\n[plot]: plot.png"
	var parser md.Parser
	doc, err := parser.ParseDocument(source)
	if err != nil {
		t.Fatal(err)
	}
	inline, err := render.RenderMath("x+1", false)
	if err != nil {
		t.Fatal(err)
	}
	display, err := render.RenderMath("x^2", true)
	if err != nil {
		t.Fatal(err)
	}
	media := &chatMarkdownMedia{entries: map[chatMarkdownMediaKey]*chatMarkdownMediaEntry{
		{source: "x+1"}:                {done: true, figure: inline, owners: make(map[*chatMarkdownState]uint64)},
		{source: "x^2", display: true}: {done: true, figure: display, owners: make(map[*chatMarkdownState]uint64)},
	}}
	state := &chatMarkdownState{workspace: "test", width: 400, media: media}
	desktop := &desktop{theme: u.NewTheme(false, nil)}
	bitmap := n.NewBitmap(image.NewRGBA(image.Rect(0, 0, 160, 100)))
	view := n.NewTester(func(ctx *n.Context) {
		desktop.theme.Apply(ctx)
		pixels := media.imagePixels(desktop, ctx.Now(), max(state.width, desktop.theme.UIFontSize*28))
		if _, seeded := media.entries[chatMarkdownMediaKey{source: "plot.png", workspace: state.workspace, pixels: pixels}]; !seeded {
			media.entries[chatMarkdownMediaKey{source: "plot.png", workspace: state.workspace, pixels: pixels}] = &chatMarkdownMediaEntry{done: true, image: bitmap, owners: make(map[*chatMarkdownState]uint64)}
			media.entries[chatMarkdownMediaKey{source: "missing.png", workspace: state.workspace, pixels: pixels}] = &chatMarkdownMediaEntry{done: true, owners: make(map[*chatMarkdownState]uint64)}
		}
		inlinePixels := media.imagePixels(desktop, ctx.Now(), desktop.theme.UIFontSize*8)
		inlineKey := chatMarkdownMediaKey{source: "plot.png", workspace: state.workspace, pixels: inlinePixels}
		if media.entries[inlineKey] == nil {
			media.entries[inlineKey] = &chatMarkdownMediaEntry{done: true, image: bitmap, owners: make(map[*chatMarkdownState]uint64)}
		}
		n.Column(ctx).FillWidth().Selectable().CopyData(state.copyMarkdownSelection).Children(func() {
			state.resetFormulaCopy()
			for node := range doc.Root.Children() {
				desktop.markdownBlock(ctx, state, chatMarkdownPart{doc: doc}, node, false, false)
			}
		})
	}, 620, 600)
	view.Frame()
	for _, label := range []string{"x+1", "x^2", "Workspace plot"} {
		if result, ok := view.AccessByRole(n.RoleImage, label); !ok || result.Bounds.W <= 0 || result.Bounds.H <= 0 {
			t.Fatalf("the rendered media %q has no visible native output", label)
		}
	}
	if link, ok := view.AccessByRole(n.RoleLink, "View Linked plot"); !ok || link.Description != "https://example.com" {
		t.Fatal("the mixed label lost the original link destination")
	}
	if body, ok := view.Access("View \uFFFC"); !ok || body.Bounds.H <= desktop.theme.UIFontSize*2 {
		t.Fatal("the mixed label lost its surrounding text or inline image")
	}
	if !view.HasText("Broken image") {
		t.Fatal("failed image hid its alternative text")
	}
	formula, ok := view.AccessByRole(n.RoleImage, "x^2")
	if !ok {
		t.Fatal("display formula was not rendered")
	}
	view.ClickAt(formula.Bounds.X+formula.Bounds.W/2, formula.Bounds.Y+formula.Bounds.H/2)
	view.Command("selectAll")
	view.Command("copy")
	if got := view.Clipboard(); !strings.Contains(got, "Before $x+1$ after\n$$\nx^2\n$$") {
		t.Fatalf("copy lost displayed formula source: %q", got)
	}
}

func TestChatMarkdownMediaCancelsOnlyAfterLastVisibleOwnerLeaves(t *testing.T) {
	key := chatMarkdownMediaKey{source: "plot.png", workspace: "test", pixels: 256}
	a, b := &chatMarkdownState{}, &chatMarkdownState{}
	a.mediaKeys = map[chatMarkdownMediaKey]struct{}{key: {}}
	b.mediaKeys = map[chatMarkdownMediaKey]struct{}{key: {}}
	cancelled := false
	cache := &chatMarkdownMedia{entries: map[chatMarkdownMediaKey]*chatMarkdownMediaEntry{
		key: {owners: map[*chatMarkdownState]uint64{a: 0, b: 0}, cancel: func() { cancelled = true }},
	}}
	cache.release(a)
	if cancelled || cache.entries[key] == nil {
		t.Fatal("scrolling one occurrence cancelled the image still visible elsewhere")
	}
	cache.release(b)
	if !cancelled || cache.entries[key] != nil {
		t.Fatal("offscreen job retained its resource ownership")
	}
}

func TestChatMarkdownImageCanRetryAfterItLeavesView(t *testing.T) {
	key := chatMarkdownMediaKey{source: "plot.png", workspace: "test", pixels: 256}
	cache := &chatMarkdownMedia{images: chatMarkdownImageJobs}
	a, b := &chatMarkdownState{}, &chatMarkdownState{}
	entry := cache.get(nil, a, key)
	cache.get(nil, b, key)
	cache.publish(entry, nil, nil, 0)
	if cache.get(nil, a, key) != entry || !entry.done {
		t.Fatal("the failed image should keep its fallback while visible")
	}
	cache.release(a)
	if cache.entries[key] != entry {
		t.Fatal("one remaining visible occurrence should keep the shared fallback")
	}
	b.mediaFrame++
	cache.dropInterest(b, false)
	retry := cache.get(nil, a, key)
	if retry == entry || retry.done {
		t.Fatal("the image cannot retry after scrolling back into view")
	}
	bitmap := n.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	cache.publish(retry, bitmap, nil, 8)
	cache.release(a)
	if loaded := cache.get(nil, a, key); loaded != retry || loaded.image == nil {
		t.Fatal("the recovered image was discarded on the next scroll")
	}
}

func TestChatCopiesRenderedInlineFormulaSource(t *testing.T) {
	// The first private-use character is literal user text, not an object.
	const source = "Before \uE000 \U000f0000 $x+1$ and $y$ after"
	var parser md.Parser
	doc, err := parser.ParseDocument(source)
	if err != nil {
		t.Fatal(err)
	}
	var view chatView
	now := time.Now()
	view.markChatMarkdownViewport(10, 18)
	view.markdownRow = 10
	initial := view.chatMarkdownState("message", now)
	initial.content, err = parseChatMarkdownContent(&parser, source, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	initial.reservedFormulaMarkers = reservedFormulaMarkers(source)
	view.releaseChatMarkdown("message", initial)
	state := view.chatMarkdownState("message", now)
	if state.content == nil {
		t.Fatal("fixture did not remount from the nearby cache")
	}
	state.width = 400
	state.media = &chatMarkdownMedia{entries: make(map[chatMarkdownMediaKey]*chatMarkdownMediaEntry)}
	for _, formula := range []string{"x+1", "y"} {
		figure, err := render.RenderMath(formula, false)
		if err != nil {
			t.Fatal(err)
		}
		state.media.entries[chatMarkdownMediaKey{source: formula}] = &chatMarkdownMediaEntry{
			done: true, figure: figure, owners: make(map[*chatMarkdownState]uint64),
		}
	}
	d := &desktop{theme: u.NewTheme(false, nil)}
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		n.Column(ctx).FillWidth().Selectable().CopyData(state.copyMarkdownSelection).Children(func() {
			state.resetFormulaCopy()
			d.markdownBlock(ctx, state, chatMarkdownPart{doc: doc}, doc.Root.FirstChild(), false, false)
		})
	}, 620, 100)
	tester.Frame()
	formula, ok := tester.AccessByRole(n.RoleImage, "x+1")
	if !ok {
		t.Fatal("formula was not rendered")
	}
	tester.ClickAt(formula.Bounds.X+formula.Bounds.W/2, formula.Bounds.Y+formula.Bounds.H/2)
	tester.Command("selectAll")
	tester.Command("copy")
	if got := tester.Clipboard(); got != source {
		t.Fatalf("copy changed rendered formula source: got %q, want %q", got, source)
	}
	tester.Advance(time.Second)
	y := formula.Bounds.Y + formula.Bounds.H/2
	x0 := formula.Bounds.X + formula.Bounds.W*.05
	x1 := formula.Bounds.X + formula.Bounds.W*.95
	tester.Press(x0, y)
	tester.Move(x1, y)
	tester.Release(x1, y)
	tester.SetClipboard("")
	tester.Command("copy")
	if got := tester.Clipboard(); got != "$x+1$" {
		t.Fatalf("copying just the first formula returned %q", got)
	}
}

func TestChatLinkLabelRetainsTeX(t *testing.T) {
	var parser md.Parser
	doc, err := parser.ParseDocument("[see $x$](https://example.org) and [$y+1$](https://example.org)")
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for node := range doc.Root.FirstChild().Children() {
		if link, ok := node.(*ast.Link); ok {
			labels = append(labels, markdownPlain(chatMarkdownPart{doc: doc}, link))
		}
	}
	if !slices.Equal(labels, []string{"see x", "y+1"}) {
		t.Fatalf("link labels lost formula content: %q", labels)
	}
}

// Visible media cannot pin more bytes than the per-view cache budget.
func TestChatMarkdownMediaAdmissionHonorsVisibleBudget(t *testing.T) {
	a, b := &chatMarkdownState{}, &chatMarkdownState{}
	first := &chatMarkdownMediaEntry{owners: map[*chatMarkdownState]uint64{a: 0}}
	second := &chatMarkdownMediaEntry{owners: map[*chatMarkdownState]uint64{b: 0}}
	keyA := chatMarkdownMediaKey{source: "first.png", pixels: 2048}
	keyB := chatMarkdownMediaKey{source: "second.png", pixels: 2048}
	cache := &chatMarkdownMedia{entries: map[chatMarkdownMediaKey]*chatMarkdownMediaEntry{keyA: first, keyB: second}}
	a.mediaKeys = map[chatMarkdownMediaKey]struct{}{keyA: {}}
	bitmap := n.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	weight := 2048 * 2048 * 8
	cache.publish(first, bitmap, nil, weight)
	cache.publish(second, bitmap, nil, weight)
	if cache.bytes != weight || first.image == nil || second.image != nil || second.blockedWeight != weight {
		t.Fatal("a second visible image exceeded the cache budget or displaced the first")
	}
	cache.release(a)
	cache.publish(second, bitmap, nil, weight)
	if cache.bytes != weight || cache.entries[keyA] != nil || second.image == nil {
		t.Fatal("the cache did not reclaim an offscreen image for the visible image")
	}
}

// Hidden HTML must not publish actionable links into the visible conversation.
func TestChatHTMLOnlyExposesLinksInExpandedContent(t *testing.T) {
	var parser md.Parser
	content, err := parseChatMarkdownContent(&parser, "<details><summary>More</summary>\n\n[Contact](mailto:hello@example.org)\n\n</details>\n\n<script>hidden content</script>", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	d := &desktop{theme: u.NewTheme(false, nil)}
	state := &chatMarkdownState{}
	part := content.parts[0]
	view := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.chatHTML(ctx, state, part, part.html[part.doc.Root], false)
	}, 500, 240)
	view.Frame()
	if _, ok := view.AccessByRole(n.RoleLink, "Contact"); ok || view.HasText("hidden content") {
		t.Fatal("hidden content was exposed")
	}
	toggle, ok := view.AccessByRole(n.RoleButton, "More")
	if !ok {
		t.Fatal("missing disclosure")
	}
	view.ClickAt(toggle.Bounds.X+toggle.Bounds.W/2, toggle.Bounds.Y+toggle.Bounds.H/2)
	if _, ok := view.AccessByRole(n.RoleLink, "Contact"); !ok {
		t.Fatal("expanded message lost its link")
	}
}
