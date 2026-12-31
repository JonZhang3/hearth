package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// AttachAccountLimits connects Chats to the account owner that records an
// account reaching its limit and, with automatic switching, picks the next.
func (service *ChatService) AttachAccountLimits(limits func(instance string, account *string, resetsAt *string, backend string) (ProviderAccountLimit, error)) {
	service.accountLimits = limits
}

// moveChatSession hands a Chat's Provider session to the account its next
// Turn runs on, and returns the session as it was if it moved. Every account
// of an instance reads the same conversations, so that Turn resumes the same
// session signed in as the other account.
func (s *SQLiteStorage) moveChatSession(id string) (*chatNativeSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	native, err := s.readChatNativeSessionLocked(id)
	if err != nil || native == nil {
		return nil, err
	}
	thread, err := s.chatThreadLocked(id)
	if err != nil {
		return nil, err
	}
	if thread.ProviderInstanceID == nil || native.ProviderInstanceID != *thread.ProviderInstanceID || equalChatAccounts(native.ProviderAccountID, thread.ProviderAccountID) {
		return nil, nil
	}
	previous := *native
	native.ProviderAccountID = thread.ProviderAccountID
	raw, err := json.Marshal(native)
	if err != nil {
		return nil, err
	}
	_, err = s.conn.ExecContext(context.Background(), `UPDATE provider_sessions SET snapshot_json=? WHERE thread_id=?`, string(raw), id)
	return &previous, err
}

// settleChatAccountLocked moves a Chat's session to the account chosen for
// its next Turn. The caller holds service.mu and nothing runs in the Chat: a
// Turn or compaction keeps the account it started with until it ends.
func (service *ChatService) settleChatAccountLocked(id string) *chatNativeSession {
	previous, err := service.storage.moveChatSession(id)
	if err != nil {
		log.Printf("Chat session did not move to its account: %v", err)
		return nil
	}
	if previous == nil || previous.Provider != "codex" || previous.ResumeCursor == nil || previous.ResumeCursor.ThreadID == "" {
		return previous
	}
	// Codex lets one app-server at a time load a thread.
	if h := service.runningCodexHost(previous.ProviderInstanceID, previous.account()); h != nil {
		go func() {
			defer h.release()
			// A Turn may already be back on this account.
			if !h.host.Owned(previous.ResumeCursor.ThreadID) {
				_ = h.evict(context.Background(), previous.ResumeCursor.ThreadID)
			}
		}()
	}
	return previous
}

// account is the account a session was last opened with, nil for the
// Provider's own sign-in.
func (native *chatNativeSession) account() *string {
	var account *string
	_ = json.Unmarshal(native.ProviderAccountID, &account)
	return account
}

// chatAccountLabelLocked names an account in a Chat's notes. It is empty for
// the Provider's own sign-in and for an account only its email names.
func (s *SQLiteStorage) chatAccountLabelLocked(account *string) string {
	if account == nil {
		return ""
	}
	stored, err := s.providerAccountLocked(*account)
	if err != nil || stored == nil {
		return ""
	}
	// An email is never written into the conversation.
	summary := stored.Summary
	switch {
	case summary.Name != nil:
		return *summary.Name
	case summary.WorkspaceName != nil:
		return *summary.WorkspaceName
	case summary.OrganizationName != nil:
		return *summary.OrganizationName
	default:
		return strings.Join(summary.Backends, ", ")
	}
}

// chatAccountChangeLocked is the payload of a note that a Chat moved between
// accounts. The desktop names them as its account lists do; the labels stand
// in for an account it does not list.
func (s *SQLiteStorage) chatAccountChangeLocked(instance string, previous, current *string) map[string]any {
	return map[string]any{"provider": instance, "previous": s.chatAccountLabelLocked(previous), "current": s.chatAccountLabelLocked(current), "previousAccountId": previous, "currentAccountId": current}
}

// chatAccountSwitch is what a Turn that reached its account's limit does
// next: with automatic switching, its Chat moves to the next account and
// sends the prompt again there.
type chatAccountSwitch struct {
	limit    ProviderAccountLimit
	previous *string
	instance string
	// queuePaused is set when the person had paused the Chat's queue before
	// the limit did.
	queuePaused bool
	message     string // The ID of the message that sends the prompt again.
}

// endResend settles that a Chat's prompt does not go on to another account.
func (s *SQLiteStorage) endResend(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.resending, id)
}

// accountLimitReached records the limit a failed Turn reached. It runs before
// the failure is written, so that write can already say what happens next.
func (service *ChatService) accountLimitReached(execution *chatExecution, failure error) *chatAccountSwitch {
	if service.accountLimits == nil || execution.providerInstanceID == "" || failure == nil {
		return nil
	}
	payload := chatFailurePayload(failure)
	// A limit of one model, or one an organization set, is not the account's:
	// other work can still run on it.
	if payload["reason"] != c.ChatFailureUsageLimit || payload["beyondPlan"] == true {
		return nil
	}
	var resetsAt *string
	if value, ok := payload["resetsAt"].(string); ok {
		resetsAt = &value
	}
	var previous *string
	if execution.providerAccountID != "" {
		value := execution.providerAccountID
		previous = &value
	}
	limit, err := service.accountLimits(execution.providerInstanceID, previous, resetsAt, service.chatTurnBackend(execution.input.ThreadID))
	if err != nil {
		if !errors.Is(err, errUnsupportedAccounts) {
			_, _ = os.Stderr.WriteString("Provider account limit was not recorded: " + err.Error() + "\n")
		}
		return nil
	}
	if !limit.Switched && !limit.Exhausted || service.projectKeepsAccount(execution) {
		return nil
	}
	return &chatAccountSwitch{limit: limit, previous: previous, instance: execution.providerInstanceID}
}

// projectKeepsAccount reports work of a Project that has an account of its own
// for the Provider. It never moves to another account by itself: that could
// send what belongs to one account, such as an employer's, through another.
func (service *ChatService) projectKeepsAccount(execution *chatExecution) bool {
	_, set, err := service.storage.GetWorktreeAccount(execution.providerInstanceID, execution.worktreeID)
	if err != nil {
		log.Printf("Project account was not read: %v", err)
	}
	return set || err != nil
}

// chatTurnBackend is the model provider of a Chat's running Turn, for
// Providers whose models name theirs.
func (service *ChatService) chatTurnBackend(thread string) string {
	snapshot, err := service.storage.ReadChatSnapshot(thread, 1, nil)
	if err != nil || snapshot == nil {
		return ""
	}
	var frozen struct{ ModelID string }
	if json.Unmarshal(snapshot.Thread.TurnConfiguration, &frozen) != nil || frozen.ModelID == "" {
		if snapshot.Thread.ModelID == nil {
			return ""
		}
		frozen.ModelID = *snapshot.Thread.ModelID
	}
	backend, _, named := strings.Cut(frozen.ModelID, "/")
	if !named {
		return ""
	}
	return backend
}

// applyLocked writes what the switch does into the failed Turn's Chat.
func (next *chatAccountSwitch) applyLocked(s *SQLiteStorage, thread *c.ChatThread, write *chatWrite, execution *chatExecution) (bool, error) {
	now := chatNow()
	note := c.ChatActivity{ID: uuid.NewString(), ThreadID: thread.ID, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, Ordinal: thread.NextOrdinal, Kind: "status", Status: "done", CreatedAt: now, UpdatedAt: now}
	if !next.limit.Switched {
		note.EventType, note.Title = c.ChatAccountsExhausted, "No account can continue"
		note.Payload = map[string]any{"provider": next.instance}
		if next.limit.EarliestReset != nil {
			note.Payload["resetsAt"] = *next.limit.EarliestReset
		}
		write.Activities = append(write.Activities, note)
		thread.NextOrdinal++
		return false, nil
	}
	// The Chat moves only if it still runs on the account that reached its
	// limit; one moved by hand meanwhile stays where it was put.
	var current *string
	_ = json.Unmarshal(thread.ProviderAccountID, &current)
	if thread.ProviderInstanceID == nil || *thread.ProviderInstanceID != next.instance || rotationKey(current) != rotationKey(next.previous) {
		return false, nil
	}
	account, err := json.Marshal(next.limit.Next)
	if err != nil {
		return false, err
	}
	// The session follows when this Turn's execution is released.
	thread.ProviderAccountID = account
	freezeChatTurnConfiguration(thread)
	note.EventType, note.Title = c.ChatAccountChanged, "Account changed"
	note.Payload = s.chatAccountChangeLocked(next.instance, next.previous, next.limit.Next)
	note.Payload["automatic"] = true
	accepted := rotationKey(next.limit.Next)
	thread.LastAcceptedAccountID = &accepted
	write.Activities = append(write.Activities, note)
	thread.NextOrdinal++
	// The prompt is sent again on the next account: the Composer keeps
	// what the person is writing now.
	for i := range thread.ComposerSubmissions {
		if submission := &thread.ComposerSubmissions[i]; submission.CommandID == execution.input.CommandID {
			submission.Recovery = "retained"
		}
	}
	next.message = uuid.NewString()
	if s.resending == nil {
		s.resending = map[string]string{}
	}
	s.resending[thread.ID] = next.message
	return true, nil
}

// resend sends the prompt of the failed Turn again, on the account its Chat
// moved to.
func (service *ChatService) resendAfterAccountSwitch(execution *chatExecution, thread string, next *chatAccountSwitch) {
	// The failed Turn's execution still holds the Chat until it returns.
	select {
	case <-execution.done:
	case <-time.After(30 * time.Second):
	}
	input := c.ChatSendInput{CommandID: uuid.NewString(), ThreadID: thread, MessageID: next.message, Content: execution.input.Content, Source: execution.input.Source, Document: execution.input.Document, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if _, err := service.startTurn(input, execution.browserRoute, next, nil); err != nil {
		service.reportResendFailure(execution, input, err)
	}
}

// reportResendFailure tells in the Chat that its prompt was not sent on the
// next account, holds what waits behind it, and ends the work it carried on.
func (service *ChatService) reportResendFailure(execution *chatExecution, input c.ChatSendInput, failure error) {
	id := input.ThreadID
	defer func() {
		// What waited for the prompt goes on without it.
		service.mu.Lock()
		defer service.mu.Unlock()
		if !service.closed && service.live[id] == nil {
			service.continueChatLocked(id, false, false)
		}
	}()
	finishBrowserRoute(execution.browserRoute, id, execution.worktreeID)
	service.storage.endResend(id)
	err := service.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		now := chatNow()
		write.Activities = append(write.Activities, c.ChatActivity{ID: uuid.NewString(), ThreadID: id, TurnID: execution.logicalTurn, LogicalTurnID: execution.logicalTurn, Ordinal: thread.NextOrdinal, Kind: "error", EventType: "turn.failed", Status: "failed", Title: failure.Error(), Payload: chatFailurePayload(failure), CreatedAt: now, UpdatedAt: now})
		thread.NextOrdinal++
		if thread.MessageQueue != nil && thread.Status != "running" {
			thread.MessageQueue.Paused, thread.MessageQueue.Reason = true, "failed"
		}
		if err := service.storage.settleChatPlanLocked(thread, input, false); err != nil {
			return err
		}
		if thread.LatestTurn != nil && thread.LatestTurn.State != "running" {
			return service.storage.enqueueAgentResultLocked(thread)
		}
		return nil
	})
	if err != nil {
		log.Printf("Chat could not continue on the next account: %v", errors.Join(failure, err))
		return
	}
	_, _ = service.publish(id)
	service.publishPlanOwner(input)
	if execution.managedChild {
		service.mu.Lock()
		defer service.mu.Unlock()
		if service.closed {
			return
		}
		if err := service.notifyAgentParent(id, execution.logicalTurn); err != nil {
			log.Printf("Chat agent completion: %v", err)
		}
	}
}
