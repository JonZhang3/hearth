package main

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"net/url"
	"testing"

	n "github.com/egoist/mygo/ui"
)

func TestChatMarkdownImageCannotReadOutsideItsWorkspace(t *testing.T) {
	for _, input := range []string{"/private.png", "%2Fprivate.png", "%2e%2e/private.png", "folder/../../private.png", "//host/image.png", "folder%5cprivate.png"} {
		target, err := url.Parse(input)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := chatMarkdownWorkspaceImagePath("workspace", target); err == nil {
			t.Fatalf("Workspace image escaped its relative path: %q -> %q", input, got)
		}
	}
	target, err := url.Parse("docs/image%20one.png")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := chatMarkdownWorkspaceImagePath("workspace", target); err != nil || got != "docs/image one.png" {
		t.Fatalf("normal Workspace image was unavailable: %q, %v", got, err)
	}
}

func TestChatMarkdownImageBoundsDecodedMemoryAndPreservesAspectRatio(t *testing.T) {
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 160, 80))); err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{
		encoded.Bytes(),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="160" height="80"><rect width="160" height="80" fill="red"/></svg>`),
	} {
		result, err := decodeChatMarkdownImage(data, 64)
		if err != nil {
			t.Fatal(err)
		}
		if width, height := n.ImageSize(result); width != 64 || height != 32 {
			t.Fatalf("the display preview retained source pixels or lost its aspect ratio: %v×%v", width, height)
		}
	}
	header := bytes.Clone(encoded.Bytes()[:33])
	binary.BigEndian.PutUint32(header[16:20], 1<<16)
	binary.BigEndian.PutUint32(header[20:24], 1<<16)
	binary.BigEndian.PutUint32(header[29:33], crc32.ChecksumIEEE(header[12:29]))
	if _, err := decodeChatMarkdownImage(header, 64); err == nil {
		t.Fatal("an oversized raster header bypassed the decoded pixel budget")
	}
}
