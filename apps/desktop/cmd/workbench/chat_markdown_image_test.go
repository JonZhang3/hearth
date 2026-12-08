package main

import (
	"net/url"
	"testing"
)

func TestChatMarkdownImageCannotReadOutsideItsWorktree(t *testing.T) {
	for _, input := range []string{"/private.png", "%2Fprivate.png", "%2e%2e/private.png", "folder/../../private.png", "//host/image.png", "folder%5cprivate.png"} {
		target, err := url.Parse(input)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := chatMarkdownWorktreeImagePath("worktree", target); err == nil {
			t.Fatalf("Worktree image escaped its relative path: %q -> %q", input, got)
		}
	}
	target, err := url.Parse("docs/image%20one.png")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := chatMarkdownWorktreeImagePath("worktree", target); err != nil || got != "docs/image one.png" {
		t.Fatalf("normal Worktree image was unavailable: %q, %v", got, err)
	}
}
