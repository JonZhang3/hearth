package core

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"unicode/utf16"
)

// A pasted block shown apart from a message is exactly what the Provider was
// sent, whatever was typed around it and however the message is edited.
func TestPastedBlocksFollowTheirText(t *testing.T) {
	document := func(ranges ...ChatPastedRange) json.RawMessage {
		d := ChatDocument{Pasted: ranges}
		return d.Encode()
	}
	const sent = "看这个😀\n\nfirst paste\n\nsecond paste"
	raw := document(ChatPastedRange{"a", 7, 18}, ChatPastedRange{"b", 20, 32})
	for _, test := range []struct {
		name, text, body string
		raw              json.RawMessage
		pastes           []ChatPastedText
	}{
		{"as sent", sent, "看这个😀", raw, []ChatPastedText{{"a", "first paste"}, {"b", "second paste"}}},
		{"typed text edited", "看\n\nfirst paste\n\nsecond paste", "看", RebaseChatDocument(sent, "看\n\nfirst paste\n\nsecond paste", raw), []ChatPastedText{{"a", "first paste"}, {"b", "second paste"}}},
		{"block edited", "看这个😀\n\nfirst new paste\n\nsecond paste", "看这个😀", RebaseChatDocument(sent, "看这个😀\n\nfirst new paste\n\nsecond paste", raw), []ChatPastedText{{"a", "first new paste"}, {"b", "second paste"}}},
		{"block removed", "看这个😀\n\nsecond paste", "看这个😀", RebaseChatDocument(sent, "看这个😀\n\nsecond paste", raw), []ChatPastedText{{"b", "second paste"}}},
		{"trimmed", "paste", "", TrimChatDocument("  paste \n", "paste", document(ChatPastedRange{"a", 0, 9})), []ChatPastedText{{"a", "paste"}}},
		{"blocks joined", "abc\n\ndef", "", document(ChatPastedRange{"a", 0, 5}, ChatPastedRange{"b", 5, 8}), []ChatPastedText{{"a", "abc\n\n"}, {"b", "def"}}},
		{"out of range", "short", "short", document(ChatPastedRange{"a", 2, 90}), nil},
	} {
		body, typed, pastes := SplitChatPastes(test.text, test.raw)
		if body != test.body || !reflect.DeepEqual(pastes, test.pastes) {
			t.Errorf("%s: body %q, pastes %q", test.name, body, pastes)
		}
		if _, _, again := SplitChatPastes(body, typed); len(again) != 0 {
			t.Errorf("%s: the typed text still holds blocks", test.name)
		}
	}
}

// Taking a message back must not lose what the Composer already holds, point a
// reference at the wrong file, or run a command the text no longer starts with.
func TestMessageReturnsBeforeAnExistingDraft(t *testing.T) {
	file := func(id, path string) string {
		return `{"id":"` + id + `","kind":"file","label":"` + path + `","text":"` + path + `"}`
	}
	message := json.RawMessage(`{"version":1,"images":[{"id":"i1"}],"files":[{"id":"f1"}],"contexts":[` + file("a", "a.go") + `],
		"inlineReferences":{"version":1,"ranges":[{"contextId":"a","start":3,"end":8}]},"pastedTexts":[{"id":"p1","text":"one"}]}`)
	draft := json.RawMessage(`{"version":1,"images":[{"id":"i2"}],"contexts":[` + file("b", "b.go") + `],"nativeCommand":"review",
		"inlineReferences":{"version":1,"ranges":[{"contextId":"b","start":8,"end":13}]},"pastedTexts":[{"id":"p2","text":"two"}]}`)
	text, raw := PrependChatDraft("😀 @a.go", message, "/review @b.go", draft)
	if text != "😀 @a.go\n\n/review @b.go" {
		t.Fatalf("text = %q", text)
	}
	doc := ReadChatDocument(text, raw)
	var got []string
	units := utf16.Encode([]rune(text))
	for _, span := range doc.Inline {
		got = append(got, span.ContextID+string(utf16.Decode(units[span.Start:span.End])))
	}
	if !slices.Equal(got, []string{"a@a.go", "b@b.go"}) || len(doc.Contexts) != 2 {
		t.Fatalf("references = %v, contexts = %v", got, doc.Contexts)
	}
	for key, want := range map[string][]string{"images": {"i1", "i2"}, "files": {"f1"}, "pastedTexts": {"p1", "p2"}} {
		var items []struct{ ID string }
		_ = json.Unmarshal(doc.Fields[key], &items)
		ids := []string{}
		for _, item := range items {
			ids = append(ids, item.ID)
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("%s = %v, want %v", key, ids, want)
		}
	}
	if doc.Fields["nativeCommand"] != nil {
		t.Fatal("the draft's command would run on the returned message")
	}
}
