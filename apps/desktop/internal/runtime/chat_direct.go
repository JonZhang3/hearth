package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

var (
	errChatDispatchYield       = errors.New("queued Chat dispatch yielded before submission")
	errChatDirectIndependent   = errors.New("Provider command requires its own Chat turn")
	errChatDirectUnconfirmed   = errors.New("The Provider did not confirm receipt of this message.")
	errChatDirectStopped       = errors.New("The Chat stopped before this message was received.")
	errChatDirectConfigChanged = errors.New("direct Chat dispatch requires the next turn's configuration")
)

type chatDirectInput struct {
	input        c.ChatSendInput
	browserRoute c.BrowserAgentHost
	process      *chatDirectProcess
}

type chatDirectProcess struct {
	claude *claudeProcess
	pi     *piProcess
	grok   *grokProcess
}

func (p *chatDirectProcess) close() {
	if p.claude != nil {
		go p.claude.close()
	}
	if p.pi != nil {
		go p.pi.close()
	}
	if p.grok != nil {
		go p.grok.close()
	}
}

// reserveDirectAdmission lets a direct submit outrank a queue head while its
// draft and history are being checked. It owns no Provider work.
func (s *ChatService) reserveDirectAdmission(id string) func() {
	s.mu.Lock()
	if s.directAdmissions == nil {
		s.directAdmissions = make(map[string]int)
	}
	s.directAdmissions[id]++
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.directAdmissions[id]--
		if s.directAdmissions[id] == 0 {
			delete(s.directAdmissions, id)
			if s.live[id] == nil && !s.closed {
				s.dispatchQueuedLocked(id, false)
			}
		}
	}
}

func (s *ChatService) directSignalLocked(e *chatExecution) chan struct{} {
	if e.directWake == nil {
		e.directWake = make(chan struct{}, 1)
	}
	return e.directWake
}

func (s *ChatService) directSignal(e *chatExecution) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.directSignalLocked(e)
	if len(s.direct[e.input.ThreadID]) != 0 {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return ch
}

func (s *ChatService) enqueueDirectLocked(send chatDirectInput) {
	id := send.input.ThreadID
	if s.direct == nil {
		s.direct = make(map[string][]chatDirectInput)
	}
	s.direct[id] = append(s.direct[id], send)
	if e := s.live[id]; e != nil {
		select {
		case s.directSignalLocked(e) <- struct{}{}:
		default:
		}
	}
}

// The head remains registered until the adapter confirms delivery or explicitly
// gives up on this turn. Independent commands run through the ordinary launcher.
func (s *ChatService) nextDirect(e *chatExecution) (chatDirectInput, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := s.direct[e.input.ThreadID]
	if s.closed || e.stopped() || len(items) == 0 || chatDraftNativeCommand(items[0].input) != "" {
		return chatDirectInput{}, false
	}
	return items[0], true
}

func (s *ChatService) removeDirectLocked(id string) {
	items := s.direct[id]
	if len(items) <= 1 {
		delete(s.direct, id)
		return
	}
	items[0] = chatDirectInput{}
	s.direct[id] = items[1:]
}

func (s *ChatService) settleDirect(send chatDirectInput, turn string, failure error, uncertain bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settleDirectLocked(send, turn, failure, uncertain)
}

func (s *ChatService) settleDirectLocked(send chatDirectInput, turn string, failure error, uncertain bool) error {
	input := send.input
	items := s.direct[input.ThreadID]
	if len(items) == 0 || items[0].input.CommandID != input.CommandID {
		return nil
	}
	worktree, waiting := "", ""
	err := s.storage.mutateChat(input.ThreadID, func(thread *c.ChatThread, write *chatWrite) error {
		worktree = thread.WorktreeID
		message, err := s.storage.chatMessageLocked(input.MessageID)
		if err != nil || message == nil {
			return err
		}
		message.UpdatedAt = chatNow()
		message.ReceiptUnknown = uncertain
		for i := range thread.ComposerSubmissions {
			sub := &thread.ComposerSubmissions[i]
			if sub.CommandID != input.CommandID {
				continue
			}
			if failure == nil {
				sub.Status, sub.Dispatched = "started", true
				message.Status = "done"
				message.TurnID, message.LogicalTurnID = turn, turn
				var active struct {
					ModelID           *string
					ProviderAccountID json.RawMessage
				}
				if json.Unmarshal(thread.TurnConfiguration, &active) != nil || active.ModelID == nil {
					active.ModelID, active.ProviderAccountID = thread.ModelID, thread.ProviderAccountID
				}
				s.storage.recordAcceptedChatConfigurationLocked(thread, write, message, active.ModelID, active.ProviderAccountID)
			} else {
				sub.Status, sub.Error = "failed", failure.Error()
				sub.Dispatched = uncertain
				sub.Recovery = "retained"
				if !uncertain && input.ComposerDraft != nil {
					sub.Recovery = "pending"
					// Recovery concerns this message, not the surrounding turn.
					message.TurnID, message.LogicalTurnID = "", ""
				}
				message.Status = "failed"
			}
			break
		}
		write.Messages = append(write.Messages, *message)
		if failure != nil {
			waiting, err = s.storage.refuseAgentTaskLocked(thread, input.CommandID, failure)
			return err
		}
		if err := s.storage.startAgentTaskLocked(thread.ID, input.CommandID); err != nil {
			return err
		}
		if latest := thread.LatestTurn; latest != nil && latest.TurnID == turn && latest.State != "running" {
			// The Turn that took the message ended before the Provider confirmed it.
			return s.storage.enqueueAgentResultLocked(thread)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.removeDirectLocked(input.ThreadID)
	if send.browserRoute != nil && worktree != "" {
		go finishBrowserRoute(send.browserRoute, input.ThreadID, worktree)
	}
	if e := s.live[input.ThreadID]; e != nil && len(s.direct[input.ThreadID]) != 0 {
		select {
		case s.directSignalLocked(e) <- struct{}{}:
		default:
		}
	}
	_, err = s.publish(input.ThreadID)
	if waiting != "" {
		s.continueAgentTurnLocked(waiting)
	}
	return err
}

func (s *ChatService) directMedia(ctx context.Context, input c.ChatSendInput, config c.ProviderInstanceConfig, cwd string, env map[string]string) ([]codex.TurnInput, error) {
	document, images, panels := s.prepareAnnotationImages(input)
	prompt, err := chatProviderPrompt(document, s.skills.servicePlugins(), config, panels)
	if err == nil && s.skills != nil {
		if config.Kind == "codex" {
			prompt, err = s.expandCodexComposerInput(ctx, config, cwd, env, input, prompt)
		} else {
			var command string
			prompt, command, err = s.skills.resolveComposerInvocation(ctx, config, cwd, env, input, prompt)
			if err == nil && command != "" {
				err = errChatDirectIndependent
			}
		}
	}
	if err != nil {
		return nil, err
	}
	return s.resolveChatMedia(document, prompt, images)
}

func chatDirectText(parts []codex.TurnInput) string {
	var text []string
	for _, part := range parts {
		if part.Type == "text" {
			text = append(text, part.Text)
		}
	}
	return strings.Join(text, "\n")
}

func (p *chatProviderTurn) directMedia(ctx context.Context, send chatDirectInput) ([]codex.TurnInput, error) {
	return p.service.directMedia(ctx, send.input, p.config, p.worktree, p.env)
}

// startDirectLocked runs the next direct message that no Provider Turn took. It
// continues a Turn that waits for its Agents, whose results still reach that
// Turn, and otherwise begins one.
func (s *ChatService) startDirectLocked(id string) bool {
	if len(s.direct[id]) == 0 {
		return false
	}
	send := s.direct[id][0]
	logical := uuid.NewString()
	err := startUnheld(func() error {
		return s.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
			message, err := s.storage.chatMessageLocked(send.input.MessageID)
			if err != nil {
				return err
			}
			if message == nil || thread.ArchivedAt != nil || thread.ProviderInstanceID == nil {
				return errors.New("Direct Chat message is unavailable")
			}
			agent, _ := thread.AgentTurnState()
			continues := agent.Phase == c.ChatAgentTurnWaiting
			if continues {
				logical = agent.LogicalTurnID
			}
			message.LogicalTurnID, message.UpdatedAt = logical, chatNow()
			if send.process == nil {
				for i := range thread.ComposerSubmissions {
					if sub := &thread.ComposerSubmissions[i]; sub.CommandID == send.input.CommandID {
						sub.Dispatched = false
						break
					}
				}
			}
			write.Messages = append(write.Messages, *message)
			if err := s.storage.startAgentTaskLocked(id, send.input.CommandID); err != nil {
				return err
			}
			thread.PendingPlanRequest = nil
			beginDirectTurnConfiguration(thread, send.process != nil)
			if send.process == nil {
				if err := s.storage.leaveOtherProviderLocked(thread, write); err != nil {
					return err
				}
			}
			thread.Status, thread.ActiveTurnID = "running", &logical
			if continues {
				setChatAgentTurn(thread, logical, c.ChatAgentTurnContinuing)
			} else {
				thread.LatestTurn = &c.ChatLatestTurn{TurnID: logical, State: "running", RequestedAt: send.input.CreatedAt}
			}
			return nil
		})
	})
	if err != nil {
		return false
	}
	s.removeDirectLocked(id)
	snapshot, err := s.publish(id)
	if err != nil {
		return false
	}
	thread := snapshot.Thread
	if send.process != nil {
		// Keep the saved selection for future turns and use the running process's
		// configuration only for this execution.
		thread = directAdoptedThread(thread)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &chatExecution{directProcess: send.process, input: send.input, browserRoute: send.browserRoute, managedChild: thread.CreatedBy == "agent", cancel: cancel, done: make(chan struct{}), logicalTurn: logical, worktreeID: thread.WorktreeID, providerInstanceID: *thread.ProviderInstanceID, timing: newChatTurnTiming(id)}
	_ = json.Unmarshal(thread.ProviderAccountID, &e.providerAccountID)
	s.launchChatExecutionLocked(ctx, e, thread)
	return true
}

func beginDirectTurnConfiguration(thread *c.ChatThread, adopted bool) {
	frozen := thread.TurnConfiguration
	beginChatTurnConfiguration(thread)
	if adopted {
		// The Provider already started this turn in the preceding process.
		thread.TurnConfiguration = frozen
	}
}

func directAdoptedThread(thread c.ChatThread) c.ChatThread {
	var frozen c.ChatThread
	if err := json.Unmarshal(thread.TurnConfiguration, &frozen); err != nil || frozen.ProviderInstanceID == nil {
		return thread
	}
	thread.ProviderInstanceID, thread.ProviderAccountID = frozen.ProviderInstanceID, frozen.ProviderAccountID
	thread.ModelID, thread.ModelOptions = frozen.ModelID, frozen.ModelOptions
	thread.RuntimeMode, thread.InteractionMode, thread.AutoAcceptPermissions = frozen.RuntimeMode, frozen.InteractionMode, frozen.AutoAcceptPermissions
	return thread
}

func (s *ChatService) launchChatExecutionLocked(ctx context.Context, e *chatExecution, thread c.ChatThread) {
	s.beginWorkLocked(thread.ID, e)
	s.navigationCompletions.Delete(thread.ID)
	s.navigationLive.Store(thread.ID, true)
	if s.navigationRefresh != nil {
		_ = s.navigationRefresh(thread.ID)
	}
	s.resources.SetAgentActivity(thread.WorktreeID, thread.ID, "connecting")
	go s.runTurn(ctx, e, thread)
}

func (s *ChatService) confirmDirect(e *chatExecution, messageID string) error {
	s.mu.Lock()
	items := s.direct[e.input.ThreadID]
	if len(items) == 0 || items[0].input.MessageID != messageID {
		s.mu.Unlock()
		return nil
	}
	item := items[0]
	s.mu.Unlock()
	return s.settleDirect(item, e.logicalTurn, nil, false)
}

func (s *ChatService) handoffDirect(send chatDirectInput, process chatDirectProcess) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := send.input.ThreadID
	items := s.direct[id]
	if len(items) == 0 || items[0].input.CommandID != send.input.CommandID || s.closed || s.live[id] == nil || s.live[id].stopped() {
		return false
	}
	items[0].process = &process
	return true
}

func (s *ChatService) markDirectSent(send chatDirectInput, mayStartNextTurn bool) error {
	return s.storage.mutateChat(send.input.ThreadID, func(thread *c.ChatThread, _ *chatWrite) error {
		if mayStartNextTurn {
			configured := *thread
			freezeChatTurnConfiguration(&configured)
			if !bytes.Equal(thread.TurnConfiguration, configured.TurnConfiguration) {
				return errChatDirectConfigChanged
			}
		}
		for i := range thread.ComposerSubmissions {
			sub := &thread.ComposerSubmissions[i]
			if sub.CommandID == send.input.CommandID {
				sub.Dispatched = true
				break
			}
		}
		return nil
	})
}

func (s *ChatService) reconcileCodexDirect(client *codex.Client, nativeThread string, send chatDirectInput, turn string) {
	s.mu.Lock()
	items := s.direct[send.input.ThreadID]
	pending := len(items) != 0 && items[0].input.CommandID == send.input.CommandID
	s.mu.Unlock()
	if !pending {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var history struct {
		Thread struct {
			Turns []struct {
				Items []struct {
					Type     string `json:"type"`
					ClientID string `json:"clientId"`
				} `json:"items"`
			} `json:"turns"`
		} `json:"thread"`
	}
	if client.Request(ctx, "thread/read", map[string]any{"threadId": nativeThread, "includeTurns": true}, &history) == nil {
		for _, entry := range history.Thread.Turns {
			for _, item := range entry.Items {
				if item.Type == "userMessage" && item.ClientID == send.input.MessageID {
					_ = s.settleDirect(send, turn, nil, false)
					return
				}
			}
		}
	}
	_ = s.settleDirect(send, turn, errChatDirectUnconfirmed, true)
}
