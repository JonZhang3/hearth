package core

import (
	"encoding/json"
	"reflect"
	"testing"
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
