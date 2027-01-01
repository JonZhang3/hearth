package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func (service *ChatService) openReplyFork(child c.ChatThread, input chatForkInput) (*c.ChatTabCreateResult, error) {
	if child.PlacedElsewhere {
		// The desktop that placed the source Chat places the fork.
		snapshot, err := service.storage.ReadChatSnapshot(child.ID, 25, nil)
		return &c.ChatTabCreateResult{Snapshot: snapshot}, err
	}
	return service.OpenTab(c.ChatTabOpenInput{WorktreeID: child.WorktreeID, ThreadID: child.ID, TabID: input.TabID, TargetGroupID: input.TargetGroupID, OpenMode: "pinned"})
}

func (s *SQLiteStorage) forkReplyLocked(thread c.ChatThread, id string) (*c.ChatMessage, error) {
	message, err := s.chatMessageLocked(id)
	if err != nil {
		return nil, err
	}
	if message == nil || message.ThreadID != thread.ID || message.Role != "assistant" || message.Stream != "assistant" || message.Status != "done" || message.Interrupted || message.TurnID == "" || len(thread.EditDraft) > 0 && string(thread.EditDraft) != "null" {
		return nil, errors.New("Only a completed assistant reply can be forked")
	}
	var later bool
	err = s.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM chat_messages WHERE thread_id=? AND json_extract(snapshot_json,'$.turnId')=? AND json_extract(snapshot_json,'$.role')='assistant' AND json_extract(snapshot_json,'$.stream')='assistant' AND json_extract(snapshot_json,'$.ordinal')>?)`, thread.ID, message.TurnID, message.Ordinal).Scan(&later)
	if err != nil {
		return nil, err
	}
	if later {
		return nil, errors.New("Select the final reply of the turn")
	}
	return message, nil
}

// Resolve the displayed reply against the Provider's current transcript. A
// repeated reply is ambiguous unless its native message or user boundary agrees.
func (service *ChatService) replyForkBoundary(ctx context.Context, thread c.ChatThread, reply c.ChatMessage, native *chatNativeSession) (chatEditBoundary, []c.ChatMessage, error) {
	var result chatEditBoundary
	invalid := errors.New("The Provider could not confirm the selected reply boundary")
	if native == nil || native.ResumeCursor == nil || thread.ProviderInstanceID == nil || native.ProviderInstanceID != *thread.ProviderInstanceID {
		return result, nil, invalid
	}
	id := native.NativeSessionID
	if id == "" {
		id = native.ResumeCursor.ThreadID
	}
	history, _, _, err := service.readProviderHistorySelection(ctx, c.ProviderHistoryRequest{WorktreeID: thread.WorktreeID, ProviderInstanceID: native.ProviderInstanceID, SessionKey: historyKey{id, native.account()}.encode()}, native)
	if err != nil {
		return result, nil, err
	}
	service.storage.mu.Lock()
	var raw string
	err = service.storage.conn.QueryRowContext(ctx, `SELECT snapshot_json FROM chat_messages WHERE thread_id=? AND json_extract(snapshot_json,'$.turnId')=? AND json_extract(snapshot_json,'$.role')='user' ORDER BY json_extract(snapshot_json,'$.ordinal') LIMIT 1`, thread.ID, reply.TurnID).Scan(&raw)
	service.storage.mu.Unlock()
	var before chatEditBoundary
	// A session copied after a compaction can open with a reply. Its turn has
	// no user message, so only the reply itself can identify it.
	if !errors.Is(err, sql.ErrNoRows) {
		if err != nil {
			return result, nil, err
		}
		var user c.ChatMessage
		if json.Unmarshal([]byte(raw), &user) != nil {
			return result, nil, invalid
		}
		_ = json.Unmarshal(user.EditBoundary, &before)
	}
	cameBack, err := service.storage.sessionLeftBefore(ctx, thread.ID, native.ResumeCursor.ThreadID, reply.Ordinal)
	if err != nil {
		return result, nil, err
	}
	var refs struct{ Provider, SessionID, ItemID string }
	_ = json.Unmarshal(reply.NativeRefs, &refs)
	// A turn can take more messages than the one that began it, such as the result
	// of an agent, which no boundary names. A reply of this very session that the
	// transcript has once needs none.
	same := func(row c.ChatMessage) bool {
		return row.Stream == "assistant" && row.Role == "assistant" && strings.TrimSpace(row.Content) == strings.TrimSpace(reply.Content)
	}
	once := refs.Provider == native.Provider && refs.SessionID == id
	for i, seen := 0, false; once && i < len(history.messages); i++ {
		if same(history.messages[i]) {
			once, seen = !seen, true
		}
	}
	match := -1
	var prompt *c.ChatMessage
	first := true
	for i, row := range history.messages {
		if row.Role == "user" {
			if i > 0 && history.messages[i-1].Role == "user" && len(row.EditBoundary) == 0 {
				continue // Another part of the same message, such as the list of models.
			}
			if prompt != nil {
				first = false
			}
			prompt = &history.messages[i]
			continue
		}
		if !same(row) {
			continue
		}
		var owner chatEditBoundary
		if prompt != nil {
			_ = json.Unmarshal(prompt.EditBoundary, &owner)
		}
		sameItem := reply.ItemID != "" && reply.ItemID == row.ItemID || refs.Provider == native.Provider && refs.SessionID == id && refs.ItemID == row.ItemID
		sameTurn := prompt != nil && before.Provider == native.Provider && before.SessionID == id && (before.Kind == "empty" && first && !cameBack || before.NativeID != "" && (before.Kind == "before-turn" && before.NativeID == row.TurnID || before.Kind == owner.Kind && before.NativeID == owner.NativeID))
		if !once && !sameItem && !sameTurn {
			continue
		}
		if match >= 0 {
			return result, nil, invalid
		}
		match = i
	}
	if match < 0 {
		return result, nil, invalid
	}
	selected := history.messages[match]
	entry, _, _ := strings.Cut(selected.ItemID, "/")
	nextUser := ""
	for _, row := range history.messages[match+1:] {
		if row.Role == "user" {
			nextUser, _, _ = strings.Cut(row.ItemID, "/")
			break
		}
		if row.Role == "assistant" && row.Stream == "assistant" {
			return result, nil, invalid
		}
	}
	result = chatEditBoundary{Provider: native.Provider, SourceThreadID: thread.ID, SessionID: id}
	switch native.Provider {
	case "codex":
		result.Kind, result.NativeID = "through-turn", selected.TurnID
	case "claude":
		result.Kind, result.NativeID = "through-message", entry
	case "pi":
		// The CLI forks before a user entry. Its clone command includes the active leaf.
		result.Kind, result.NativeID = "before-entry", nextUser
		if nextUser == "" {
			result.Kind, result.NativeID = "clone", entry
		}
	case "opencode":
		result.Kind, result.NativeID = "before-message", nextUser
	case "antigravity":
		// The item names the session, then the step.
		_, step, _ := strings.Cut(selected.ItemID, "/")
		step, _, _ = strings.Cut(step, "/")
		result.Kind, result.NativeID = "through-message", step
	case "grok":
		// Grok copies a session as it was before a message that began a turn, or
		// all of it. One that joined a turn has no number everywhere.
		prompt, numbered := strings.CutPrefix(nextUser, "prompt-")
		if nextUser != "" && !numbered {
			return result, nil, invalid
		}
		result.Kind, result.NativeID = "before-prompt", prompt
	default:
		return result, nil, invalid
	}
	if result.NativeID == "" && native.Provider != "opencode" && native.Provider != "grok" {
		return result, nil, invalid
	}
	return result, history.messages[:match+1], nil
}

// A Provider may accept a fork but return the entire transcript. Verify the
// new cursor before exposing the copied local timeline or allowing continuation.
func (service *ChatService) verifyReplyFork(ctx context.Context, source c.ChatThread, child chatNativeSession, prefix []c.ChatMessage) (map[string]chatEditBoundary, error) {
	var account *string
	_ = json.Unmarshal(child.ProviderAccountID, &account)
	history, _, _, err := service.readProviderHistorySelection(ctx, c.ProviderHistoryRequest{WorktreeID: source.WorktreeID, ProviderInstanceID: child.ProviderInstanceID, SessionKey: historyKey{child.NativeSessionID, account}.encode()}, &child)
	if err != nil {
		return nil, err
	}
	if len(history.messages) != len(prefix) {
		return nil, errors.New("Provider fork returned an unexpected conversation prefix")
	}
	boundaries := map[string]chatEditBoundary{}
	first := true
	for i, want := range prefix {
		got := history.messages[i]
		if got.Role != want.Role || got.Stream != want.Stream || got.Content != want.Content {
			return nil, errors.New("Provider fork returned a different conversation")
		}
		if got.Role != "user" {
			continue
		}
		var old, next chatEditBoundary
		if child.Provider == "codex" {
			old.Kind, old.NativeID = "before-turn", want.TurnID
			next.Kind, next.NativeID = "before-turn", got.TurnID
			if first {
				old.Kind, old.NativeID, next.Kind, next.NativeID = "empty", "", "empty", ""
			}
		} else {
			_ = json.Unmarshal(want.EditBoundary, &old)
			_ = json.Unmarshal(got.EditBoundary, &next)
		}
		if first && next.Kind != "" {
			boundaries["empty"] = chatEditBoundary{SourceThreadID: child.ThreadID, SessionID: child.NativeSessionID, Provider: child.Provider, Kind: "empty"}
		}
		first = false
		if old.Kind == "" || next.Kind == "" {
			continue
		}
		next.SourceThreadID, next.SessionID, next.Provider = child.ThreadID, child.NativeSessionID, child.Provider
		boundaries[old.Kind+old.NativeID] = next
	}
	return boundaries, nil
}
