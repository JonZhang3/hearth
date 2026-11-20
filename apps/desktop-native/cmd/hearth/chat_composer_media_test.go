package main

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	md "github.com/JonZhang3/hearth/apps/desktop-native/internal/markdown"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo/transfer"
	rt "github.com/egoist/mygo/ui/richtext"
	"github.com/yuin/goldmark/v2/ast"
)

func TestComposerMediaRestoresVisibleImagesAndSendsOriginalMarkdown(t *testing.T) {
	const image = `![**截图**](<screens/a b.png> "caption")`
	const formula = `$\frac{a}{b}$`
	const beforeReference = "中😀 `code` " + image + " " + formula + " "
	const original = beforeReference + "@README.md\n\n![chart][one]\n\n[one]: ./chart.png"
	ref := c.ChatFileContext{ID: "image-neighbor", Kind: "file", Label: "README.md", PathKind: "file"}
	offset := core.UTF16Length(beforeReference)
	document := core.ChatDocument{
		Contexts: []c.ChatFileContext{ref},
		Inline:   []core.ChatInline{{ContextID: ref.ID, Start: offset, End: offset + core.UTF16Length("@"+ref.Label)}},
	}.Encode()
	var editor composerEditor
	editor.load(original, document)
	text := editor.doc.Text()
	imageOffset := -1
	var markers []string
	desktop := &desktop{theme: u.NewTheme(true, nil)}
	options := desktop.composerEditorOptions(&editor, "", "", false)
	for at, run := range text.Runs(0, text.Len()) {
		if run.Attributes.Attachment == nil {
			continue
		}
		media, ok := run.Attributes.Attachment.Data.(*composerMarkdownImage)
		if !ok {
			continue
		}
		width, height, draw := options.AttachmentStyle(media)
		if width <= 0 || height <= 0 || draw == nil {
			t.Fatal("the imported Markdown image disappeared in the editor")
		}
		if media.source == image {
			imageOffset = at
		}
		markers = append(markers, media.label)
	}
	if imageOffset < 0 || strings.Join(markers, ",") != "截图,chart" {
		t.Fatalf("incorrect image markers: %v", markers)
	}
	if !strings.Contains(text.String(), formula) {
		t.Fatal("the formula is not editable source")
	}

	sent, raw := composerEditorSnapshot(text, original, document)
	if sent != original {
		t.Fatalf("send changed Markdown: got %q, want %q", sent, original)
	}
	if got := core.ReadChatDocument(sent, raw); len(got.Inline) != 1 || got.Inline[0].Start != offset {
		t.Fatal("the image or formula shifted the persisted UTF-16 reference")
	}

	// Editing the TeX operates on ordinary editor text, including undo,
	// even though the exported prompt contains both images and styled runs.
	sourceText := text.String()
	cut := strings.Index(sourceText, formula) + strings.Index(formula, "a}")
	at := utf8.RuneCountInString(sourceText[:cut])
	editor.doc.Edit(func(edit *rt.Edit) { edit.ReplaceString(at, at+1, "c", rt.Attributes{}) })
	edited, _ := composerEditorSnapshot(editor.doc.Text(), original, document)
	if want := strings.Replace(original, "{a}", "{c}", 1); edited != want {
		t.Fatalf("editing the formula corrupted the outgoing source: %q", edited)
	}
	editor.doc.Undo()

	editor.doc.Edit(func(edit *rt.Edit) { edit.ReplaceString(imageOffset, imageOffset+1, "", rt.Attributes{}) })
	deleted, _ := composerEditorSnapshot(editor.doc.Text(), original, document)
	if strings.Contains(deleted, image) {
		t.Fatal("deleting the image marker retained its Markdown")
	}
	editor.doc.Undo()
	restored, _ := composerEditorSnapshot(editor.doc.Text(), original, document)
	if restored != original {
		t.Fatalf("undo or historical edit changed the original Markdown: %q", restored)
	}
}

func TestComposerMediaDoesNotPromoteCodeOrEscapeTeX(t *testing.T) {
	for _, original := range []string{
		"`![literal](url)`",
		"`code` " + `$**y** + \alpha$`,
		"**" + `$\frac{a}{b}$` + "**",
		"**Formula**\n\n$$\n" + `\sqrt{x}` + "\n$$",
		"😀 ![line one\nline two](./photo.png)",
	} {
		text := composerEditorText(original, nil)
		after, _ := composerEditorSnapshot(text, original, nil)
		if after != original {
			t.Errorf("draft roundtrip changed %q to %q", original, after)
		}
	}
}

func TestComposerMediaCopyCarriesOnlyItsImageDefinition(t *testing.T) {
	const image = "![chart][]"
	const original = "Before " + image + "\n\n[chart]: <docs/my chart.png> \"old\"\n[unrelated]: /extra"
	input := composerEditorText(original, nil)
	for at, run := range input.Runs(0, input.Len()) {
		if run.Attributes.Attachment == nil {
			continue
		}
		if _, ok := run.Attributes.Attachment.Data.(*composerMarkdownImage); !ok {
			continue
		}
		selected := input.Slice(at, at+1)
		body, _ := composerEditorSnapshot(selected, "", nil)
		// An edited definition must use the current draft, even if the image
		// chip was created earlier when the draft was opened.
		edited := strings.Replace(original, "old", "new", 1)
		got := copyComposerImageDefinitions(body, edited, selected)
		want := image + "\n\n[chart]: <docs/my chart.png> \"new\""
		if got != want {
			t.Fatalf("copy lost the current image target or added unrelated text: %q", got)
		}
		pasted := composerEditorText(got, nil)
		sent, _ := composerEditorSnapshot(pasted, got, nil)
		if sent != want {
			t.Fatalf("pasting could not send the copied image: %q", sent)
		}
		return
	}
	t.Fatal("image was not editable as a visible marker")
}

func TestComposerMediaCopyKeepsMultilineImageDefinition(t *testing.T) {
	for _, original := range []string{
		"![alt][id]\n\n> [id]:\n>   photo.png",
		"![alt][id]\n\n> > [id]:\n> >   <docs/my photo.png> 'first\n> >   second'",
		"![alt][id]\n\n- [id]:\n    <docs/my photo.png> (caption)",
	} {
		var parser md.Parser
		readImage := func(source string) (string, string) {
			t.Helper()
			doc, err := parser.ParseDocument(source)
			if err != nil {
				t.Fatal(err)
			}
			img, ok := doc.Root.FirstChild().FirstChild().(*ast.Image)
			if !ok {
				t.Fatalf("Markdown no longer resolves the copied image: %q", source)
			}
			return img.Destination.Value(doc.Bytes), img.Title.Value(doc.Bytes)
		}
		destination, title := readImage(original)
		selected := composerEditorText(original, nil).Slice(0, 1)
		body, _ := composerEditorSnapshot(selected, "", nil)
		copied := copyComposerImageDefinitions(body, original, selected)
		pasted := composerEditorText(copied, nil)
		sent, _ := composerEditorSnapshot(pasted, copied, nil)
		if gotDestination, gotTitle := readImage(sent); gotDestination != destination || gotTitle != title {
			t.Errorf("copy and paste changed destination or title: got (%q, %q), want (%q, %q)", gotDestination, gotTitle, destination, title)
		}
	}
}

// Definitions must remain separate from the selected image paragraph after editing.
func TestComposerReferenceImagesRetainContainerDefinitionBoundaries(t *testing.T) {
	for _, original := range []string{
		"> ![x][ref]\n>\n> [ref]: a.png",
		"- ![x][ref]\n\n  [ref]: a.png",
		"> - ![x][ref]\n>\n>   [ref]: a.png",
		"> > ![x][ref]\n> >\n> > [ref]: a.png",
	} {
		text := composerEditorText(original, nil)
		exported, _ := composerEditorSnapshot(text, original, nil)
		if normalized := strings.ReplaceAll(exported, "> \n", ">\n"); normalized != original {
			t.Errorf("definition left its original container: got %q, want %q", exported, original)
		}
		if !slices.ContainsFunc(composerMediaSpans(exported), func(span composerInlineSpan) bool {
			image, ok := span.data.(*composerMarkdownImage)
			return ok && image.definition == "ref"
		}) {
			t.Errorf("export stopped resolving %q as an image: %q", original, exported)
		}
	}
}

func TestComposerReferenceImageDefinitionBeforeFormattedText(t *testing.T) {
	for _, original := range []string{
		"![a][image]\n\n[image]: a.png\n[read more](https://example.com)",
		"![a][image]\n\n[image]: <a_b.png> \"$x$ and [label]\"\n**More**",
		"> ![a][image]\n>\n> [image]: a.png\n> [read more](https://example.com)",
	} {
		var editor composerEditor
		editor.load(original, nil)
		exported, _ := composerEditorSnapshot(editor.doc.Text(), original, nil)
		if !strings.HasPrefix(original, "> ") && exported != original {
			t.Errorf("export changed the definition or adjacent text: got %q, want %q", exported, original)
		}
		if !slices.ContainsFunc(composerMediaSpans(exported), func(span composerInlineSpan) bool {
			image, ok := span.data.(*composerMarkdownImage)
			return ok && image.definition == "image"
		}) {
			t.Errorf("export no longer resolves the image: %q", exported)
		}
		if strings.HasPrefix(original, "> ") {
			var p md.Parser
			doc, err := p.ParseDocument(exported)
			if err != nil {
				t.Fatal(err)
			}
			if block, ok := doc.Root.FirstChild().(*ast.Blockquote); !ok || block.NextSibling() != nil {
				t.Errorf("export moved text outside its quote: %q", exported)
			}
		}
	}

	const original = "![a][image]\n\n[image]: a.png\n[read more](https://example.com)"
	var editor composerEditor
	editor.load(original, nil)
	text := editor.doc.Text().String()
	at := utf8.RuneCountInString(text[:strings.Index(text, "a.png")])
	editor.doc.Edit(func(edit *rt.Edit) { edit.ReplaceString(at, at+1, "b", rt.Attributes{}) })
	exported, _ := composerEditorSnapshot(editor.doc.Text(), original, nil)
	if want := strings.Replace(original, "a.png", "b.png", 1); exported != want {
		t.Errorf("editing the target did not update the outgoing Markdown: got %q, want %q", exported, want)
	}
}

func TestLongPastePreservesSelectedCodePosition(t *testing.T) {
	const original = "```go\nleftXright\n```"
	body := strings.Repeat("x", 1001)
	data := transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte(body))))
	for _, command := range []string{"paste", "pasteAndMatchStyle"} {
		var editor composerEditor
		editor.load(original, nil)
		editor.doc.SetSelection(4, 5)
		pasteComposerText(editor.doc, data, "", command, func(string) { t.Fatal("code became a separate attachment") })
		got, _ := composerEditorSnapshot(editor.doc.Text(), original, nil)
		if got != strings.Replace(original, "X", body, 1) {
			t.Fatalf("%s changed the submitted code block", command)
		}
	}
}
