package main

import (
	"strings"
	"testing"
	"unicode/utf8"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo/transfer"
	rt "github.com/egoist/mygo/ui/richtext"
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
