package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"slices"
	"strings"
)

// Folded text belongs to an unsent draft; the desktop expands it before dispatch.
func hasChatDraftContent(text string, raw json.RawMessage) bool {
	if hasChatSubmissionContent(text, raw) {
		return true
	}
	var doc struct{ PastedTexts []json.RawMessage }
	return json.Unmarshal(raw, &doc) == nil && len(doc.PastedTexts) > 0
}

func hasChatSubmissionContent(text string, raw json.RawMessage) bool {
	if strings.TrimSpace(text) != "" {
		return true
	}
	var document struct {
		Contexts, Images, Files, InlineSkills []json.RawMessage
		NativeCommand                         string
		SourcePlan                            json.RawMessage
	}
	if len(raw) > 0 && json.Unmarshal(raw, &document) != nil {
		return true
	}
	return len(document.Contexts) > 0 || len(document.Images) > 0 || len(document.Files) > 0 || len(document.InlineSkills) > 0 || document.NativeCommand != "" || len(document.SourcePlan) > 0 && string(document.SourcePlan) != "null"
}

func (service *ChatService) RestoreSubmission(threadID, commandID string, revision int64, retain bool) (*c.ChatThreadSnapshot, error) {
	err := service.storage.mutateChat(threadID, func(thread *c.ChatThread, write *chatWrite) error {
		index := slices.IndexFunc(thread.ComposerSubmissions, func(submission c.ChatComposerSubmission) bool { return submission.CommandID == commandID })
		if index < 0 {
			return sshPromptError("CHAT_SUBMISSION_NOT_FOUND", "Submission not found.")
		}
		submission := &thread.ComposerSubmissions[index]
		if submission.Recovery != "pending" {
			return nil
		}
		if submission.Status != "failed" && submission.Status != "cancelled" {
			return sshPromptError("CHAT_SUBMISSION_PENDING", "The submission has not settled.")
		}
		message, err := service.storage.chatMessageLocked(submission.MessageID)
		if err != nil {
			return err
		}
		if retain {
			if message == nil {
				write.Messages = append(write.Messages, c.ChatMessage{ID: submission.MessageID, ThreadID: threadID, Role: "user", Source: "user", Stream: "assistant", Ordinal: thread.NextOrdinal, Content: submission.Content, Document: submission.Document, Status: "failed", CreatedAt: submission.CreatedAt, UpdatedAt: chatNow()})
				thread.MessageCount++
				thread.NextOrdinal++
			}
			submission.Recovery = "retained"
			return nil
		}
		if revision < 0 || thread.DraftRevision != revision || hasChatDraftContent(thread.Draft, thread.DraftDocument) {
			return sshPromptError("CHAT_DRAFT_BUSY", "The Composer contains a newer draft.")
		}
		var raw string
		if err = service.storage.conn.QueryRowContext(context.Background(), `SELECT original_json FROM chat_composer_submissions WHERE command_id=? AND thread_id=?`, commandID, threadID).Scan(&raw); err != nil {
			return err
		}
		var original c.ChatSendInput
		if err = json.Unmarshal([]byte(raw), &original); err != nil {
			return err
		}
		if original.ComposerDraft == nil {
			return errors.New("Original draft not found")
		}
		thread.Draft = original.ComposerDraft.Text
		thread.DraftDocument = original.ComposerDraft.Document
		thread.DraftRevision++
		if message != nil && message.TurnID == "" && !slices.Contains(thread.FailedComposerMessageIDs, message.ID) {
			thread.FailedComposerMessageIDs = append(thread.FailedComposerMessageIDs, message.ID)
		}
		if thread.IsSideChat() {
			_, err := service.storage.conn.ExecContext(context.Background(), `UPDATE chat_side_references SET retry_revision=? WHERE thread_id=? AND command_id=?`, thread.DraftRevision, thread.ID, commandID)
			if err != nil {
				return err
			}
		}
		submission.Recovery = "restored"
		return nil
	})
	if err != nil {
		return nil, err
	}
	return service.publish(threadID)
}
