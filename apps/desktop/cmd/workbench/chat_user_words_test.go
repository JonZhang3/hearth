package main

import (
	"slices"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A row under a child's task leads only to messages that the main chat still has.
func TestForwardedWordsLeadToMessagesStillThere(t *testing.T) {
	d, main := &desktop{}, &chatView{}
	d.chat.views = map[string]*chatView{"main": main}
	words := c.AgentUserMessages{ThreadID: "main", Items: []c.AgentUserMessage{{ID: "answer", Question: "Which format?"}, {ID: "first"}, {ID: "second"}}}
	check := func(name, first string, ids ...string) {
		t.Helper()
		if got := d.forwarded(words); got.first != first || !slices.Equal(got.ids, ids) {
			t.Fatalf("%s: got %+v", name, got)
		}
	}
	check("an index not loaded yet hides nothing", "first", "first", "second")
	main.minimap.questions.index = &c.ChatQuestionIndex{Items: []c.ChatQuestionIndexItem{{MessageID: "second"}}, NextCursor: &c.ChatQuestionCursor{}}
	check("nor does one that goes on", "first", "first", "second")
	main.minimap.questions.index.NextCursor = nil
	check("a message taken back", "second", "second")
	main.minimap.questions.index.Items = nil
	check("only an answer left", "")
}
