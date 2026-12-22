package core

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ChatDraftWorktreeBound reports whether changing Worktree would leave the
// draft pointing at context owned by a different Worktree.
func ChatDraftWorktreeBound(raw json.RawMessage) bool {
	var draft struct {
		Contexts      []json.RawMessage          `json:"contexts"`
		References    *chatReferenceRanges       `json:"inlineReferences"`
		SourcePlan    json.RawMessage            `json:"sourcePlan"`
		NativeCommand json.RawMessage            `json:"nativeCommand"`
		Interactions  map[string]json.RawMessage `json:"interactions"`
	}
	if len(raw) == 0 {
		return false
	}
	if err := json.Unmarshal(raw, &draft); err != nil {
		return true
	}
	present := func(value json.RawMessage) bool {
		return len(value) != 0 && !bytes.Equal(bytes.TrimSpace(value), []byte("null"))
	}
	return len(draft.Contexts) != 0 || draft.References != nil && len(draft.References.Ranges) != 0 ||
		present(draft.SourcePlan) || present(draft.NativeCommand) || len(draft.Interactions) != 0
}

// ChatInline identifies semantic text without persisting editor state.
type ChatInline struct {
	ContextID  string `json:"contextId,omitempty"`
	Invocation string `json:"invocation,omitempty"`
	Start      int    `json:"start"`
	End        int    `json:"end"`
}

// ChatPastedRange marks text of a message that was pasted as one block, in
// UTF-16 units. The message's text stays whole for the Provider.
type ChatPastedRange struct {
	ID    string `json:"id"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

type chatReferenceRanges struct {
	Version int          `json:"version"`
	Ranges  []ChatInline `json:"ranges"`
}

// ChatDocument retains fields owned by attachments and other Composer features.
type ChatDocument struct {
	Fields   map[string]json.RawMessage
	Contexts []c.ChatFileContext
	Inline   []ChatInline
	Pasted   []ChatPastedRange
}

func ReadChatDocument(text string, raw json.RawMessage) ChatDocument {
	d := ChatDocument{Fields: map[string]json.RawMessage{}}
	_ = json.Unmarshal(raw, &d.Fields)
	if d.Fields == nil {
		d.Fields = map[string]json.RawMessage{}
	}
	_ = json.Unmarshal(d.Fields["contexts"], &d.Contexts)
	var refs chatReferenceRanges
	_ = json.Unmarshal(d.Fields["inlineReferences"], &refs)
	if refs.Version == 1 {
		d.Inline = refs.Ranges
	}
	if _, explicit := d.Fields["inlineReferences"]; !explicit {
		for _, ctx := range d.Contexts {
			if ctx.Kind != "file" || ctx.Label == "" {
				continue
			}
			count := 0
			for _, other := range d.Contexts {
				if other.Label == ctx.Label {
					count++
				}
			}
			token := "@" + ctx.Label
			at := strings.Index(text, token)
			if count != 1 || at < 0 || strings.Contains(text[at+1:], token) {
				continue
			}
			before, after := []rune(text[:at]), []rune(text[at+len(token):])
			if len(before) > 0 && !unicode.IsSpace(before[len(before)-1]) || len(after) > 0 && !unicode.IsSpace(after[0]) {
				continue
			}
			start := UTF16Length(text[:at])
			d.Inline = append(d.Inline, ChatInline{ContextID: ctx.ID, Start: start, End: start + UTF16Length(token)})
		}
	}
	var skills []ChatInline
	_ = json.Unmarshal(d.Fields["inlineSkills"], &skills)
	d.Inline = append(d.Inline, skills...)
	slices.SortStableFunc(d.Inline, func(a, b ChatInline) int { return a.Start - b.Start })
	u := utf16.Encode([]rune(text))
	last := 0
	d.Inline = slices.DeleteFunc(d.Inline, func(s ChatInline) bool {
		token := ""
		if s.ContextID != "" {
			if ctx := d.Context(s.ContextID); ctx != nil {
				token = "@" + ctx.Label
			}
		} else if s.Invocation != "" {
			token = "/" + s.Invocation
		}
		if token == "" || s.Start < last || s.End <= s.Start || s.End > len(u) || string(utf16.Decode(u[s.Start:s.End])) != token {
			return true
		}
		last = s.End
		return false
	})
	_ = json.Unmarshal(d.Fields["pastedRanges"], &d.Pasted)
	slices.SortStableFunc(d.Pasted, func(a, b ChatPastedRange) int { return a.Start - b.Start })
	last = 0
	d.Pasted = slices.DeleteFunc(d.Pasted, func(p ChatPastedRange) bool {
		if p.ID == "" || p.Start < last || p.End <= p.Start || p.End > len(u) {
			return true
		}
		last = p.End
		return false
	})
	return d
}

// ChatPastedText is one pasted block of a message.
type ChatPastedText struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// SplitChatPastes separates a message's pasted blocks from what was typed
// around them, rebasing the document onto the typed text.
func SplitChatPastes(text string, raw json.RawMessage) (string, json.RawMessage, []ChatPastedText) {
	if !bytes.Contains(raw, []byte(`"pastedRanges"`)) {
		return text, raw, nil
	}
	doc := ReadChatDocument(text, raw)
	ranges := doc.Pasted
	doc.Pasted = nil
	if len(ranges) == 0 {
		return text, doc.Encode(), nil
	}
	u := utf16.Encode([]rune(text))
	separator := utf16.Encode([]rune("\n\n"))
	pastes := make([]ChatPastedText, len(ranges))
	for i := len(ranges) - 1; i >= 0; i-- {
		p := ranges[i]
		pastes[i] = ChatPastedText{ID: p.ID, Text: string(utf16.Decode(u[p.Start:p.End]))}
		// The blank line that joined the block to the rest goes with it,
		// unless it belongs to the block before.
		start, end, floor := p.Start, p.End, 0
		if i > 0 {
			floor = ranges[i-1].End
		}
		if start-2 >= floor && slices.Equal(u[start-2:start], separator) {
			start -= 2
		} else if start == 0 && end+2 <= len(u) && slices.Equal(u[end:end+2], separator) {
			end += 2
		}
		doc.Replace(start, end, 0)
		u = slices.Delete(u, start, end)
	}
	return string(utf16.Decode(u)), doc.Encode(), pastes
}

// FoldChatPastes turns a message back into a Composer draft, its pasted blocks
// beside the typed text.
func FoldChatPastes(text string, raw json.RawMessage) (string, json.RawMessage) {
	body, document, pastes := SplitChatPastes(text, raw)
	if len(pastes) == 0 {
		return body, document
	}
	fields := map[string]json.RawMessage{}
	_ = json.Unmarshal(document, &fields)
	fields["pastedTexts"], _ = json.Marshal(pastes)
	document, _ = json.Marshal(fields)
	return body, document
}

func (d ChatDocument) Context(id string) *c.ChatFileContext {
	for i := range d.Contexts {
		if d.Contexts[i].ID == id {
			return &d.Contexts[i]
		}
	}
	return nil
}

func (d ChatDocument) Encode() json.RawMessage {
	if len(d.Fields) == 0 && len(d.Contexts) == 0 && len(d.Inline) == 0 && len(d.Pasted) == 0 {
		return nil
	}
	fields := map[string]json.RawMessage{}
	for k, v := range d.Fields {
		fields[k] = v
	}
	fields["version"] = json.RawMessage("1")
	if fields["images"] == nil {
		fields["images"] = json.RawMessage("[]")
	}
	contexts := d.Contexts
	if contexts == nil {
		contexts = []c.ChatFileContext{}
	}
	// Preserve opaque context fields, including Browser annotation metadata.
	var original []json.RawMessage
	_ = json.Unmarshal(fields["contexts"], &original)
	byID := map[string]json.RawMessage{}
	for _, raw := range original {
		var id struct{ ID string }
		if json.Unmarshal(raw, &id) == nil {
			byID[id.ID] = raw
		}
	}
	items := make([]json.RawMessage, 0, len(contexts))
	for _, ctx := range contexts {
		raw := byID[ctx.ID]
		if raw == nil {
			raw, _ = json.Marshal(ctx)
		}
		items = append(items, raw)
	}
	fields["contexts"], _ = json.Marshal(items)
	refs := chatReferenceRanges{Version: 1, Ranges: []ChatInline{}}
	var skills []ChatInline
	for _, span := range d.Inline {
		if span.ContextID != "" {
			refs.Ranges = append(refs.Ranges, span)
		} else {
			skills = append(skills, span)
		}
	}
	fields["inlineReferences"], _ = json.Marshal(refs)
	delete(fields, "inlineSkills")
	if len(skills) > 0 {
		fields["inlineSkills"], _ = json.Marshal(skills)
	}
	delete(fields, "pastedRanges")
	if len(d.Pasted) > 0 {
		fields["pastedRanges"], _ = json.Marshal(d.Pasted)
	}
	out, _ := json.Marshal(fields)
	return out
}

// Replace rebases intact references and removes references intersecting an edit.
func (d *ChatDocument) Replace(start, end, inserted int) {
	delta := inserted - (end - start)
	removed := map[string]bool{}
	d.Inline = slices.DeleteFunc(d.Inline, func(s ChatInline) bool {
		if s.Start < end && s.End > start {
			removed[s.ContextID] = true
			return true
		}
		return false
	})
	for i := range d.Inline {
		if d.Inline[i].Start >= end {
			d.Inline[i].Start += delta
			d.Inline[i].End += delta
		}
	}
	d.Contexts = slices.DeleteFunc(d.Contexts, func(c c.ChatFileContext) bool {
		return removed[c.ID] && !slices.ContainsFunc(d.Inline, func(s ChatInline) bool { return s.ContextID == c.ID })
	})
	d.replacePasted(start, end, inserted)
}

// replacePasted keeps a block over the text it still holds: an edit inside it
// stays part of it, and one across its edge leaves it the rest.
func (d *ChatDocument) replacePasted(start, end, inserted int) {
	delta := inserted - (end - start)
	d.Pasted = slices.DeleteFunc(d.Pasted, func(p ChatPastedRange) bool { return start <= p.Start && end >= p.End })
	for i := range d.Pasted {
		p := &d.Pasted[i]
		switch {
		case start >= p.End:
		case end <= p.Start:
			p.Start += delta
			p.End += delta
		case start < p.Start:
			p.Start = start + inserted
			p.End += delta
		case end > p.End:
			p.End = start
		default:
			p.End += delta
		}
	}
}

// chatTextChange is the single replacement, in UTF-16 units, that turns before
// into after.
func chatTextChange(before, after string) (start, end, inserted int) {
	a, b := []rune(before), []rune(after)
	left := 0
	for left < len(a) && left < len(b) && a[left] == b[left] {
		left++
	}
	x, y := len(a), len(b)
	for x > left && y > left && a[x-1] == b[y-1] {
		x--
		y--
	}
	start = UTF16Length(string(a[:left]))
	return start, start + UTF16Length(string(a[left:x])), UTF16Length(string(b[left:y]))
}

// RebaseChatDocument adjusts semantic offsets after a native editor change.
func RebaseChatDocument(before, after string, raw json.RawMessage) json.RawMessage {
	if before == after || len(raw) == 0 {
		return raw
	}
	d := ReadChatDocument(before, raw)
	d.Replace(chatTextChange(before, after))
	var command string
	if json.Unmarshal(d.Fields["nativeCommand"], &command) == nil && after != "/"+command && !strings.HasPrefix(after, "/"+command+" ") {
		delete(d.Fields, "nativeCommand")
	}
	return d.Encode()
}

// TrimChatDocument rebases ranges when submission trims both ends of the text.
func TrimChatDocument(before, after string, raw json.RawMessage) json.RawMessage {
	if before == after || len(raw) == 0 {
		return raw
	}
	if after == "" {
		doc := ReadChatDocument(before, raw)
		doc.Replace(0, UTF16Length(before), 0)
		return doc.Encode()
	}
	leading := UTF16Length(before) - UTF16Length(strings.TrimLeftFunc(before, unicode.IsSpace))
	doc := ReadChatDocument(before, raw)
	doc.Replace(leading+UTF16Length(after), UTF16Length(before), 0)
	doc.Replace(0, leading, 0)
	return doc.Encode()
}

// PrependChatDraft puts one Composer draft before another, keeping the text,
// references, attachments and pasted blocks of both.
func PrependChatDraft(text string, raw json.RawMessage, after string, afterRaw json.RawMessage) (string, json.RawMessage) {
	doc, rest := ReadChatDocument(text, raw), ReadChatDocument(after, afterRaw)
	body := text
	if after != "" {
		if body != "" {
			body += "\n\n"
		}
		shift := UTF16Length(body)
		body += after
		for _, span := range rest.Inline {
			span.Start, span.End = span.Start+shift, span.End+shift
			doc.Inline = append(doc.Inline, span)
		}
	}
	for _, ctx := range rest.Contexts {
		if doc.Context(ctx.ID) == nil {
			doc.Contexts = append(doc.Contexts, ctx)
		}
	}
	for key, value := range rest.Fields {
		switch key {
		case "contexts", "images", "files", "pastedTexts":
			var items, more []json.RawMessage
			_ = json.Unmarshal(doc.Fields[key], &items)
			_ = json.Unmarshal(value, &more)
			ids := map[string]bool{}
			for _, item := range items {
				ids[documentItemID(item)] = true
			}
			for _, item := range more {
				if !ids[documentItemID(item)] {
					items = append(items, item)
				}
			}
			doc.Fields[key], _ = json.Marshal(items)
		default:
			if doc.Fields[key] == nil {
				doc.Fields[key] = value
			}
		}
	}
	doc.SettleNativeCommand(body)
	return body, doc.Encode()
}

// SettleNativeCommand drops the Provider command once the text no longer
// starts with it.
func (d *ChatDocument) SettleNativeCommand(text string) {
	var command string
	if json.Unmarshal(d.Fields["nativeCommand"], &command) == nil {
		value := strings.TrimLeft(text, " \t\n")
		if value != "/"+command && !strings.HasPrefix(value, "/"+command+" ") {
			delete(d.Fields, "nativeCommand")
		}
	}
}

func documentItemID(raw json.RawMessage) string {
	var item struct{ ID string }
	_ = json.Unmarshal(raw, &item)
	return item.ID
}
