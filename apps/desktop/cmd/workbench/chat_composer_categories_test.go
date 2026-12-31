package main

import (
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// The arrows go around the groups with a match and leave the caret alone only when
// there is one. A group that what was typed empties gives way to all groups, so that
// Return never sends the message by surprise, and comes back with its matches.
func TestComposerCategories(t *testing.T) {
	s := &chatComposerMenuState{trigger: '@', groups: composerReferenceGroups(nil, nil, []c.ChatPlugin{{ID: "github"}}),
		files: []c.ChatPathMatch{{Path: "a"}}, chats: []c.ChatReferenceMatch{{ThreadID: "chat"}}}
	for _, test := range []struct {
		step int
		want string
	}{{1, "files"}, {1, "chats"}, {1, ""}, {-1, "chats"}} {
		if !s.switchCategory(test.step) || s.shownCategory() != test.want {
			t.Fatalf("step %d shows %q, want %q", test.step, s.shownCategory(), test.want)
		}
	}
	chats := s.chats
	if s.chats = nil; s.shownCategory() != "" {
		t.Error("a group without a match is shown")
	}
	if s.chats = chats; s.shownCategory() != "chats" {
		t.Error("the chosen group did not come back")
	}
	if s.files, s.chats = nil, nil; s.switchCategory(1) {
		t.Error("an arrow is taken with nothing to switch between")
	}
}
