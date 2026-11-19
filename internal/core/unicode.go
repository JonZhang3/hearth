package core

import (
	"fmt"
	"unicode/utf8"
)

// UTF16ToByte converts persisted Composer offsets to native UTF-8 positions.
// Invalid boundaries are rejected rather than splitting a surrogate pair.
func UTF16ToByte(text string, offset int) (int, error) {
	if offset < 0 || !utf8.ValidString(text) {
		return 0, fmt.Errorf("invalid text offset")
	}
	units := 0
	for index, r := range text {
		if units == offset {
			return index, nil
		}
		units++
		if r > 0xffff {
			units++
		}
		if units > offset {
			return 0, fmt.Errorf("offset splits a surrogate pair")
		}
	}
	if units == offset {
		return len(text), nil
	}
	return 0, fmt.Errorf("offset exceeds text length")
}

// ByteToUTF16 converts only valid UTF-8 boundaries; persisted offsets remain
// compatible with the Electron Composer and its Browser/Skill references.
func ByteToUTF16(text string, offset int) (int, error) {
	if offset < 0 || offset > len(text) || !utf8.ValidString(text) || !utf8.ValidString(text[:offset]) {
		return 0, fmt.Errorf("invalid UTF-8 boundary")
	}
	units := 0
	for _, r := range text[:offset] {
		units++
		if r > 0xffff {
			units++
		}
	}
	return units, nil
}
