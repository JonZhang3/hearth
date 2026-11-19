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

// ChatDraftWorkspaceBound reports whether changing Workspace would leave the
// draft pointing at context owned by a different Workspace.
func ChatDraftWorkspaceBound(raw json.RawMessage) bool {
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
type chatReferenceRanges struct {
	Version int          `json:"version"`
	Ranges  []ChatInline `json:"ranges"`
}

// ChatDocument retains fields owned by attachments and other Composer features.
type ChatDocument struct {
	Fields   map[string]json.RawMessage
	Contexts []c.ChatFileContext
	Inline   []ChatInline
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
	return d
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
	if len(d.Fields) == 0 && len(d.Contexts) == 0 && len(d.Inline) == 0 {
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
}

// RebaseChatDocument adjusts semantic offsets after a native editor change.
func RebaseChatDocument(before, after string, raw json.RawMessage) json.RawMessage {
	if before == after || len(raw) == 0 {
		return raw
	}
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
	d := ReadChatDocument(before, raw)
	start := UTF16Length(string(a[:left]))
	d.Replace(start, start+UTF16Length(string(a[left:x])), UTF16Length(string(b[left:y])))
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
