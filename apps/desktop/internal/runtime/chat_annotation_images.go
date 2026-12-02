package runtime

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

type annotationPanel struct {
	number int
	id     string
	item   c.ChatAttachment
	ref    *c.ChatBrowserAnnotation
}

// Combine only views explicitly marked on the same frozen capture. The
// submitted document and the image references in history stay immutable.
func (service *ChatService) prepareAnnotationImages(input c.ChatSendInput) (c.ChatSendInput, map[string]codex.TurnInput, map[string]int) {
	var doc struct {
		Contexts []c.ChatFileContext
		Images   []c.ChatAttachment
	}
	if json.Unmarshal(input.Document, &doc) != nil || len(doc.Images) < 2 {
		return input, nil, nil
	}
	images := map[string]c.ChatAttachment{}
	for _, img := range doc.Images {
		images[img.ID] = img
	}
	uses := map[string]int{}
	for _, ref := range doc.Contexts {
		if a := ref.BrowserAnnotation; a != nil {
			uses[a.ImageID]++
		}
	}
	groups := map[string][]annotationPanel{}
	number := 0
	for _, ref := range doc.Contexts {
		a := ref.BrowserAnnotation
		if a == nil {
			continue
		}
		number++
		if a.CaptureID != "" && a.ImageID != "" && uses[a.ImageID] == 1 && images[a.ImageID].ID != "" {
			key := a.SourceTabID + "\x00" + a.CaptureID
			groups[key] = append(groups[key], annotationPanel{number, ref.ID, images[a.ImageID], a})
		}
	}
	omit := map[string]bool{}
	imagePanels := map[string]int{}
	overrides := map[string]codex.TurnInput{}
	for _, panels := range groups {
		if len(panels) < 2 {
			continue
		}
		combined := service.annotationPanelImage(input.ThreadID, panels)
		if combined == nil {
			continue
		}
		first := panels[0].item.ID
		overrides[first] = codex.TurnInput{Type: "image", URL: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(combined)}
		for _, p := range panels {
			if p.item.ID != first {
				omit[p.item.ID] = true
			}
			p.ref.ImageID = first
			imagePanels[p.id] = p.number
		}
	}
	if len(overrides) == 0 {
		return input, nil, nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(input.Document, &fields) != nil {
		return input, nil, nil
	}
	kept := doc.Images[:0]
	for _, img := range doc.Images {
		if !omit[img.ID] {
			kept = append(kept, img)
		}
	}
	fields["images"], _ = json.Marshal(kept)
	fields["contexts"], _ = json.Marshal(doc.Contexts)
	input.Document, _ = json.Marshal(fields)
	return input, overrides, imagePanels
}

func (service *ChatService) annotationPanelImage(thread string, panels []annotationPanel) []byte {
	const header = 24
	width, height := 0, 0
	var tiles []image.Image
	for _, panel := range panels {
		data, err := service.readChatImage(thread, panel.item)
		if err != nil {
			return nil
		}
		size, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil
		}
		width = max(width, size.Width)
		height += header + size.Height
		// Keep each crop at its original resolution. Large groups travel as
		// separate images to retain detail and bound decoder memory.
		if width > 4096 || height > 4096 || int64(width)*int64(height) > 4<<20 {
			return nil
		}
		tile, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil
		}
		tiles = append(tiles, tile)
	}
	sheet := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	y := 0
	for i, tile := range tiles {
		label := font.Drawer{Dst: sheet, Src: image.Black, Face: basicfont.Face7x13, Dot: fixed.P(6, y+17)}
		label.DrawString(fmt.Sprintf("#%d", panels[i].number))
		y += header
		size := tile.Bounds().Size()
		draw.Draw(sheet, image.Rect(0, y, size.X, y+size.Y), tile, tile.Bounds().Min, draw.Src)
		y += size.Y
	}
	var data bytes.Buffer
	if jpeg.Encode(&data, sheet, &jpeg.Options{Quality: 90}) != nil || data.Len() > c.ChatImageAttachmentLimit {
		return nil
	}
	return data.Bytes()
}
