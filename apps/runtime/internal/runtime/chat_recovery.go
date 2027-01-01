package runtime

import (
	"cmp"
	"context"
	"encoding/json"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// RecoverStartup pauses queued work without authorizing execution. Only local
// projections are reconciled here; SSH Hosts own their own recovery boundary.
func (service *ChatService) RecoverStartup() error {
	projects, err := service.storage.ListProjects()
	if err != nil {
		return err
	}
	for _, project := range projects {
		for _, worktree := range project.Worktrees {
			binding, err := service.storage.ResolveWorktreeBinding(worktree.ID)
			if err != nil {
				return err
			}
			if binding == nil || binding.Host.Kind != "local" {
				continue
			}
			threads, err := service.storage.ListChatThreads(worktree.ID)
			if err != nil {
				return err
			}
			for _, stored := range threads {
				// Repair terminal turns saved by versions that delivered only at teardown.
				if stored.CreatedBy == "agent" && stored.LatestTurn != nil && stored.LatestTurn.State != "running" {
					service.storage.mu.Lock()
					err = service.storage.transaction(func() error { return service.storage.enqueueAgentResultLocked(&stored) })
					service.storage.mu.Unlock()
					if err != nil {
						return err
					}
				}
				snapshot, err := service.storage.ReadChatSnapshot(stored.ID, 25, nil)
				if err != nil {
					return err
				}
				// No Provider outlives the Runtime, and neither do its sub-agents.
				for _, agent := range snapshot.Agents {
					if agent.Kind == "provider" {
						if _, err = service.storage.settleAgentRun(stored.ID, cmp.Or(agent.AgentRunID, agent.ID), "canceled", ""); err != nil {
							return err
						}
					}
				}
				pending := false
				for _, submission := range snapshot.Thread.ComposerSubmissions {
					if submission.Status == "preparing" || submission.Status == "starting" {
						pending = true
					}
				}
				compacting := false
				for _, activity := range snapshot.Activities {
					if activity.Kind == "compaction" && activity.Status == "running" {
						compacting = true
						break
					}
				}
				if len(stored.PlanExecution) == 0 && stored.Status != "running" && !pending && !compacting && len(snapshot.PendingInteractions) == 0 && (stored.MessageQueue == nil || len(stored.MessageQueue.Items) == 0) {
					continue
				}
				err = service.storage.mutateChat(stored.ID, func(thread *c.ChatThread, write *chatWrite) error {
					write.recovering = true
					if thread.MessageQueue != nil && dropLegacyAgentResults(thread.MessageQueue) && len(thread.MessageQueue.Items) == 0 {
						thread.MessageQueue = nil
					}
					// Release abandoned reservations, including older ones that still have a pending decision.
					if len(thread.PlanExecution) != 0 {
						if len(thread.PendingPlanRequest) != 0 {
							thread.InteractionMode = "default"
						}
						thread.PlanExecution, thread.PendingPlanRequest = nil, nil
					}
					if thread.MessageQueue != nil && len(thread.MessageQueue.Items) > 0 {
						thread.MessageQueue.Paused = true
						thread.MessageQueue.Reason = "restarted"
					}
					for i := range thread.ComposerSubmissions {
						submission := &thread.ComposerSubmissions[i]
						if submission.Status == "preparing" || submission.Status == "starting" {
							submission.Status = "cancelled"
							submission.Recovery = "pending"
							if submission.Dispatched {
								submission.Recovery = "retained"
							}
							message, err := service.storage.chatMessageLocked(submission.MessageID)
							if err != nil {
								return err
							}
							if message != nil && message.Direct && message.Status == "pending" {
								message.Status, message.UpdatedAt = "failed", chatNow()
								message.ReceiptUnknown = submission.Dispatched
								if !submission.Dispatched {
									message.TurnID, message.LogicalTurnID = "", ""
								}
								write.Messages = append(write.Messages, *message)
							}
						}
					}
					if thread.Status != "running" {
						// Standalone Pi dialogs also lose their owning process on restart.
						for _, activity := range snapshot.PendingInteractions {
							activity.Status = "resolved"
							if activity.Payload == nil {
								activity.Payload = map[string]any{}
							}
							activity.Payload["interrupted"] = true
							activity.UpdatedAt = chatNow()
							write.Activities = append(write.Activities, activity)
						}
						for _, activity := range snapshot.Activities {
							if activity.Kind == "compaction" && activity.Status == "running" {
								activity.Status, activity.EventType = "interrupted", "context.compaction.cancelled"
								activity.UpdatedAt = chatNow()
								write.Activities = append(write.Activities, activity)
							}
						}
						return nil
					}
					// The interrupted Turn reads no Agent results, including ones
					// children recovered earlier in this pass stored for it.
					if turn := chatOwnerTurn(thread); turn != "" {
						if err := service.storage.settleAgentCommandsLocked(thread.ID, turn, "", "", "canceled"); err != nil {
							return err
						}
					}
					thread.Status = "interrupted"
					thread.ActiveTurnID = nil
					thread.AgentTurn = nil
					if thread.LatestTurn != nil {
						now := chatNow()
						thread.LatestTurn.State = "interrupted"
						thread.LatestTurn.CompletedAt = &now
					}
					settlePlanHandOff(thread)
					// Reconcile every in-flight message, including unloaded pages.
					rows, err := service.storage.conn.QueryContext(context.Background(), `SELECT snapshot_json FROM chat_messages WHERE thread_id=? AND json_extract(snapshot_json,'$.status') IN ('pending','streaming')`, thread.ID)
					if err != nil {
						return err
					}
					direct := make(map[string]bool)
					for _, message := range write.Messages {
						direct[message.ID] = true
					}
					for rows.Next() {
						var raw string
						if err = rows.Scan(&raw); err != nil {
							break
						}
						var message c.ChatMessage
						if err = json.Unmarshal([]byte(raw), &message); err != nil {
							break
						}
						if direct[message.ID] {
							continue
						}
						message.Status = "done"
						message.Interrupted = true
						if message.Role == "user" && message.TurnID == "" {
							message.Status = "failed"
						}
						message.UpdatedAt = chatNow()
						write.Messages = append(write.Messages, message)
					}
					if err == nil {
						err = rows.Err()
					}
					_ = rows.Close()
					if err != nil {
						return err
					}
					// Crash recovery retires all outstanding process-owned requests, including
					// pages that the UI has never loaded. History cannot reauthorize a process.
					rows, err = service.storage.conn.QueryContext(context.Background(), `SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND json_extract(snapshot_json,'$.status') IN ('pending','running','streaming')`, thread.ID)
					if err != nil {
						return err
					}
					for rows.Next() {
						var raw string
						if err = rows.Scan(&raw); err != nil {
							break
						}
						var activity c.ChatActivity
						if err = json.Unmarshal([]byte(raw), &activity); err != nil {
							break
						}
						activity.Status = "failed"
						if activity.Kind == "compaction" {
							activity.Status, activity.EventType = "interrupted", "context.compaction.cancelled"
						}
						if activity.Kind == "approval" || activity.Kind == "user-input" {
							activity.Status = "resolved"
							if activity.Payload == nil {
								activity.Payload = map[string]any{}
							}
							activity.Payload["interrupted"] = true
						}
						activity.UpdatedAt = chatNow()
						write.Activities = append(write.Activities, activity)
					}
					if err == nil {
						err = rows.Err()
					}
					_ = rows.Close()
					return err
				})
				if err != nil {
					return err
				}
			}
		}
	}
	return nil
}
