package contracts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// ChatRemoteAdoptMethod hands a desktop-held, unsent SSH Chat to the Relay that
// executes it. Thread keeps its identity, configuration and draft revision;
// Sequence is the desktop's latest snapshot sequence for that Thread, so the
// Relay's snapshots continue from it instead of appearing stale. The desktop
// keeps placing the Chat's Tab.
const ChatRemoteAdoptMethod = "chat.thread.adopt"

type ChatRemoteAdoptInput struct {
	Thread   ChatThread `json:"thread"`
	Sequence int64      `json:"sequence"`
}

// Valid accepts only an unsent, unarchived Thread whose execution state has not started.
func (input ChatRemoteAdoptInput) Valid() error {
	t := input.Thread
	switch {
	case t.ID == "" || t.WorktreeID == "" || t.WorktreeID == "standalone":
		return errors.New("Chat identity and SSH Worktree required")
	case input.Sequence < 0:
		return errors.New("invalid Chat sequence")
	case t.MessageCount != 0 || t.LatestTurn != nil || t.ActiveTurnID != nil || t.ConfigurationLocked:
		return errors.New("only an unsent Chat can move to its SSH host")
	case t.ArchivedAt != nil || len(t.ArchiveOperation) > 0 && string(t.ArchiveOperation) != "null":
		return errors.New("an archived Chat cannot move to its SSH host")
	case t.ParentThreadID != nil || t.CreatedBy == "agent":
		return errors.New("only a user Chat can move to its SSH host")
	case (t.ProviderInstanceID == nil) != (t.ModelID == nil):
		return errors.New("Provider and model must be selected together")
	}
	return nil
}

// Attachments reach the host in chunks below the Relay frame limit, then the
// host imports the assembled file exactly as a desktop import would.
const (
	ChatAttachmentUploadChunkMethod  = "chat.attachments.uploadChunk"
	ChatAttachmentUploadCommitMethod = "chat.attachments.commitUpload"
	// A file above ChatAttachmentRelayLimit goes over an SSH channel of its own,
	// into a staging file that the host names, so it neither fills the host's
	// memory nor holds up the Relay.
	ChatAttachmentUploadBeginMethod  = "chat.attachments.beginUpload"
	ChatAttachmentUploadCancelMethod = "chat.attachments.cancelUpload"
	ChatAttachmentRelayLimit         = 45 * 1024 * 1024
)

type ChatAttachmentUploadBegin struct {
	ThreadID string `json:"threadId"`
	UploadID string `json:"uploadId"`
	Size     int    `json:"size,omitempty"`
}

// ChatRemoteChoices goes along with every request that can start a Turn on an
// SSH host, with the desktop settings that govern the Chat there.
type ChatRemoteChoices struct {
	ThreadID       string `json:"threadId"`
	SuggestionsOff *bool  `json:"suggestionsOff,omitempty"`
}

type ChatAttachmentUploadTarget struct {
	Path string `json:"path"`
}

type ChatAttachmentUploadChunk struct {
	ThreadID string `json:"threadId"`
	UploadID string `json:"uploadId"`
	Offset   int    `json:"offset"`
	Size     int    `json:"size"`
	Data     []byte `json:"data"`
}

// Valid bounds each chunk and the whole file to the desktop import limits.
func (input ChatAttachmentUploadChunk) Valid() bool {
	return input.ThreadID != "" && input.UploadID != "" && input.Size > 0 && input.Size <= ChatFileAttachmentLimit &&
		input.Offset >= 0 && input.Offset%ChatImageRelayChunkBytes == 0 && len(input.Data) > 0 &&
		len(input.Data) == min(ChatImageRelayChunkBytes, input.Size-input.Offset)
}

type ChatAttachmentUploadCommit struct {
	Replacement     string `json:"replacement,omitempty"`
	SeparateMessage bool   `json:"separateMessage,omitempty"`
	ThreadID        string `json:"threadId"`
	UploadID        string `json:"uploadId"`
	BatchID         string `json:"batchId,omitempty"`
	Name            string `json:"name"`
	Size            int    `json:"size"`
}

// IsRemoteChatExecutionMethod lists the Chat operations that run on the Relay
// owning an SSH Worktree Chat after it has been adopted there.
func IsRemoteChatExecutionMethod(method string) bool {
	switch method {
	case ChatRemoteAdoptMethod, "chat.turn.start", "chat.turn.interrupt", "chat.queue.action",
		"chat.approval.respond", "chat.userInput.respond", "chat.draft.update",
		"chat.thread.updateConfiguration", "chat.submission.restore", "chat.plan.dismiss",
		"chat.sessionAccess.inspect", ChatProviderSessionUnarchiveMethod, "chat.session.retry", "chat.thread.states",
		ChatAttachmentUploadChunkMethod, ChatAttachmentUploadCommitMethod,
		ChatAttachmentUploadBeginMethod, ChatAttachmentUploadCancelMethod, "chat.attachments.finishBatch",
		"chat.branch.create", ChatRewindMethod, "chat.editDraft.update",
		ChatSuggestionMethod, ChatSuggestionCancelMethod:
		return true
	}
	return IsRemoteChatComposerMethod(method) || IsRemoteChatAgentMethod(method)
}

// IsRemoteChatComposerMethod lists what a host-run Chat's Composer offers
// beyond sending: its Skills, side chats, compaction and MCP status.
func IsRemoteChatComposerMethod(method string) bool {
	switch method {
	case ChatSkillsListMethod, ChatSideCreateMethod, ChatSideDetachMethod, "chat.thread.compact", "chat.mcp.status":
		return true
	}
	return false
}

// IsRemoteChatAgentMethod lists child-agent views of a host-run Chat. They are
// identified by their parent Chat.
func IsRemoteChatAgentMethod(method string) bool {
	switch method {
	case "chat.agents.read", "chat.agents.watch", "chat.agents.unwatch", "chat.agents.action":
		return true
	}
	return false
}

func parseRemoteChatExecutionRequest(method string, raw json.RawMessage) (json.RawMessage, error) {
	switch method {
	case ChatRemoteAdoptMethod:
		var input ChatRemoteAdoptInput
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, err
		}
		if err := input.Valid(); err != nil {
			return nil, err
		}
		return json.Marshal(input)
	case ChatAttachmentUploadChunkMethod:
		var input ChatAttachmentUploadChunk
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, err
		}
		if !input.Valid() {
			return nil, errors.New("invalid Chat attachment chunk")
		}
		return json.Marshal(input)
	case ChatAttachmentUploadCommitMethod:
		var input ChatAttachmentUploadCommit
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, err
		}
		if input.ThreadID == "" || input.UploadID == "" || input.Name == "" || input.Size <= 0 {
			return nil, errors.New("invalid Chat attachment upload")
		}
		return json.Marshal(input)
	case ChatAttachmentUploadBeginMethod, ChatAttachmentUploadCancelMethod:
		var input ChatAttachmentUploadBegin
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, err
		}
		if input.ThreadID == "" || input.UploadID == "" || method == ChatAttachmentUploadBeginMethod && input.Size <= 0 {
			return nil, errors.New("invalid Chat attachment upload")
		}
		return json.Marshal(input)
	case ChatSuggestionMethod, ChatSuggestionCancelMethod:
		var input ChatSuggestionInput
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, err
		}
		if !input.Valid() {
			return nil, errors.New("invalid Chat suggestion request")
		}
		return json.Marshal(input)
	case "chat.thread.states":
		var input struct {
			ThreadIDs []string `json:"threadIds"`
		}
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, err
		}
		if len(input.ThreadIDs) == 0 || len(input.ThreadIDs) > 200 {
			return nil, errors.New("invalid Chat state request")
		}
		for _, id := range input.ThreadIDs {
			if id == "" {
				return nil, errors.New("invalid Chat state request")
			}
		}
		return json.Marshal(input)
	}
	params := readSchemaObject(raw)
	if method == ChatSkillsListMethod {
		// Skills belong to a Worktree and Provider; a new Chat has them too.
		params.text("worktreeId", 1, -1)
		params.text("providerInstanceId", 1, -1)
		return raw, params.err
	}
	// Child-agent views are identified by their parent Chat.
	key := "threadId"
	if IsRemoteChatAgentMethod(method) {
		key = "parentThreadId"
	}
	params.text(key, 1, -1)
	if params.err != nil {
		return nil, params.err
	}
	return raw, nil
}

func parseRemoteChatExecutionResult(method string, data []byte) (any, error) {
	switch method {
	case "chat.turn.start":
		var result ChatTurnStartResult
		err := json.Unmarshal(data, &result)
		if err == nil && result.CommandID == "" {
			err = errors.New("missing Chat command acknowledgement")
		}
		return &result, err
	case ChatAttachmentUploadCommitMethod:
		var result ChatAttachment
		err := json.Unmarshal(data, &result)
		if err == nil && (result.ID == "" || result.SizeBytes <= 0) {
			err = errors.New("invalid Chat attachment acknowledgement")
		}
		return &result, err
	case ChatAttachmentUploadBeginMethod:
		var result ChatAttachmentUploadTarget
		err := json.Unmarshal(data, &result)
		if err == nil && result.Path == "" {
			err = errors.New("invalid Chat attachment upload target")
		}
		return &result, err
	case "chat.turn.interrupt", ChatAttachmentUploadChunkMethod, ChatAttachmentUploadCancelMethod, "chat.attachments.finishBatch", "chat.agents.unwatch", ChatSuggestionCancelMethod:
		if !bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
			return nil, fmt.Errorf("invalid %s result", method)
		}
		return nil, nil
	case "chat.branch.create":
		var result ChatTabCreateResult
		err := json.Unmarshal(data, &result)
		if err == nil && (result.Snapshot == nil || result.Snapshot.Thread.ID == "") {
			err = fmt.Errorf("invalid %s result", method)
		}
		return &result, err
	case ChatSuggestionMethod:
		var result ChatSuggestion
		err := json.Unmarshal(data, &result)
		return result, err
	case "chat.agents.read":
		var result ChatAgentDetail
		err := json.Unmarshal(data, &result)
		return &result, err
	case "chat.agents.watch":
		var result bool
		err := json.Unmarshal(data, &result)
		return result, err
	case "chat.agents.action":
		var result ChatAgent
		err := json.Unmarshal(data, &result)
		return &result, err
	case "chat.sessionAccess.inspect", ChatProviderSessionUnarchiveMethod:
		var result ChatSessionAccess
		err := json.Unmarshal(data, &result)
		return result, err
	case ChatSkillsListMethod:
		var result []ChatResource
		err := json.Unmarshal(data, &result)
		return result, err
	case "chat.mcp.status":
		var result []ChatComposerMCPServer
		err := json.Unmarshal(data, &result)
		return result, err
	case "chat.thread.states":
		var result []ChatThread
		err := json.Unmarshal(data, &result)
		return result, err
	}
	var result ChatThreadSnapshot
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	if result.Thread.ID == "" {
		return nil, fmt.Errorf("invalid %s result", method)
	}
	return &result, nil
}
