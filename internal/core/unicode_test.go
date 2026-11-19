package core

import "testing"

// Native editing must retain the exact Unicode text selected by legacy inline
// references; splitting emoji would corrupt context boundaries on submission.
func TestDraftUnicodeReferenceBoundaries(t *testing.T) {
	text := "中😀 @file"
	start, err := UTF16ToByte(text, 4)
	if err != nil {
		t.Fatal(err)
	}
	end, err := UTF16ToByte(text, 9)
	if err != nil {
		t.Fatal(err)
	}
	if text[start:end] != "@file" {
		t.Fatal("inline context selects wrong text")
	}
	if _, err := UTF16ToByte(text, 2); err == nil {
		t.Fatal("surrogate pair split")
	}
	if _, err := ByteToUTF16(text, 4); err == nil {
		t.Fatal("UTF-8 rune split")
	}
	offset, err := ByteToUTF16(text, end)
	if err != nil || offset != 9 {
		t.Fatal("range cannot round trip")
	}
}
