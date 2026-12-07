package jsonlines

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestLargeFrameDoesNotBecomeTheConnectionBuffer(t *testing.T) {
	large := strings.Repeat("x", 128<<10)
	input := strings.NewReader(large + "\r\n\r\nsmall\nfinal")
	reader := NewReader(input, len(large)+2)

	for _, want := range []string{large, "", "small", "final"} {
		frame, err := reader.ReadFrame()
		if err != nil || string(frame) != want {
			t.Fatalf("want frame of length %d, got %d with error %v", len(want), len(frame), err)
		}
		if len(want) < len(large) && cap(frame) >= len(large) {
			t.Fatal("a small frame still uses the large frame's buffer")
		}
	}
	if _, err := reader.ReadFrame(); err != io.EOF {
		t.Fatalf("want EOF after the unterminated final frame, got %v", err)
	}
}

func TestFrameLimitAppliesAcrossReadChunks(t *testing.T) {
	const limit = 8192
	for _, terminator := range []string{"", "\n"} {
		allowed := NewReader(strings.NewReader(strings.Repeat("x", limit-1)+terminator), limit)
		if frame, err := allowed.ReadFrame(); err != nil || len(frame) != limit-1 {
			t.Fatalf("largest supported frame: got %d bytes, error %v", len(frame), err)
		}
		rejected := NewReader(strings.NewReader(strings.Repeat("x", limit)+terminator), limit)
		if _, err := rejected.ReadFrame(); !errors.Is(err, errFrameTooLarge) {
			t.Fatalf("oversized frame must fail, got %v", err)
		}
	}
}
