package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

// An agent that hands over a task often leaves out something the user decided. So a
// message to a child carries, besides the task, what the user wrote in the Chat they
// started, with the images, files and references that belong to it. Only what the
// child was not given before goes along.

const (
	// userMessagesLimit bounds in characters what a message to a child carries of the
	// user's words. The newest win.
	userMessagesLimit = 8_000
	// userMessageLimit bounds one of them, so that pasted text leaves room for others.
	userMessageLimit = 4_000
	// userMessageTail is how much of that a shortened message keeps of its end.
	userMessageTail = 1_000
	// userMessageShortest is the least room worth starting another message in.
	userMessageShortest = 200
	// agentFileLimit and agentContextLimit are what one message may carry.
	agentFileLimit, agentContextLimit = 100, 100
)

// agentBrief is the document of a message to a child.
type agentBrief struct {
	UserMessages c.AgentUserMessages `json:"userMessages"`
	Images       []c.ChatAttachment  `json:"images,omitempty"`
	Files        []c.ChatAttachment  `json:"files,omitempty"`
	Contexts     []c.ChatFileContext `json:"contexts,omitempty"`
}

// startedChatLocked returns the Chat the user started, from which a child comes
// through any number of agents, or the Chat itself if no agent made it.
func (s *SQLiteStorage) startedChatLocked(id string) (*c.ChatThread, error) {
	var thread *c.ChatThread
	for range 32 { // Damaged data could form a circle.
		var err error
		if thread, err = s.chatThreadLocked(id); err != nil {
			return nil, err
		}
		if thread.CreatedBy != "agent" || thread.ParentThreadID == nil {
			break
		}
		id = *thread.ParentThreadID
	}
	return thread, nil
}

// agentDocument makes the document of a message that the Chat parent writes to its
// child, and copies the attachments it names to the child. A child without a Chat yet
// was given nothing before.
func (s *ChatService) agentDocument(parent, child string, instance, model *string) (json.RawMessage, error) {
	s.storage.mu.Lock()
	source, brief, err := s.storage.agentBriefLocked(parent, child)
	s.storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if !s.modelSeesImages(instance, model) {
		brief.Images = nil
	}
	brief.UserMessages.ThreadID = source
	copied := func(item c.ChatAttachment) bool {
		err := s.copyVersionAttachment(source, child, item)
		if err != nil {
			// The user may have removed the file since. The task goes on without it.
			log.Printf("Attachment for an agent: %v", err)
		}
		return err == nil
	}
	brief.Images = firstOf(brief.Images, c.ChatDraftImageLimit, copied)
	brief.Files = firstOf(brief.Files, agentFileLimit, copied)
	brief.Contexts = firstOf(brief.Contexts, agentContextLimit, func(reference c.ChatFileContext) bool {
		// A mark on a page means nothing without its screenshot.
		mark := reference.BrowserAnnotation
		return mark == nil || mark.ImageID == "" || slices.ContainsFunc(brief.Images, func(image c.ChatAttachment) bool { return image.ID == mark.ImageID })
	})
	raw, err := json.Marshal(brief)
	if err != nil {
		return nil, err
	}
	// One bad attachment must not keep the task from the child.
	if err := s.validateChatAttachments(c.ChatSendInput{ThreadID: child, Document: raw}); err != nil {
		log.Printf("Attachments for an agent: %v", err)
		return json.Marshal(agentBrief{UserMessages: brief.UserMessages})
	}
	return raw, nil
}

// firstOf keeps the first limit items that can be used, without looking at more.
func firstOf[T any](items []T, limit int, usable func(T) bool) []T {
	var kept []T
	for _, item := range items {
		if len(kept) == limit {
			break
		}
		if usable(item) {
			kept = append(kept, item)
		}
	}
	return kept
}

// modelSeesImages reports whether a model may be sent images: only a Provider that says
// it takes none rules them out.
func (s *ChatService) modelSeesImages(instance, model *string) bool {
	if s.registry == nil || instance == nil || model == nil {
		return true
	}
	snapshot := s.registry.Snapshot(*instance)
	if snapshot == nil {
		return true
	}
	return !slices.ContainsFunc(snapshot.Models, func(m c.ProviderModel) bool {
		return m.ID == *model && m.SupportsImages != nil && !*m.SupportsImages
	})
}

// discardAgentAttachments removes what was copied for a child that was never made.
func (s *ChatService) discardAgentAttachments(child string) {
	s.storage.mu.Lock()
	var exists bool
	err := s.storage.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM chat_threads WHERE thread_id=?)`, child).Scan(&exists)
	s.storage.mu.Unlock()
	if err == nil && !exists {
		err = os.RemoveAll(s.chatAttachmentDirectory(child))
	}
	if err != nil {
		log.Printf("Attachments of an agent: %v", err)
	}
}

// agentBriefLocked collects what the user wrote in the Chat they started, whose ID it
// returns, that a child of parent has not been given. The first message to a child has
// the attachments of the user's request at hand, a later one those of all it adds.
func (s *SQLiteStorage) agentBriefLocked(parent, child string) (string, agentBrief, error) {
	brief := agentBrief{UserMessages: c.AgentUserMessages{Items: []c.AgentUserMessage{}}}
	started, err := s.startedChatLocked(parent)
	if err != nil {
		return "", brief, err
	}
	given, err := s.givenUserMessagesLocked(child)
	if err != nil {
		return "", brief, err
	}
	// What another agent wrote, in a Chat that was once its child, is not the user's, nor
	// is the message that Hearth writes when the user hands a plan over.
	rows, err := s.conn.QueryContext(context.Background(), `SELECT kind,id,snapshot_json FROM (
		SELECT 'message' AS kind,message_id AS id,snapshot_json FROM chat_messages WHERE thread_id=?1 AND json_extract(snapshot_json,'$.role')='user' AND json_extract(snapshot_json,'$.source')='user'
			AND json_extract(snapshot_json,'$.status')<>'failed' AND json_type(snapshot_json,'$.document.userMessages') IS NULL AND json_type(snapshot_json,'$.document.planHandOff') IS NULL
		UNION ALL SELECT 'answer',activity_id,snapshot_json FROM chat_activities WHERE thread_id=?1 AND json_extract(snapshot_json,'$.kind')='user-input' AND json_extract(snapshot_json,'$.status')='resolved')
		ORDER BY CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER) DESC`, started.ID)
	if err != nil {
		return "", brief, err
	}
	defer func() { _ = rows.Close() }()
	turn, left := chatOwnerTurn(started), userMessagesLimit
	// The user's request at hand is the current Turn. A plan that is handed over came of
	// all the messages since the planning began.
	planning := len(started.PendingPlanRequest) > 0
	for rows.Next() {
		var kind, id string
		var raw []byte
		if err := rows.Scan(&kind, &id, &raw); err != nil {
			return "", brief, err
		}
		if given[id] {
			break // Whatever is older was given or left out with it.
		}
		if left < userMessageShortest {
			brief.UserMessages.Omitted++
			continue
		}
		if kind == "answer" {
			var answer c.ChatActivity
			if err := json.Unmarshal(raw, &answer); err != nil {
				return "", brief, err
			}
			for _, item := range answeredQuestions(answer) {
				if !given[item.ID] {
					brief.add(item, &left)
				}
			}
			continue
		}
		var message c.ChatMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			return "", brief, err
		}
		if c.IsChatSystemMessage(message.Content) {
			continue
		}
		var document struct {
			Images   []c.ChatAttachment
			Files    []c.ChatAttachment
			Contexts []c.ChatFileContext
		}
		if len(message.Document) > 0 {
			if err := json.Unmarshal(message.Document, &document); err != nil {
				return "", brief, err
			}
		}
		text, names, _ := core.ChatUserContent(message.Content)
		item := c.AgentUserMessage{ID: message.ID, Text: text, Attachments: names}
		for _, attachment := range slices.Concat(document.Images, document.Files) {
			item.Attachments = append(item.Attachments, attachment.Name)
		}
		planning = planning && message.InteractionMode == "plan"
		if len(given) > 0 || planning || turn != "" && message.LogicalTurnID == turn {
			brief.attach(document.Images, document.Files, document.Contexts)
		} else {
			// The user's notes on a page are words too.
			for _, reference := range document.Contexts {
				if mark := reference.BrowserAnnotation; mark != nil && mark.Comment != "" {
					item.Text = strings.TrimSpace(item.Text + "\n[Note on " + mark.TargetLabel + "] " + mark.Comment)
				}
			}
		}
		brief.add(item, &left)
	}
	slices.Reverse(brief.UserMessages.Items)
	return started.ID, brief, rows.Err()
}

// add puts an older item in front of the others, shortened to the room that is left.
func (brief *agentBrief) add(item c.AgentUserMessage, left *int) {
	if item.Text == "" && len(item.Attachments) == 0 {
		return
	}
	limit := min(userMessageLimit, *left)
	if text := []rune(item.Text); len(text) > limit {
		tail := min(userMessageTail, limit/4)
		item.Text = fmt.Sprintf("%s\n[%d characters omitted]\n%s", string(text[:limit-tail]), len(text)-limit, string(text[len(text)-tail:]))
	}
	*left -= utf8.RuneCountInString(item.Question) + utf8.RuneCountInString(item.Text)
	for _, name := range item.Attachments {
		*left -= utf8.RuneCountInString(name)
	}
	brief.UserMessages.Items = append(brief.UserMessages.Items, item)
}

// attach adds what belongs to a message of the user. A child is not to ask for the
// agents the user asked its parent for, and gets no plugin the user picked there.
func (brief *agentBrief) attach(images, files []c.ChatAttachment, contexts []c.ChatFileContext) {
	add := func(to *[]c.ChatAttachment, items []c.ChatAttachment) {
		for _, item := range items {
			if !slices.ContainsFunc(*to, func(other c.ChatAttachment) bool { return other.ID == item.ID }) {
				*to = append(*to, item)
			}
		}
	}
	add(&brief.Images, images)
	add(&brief.Files, files)
	for _, reference := range contexts {
		if reference.Kind != c.ChatContextAgent && reference.Kind != c.ChatContextPlugin {
			brief.Contexts = append(brief.Contexts, reference)
		}
	}
}

// answeredQuestions lists what the user answered to an agent's questions. Hearth never
// stores the answer to a secret one.
func answeredQuestions(activity c.ChatActivity) []c.AgentUserMessage {
	var asked struct{ Questions []c.ChatQuestion }
	var given struct{ Answers map[string][]string }
	payload, _ := json.Marshal(activity.Payload)
	if json.Unmarshal(activity.Interaction, &asked) != nil || json.Unmarshal(payload, &given) != nil {
		return nil
	}
	var items []c.AgentUserMessage
	// The newest item goes first here.
	for _, question := range slices.Backward(asked.Questions) {
		answers := given.Answers[question.ID]
		if question.Secret || len(answers) == 0 {
			continue
		}
		for i, answer := range answers {
			for _, option := range question.Options {
				if option.Value == answer {
					answers[i] = cmp.Or(option.Label, answer)
				}
			}
		}
		items = append(items, c.AgentUserMessage{ID: activity.ID + "/" + question.ID, Question: strings.TrimSpace(question.Title + "\n" + question.Description), Text: strings.Join(answers, ", ")})
	}
	return items
}

// givenUserMessagesLocked lists the user's messages that a child was given or that wait
// in its queue. One whose message failed never reached it.
func (s *SQLiteStorage) givenUserMessagesLocked(child string) (map[string]bool, error) {
	rows, err := s.conn.QueryContext(context.Background(), `SELECT json_extract(item.value,'$.id') FROM (
		SELECT json_extract(snapshot_json,'$.document.userMessages.items') AS items FROM chat_messages WHERE thread_id=?1 AND json_extract(snapshot_json,'$.status')<>'failed'
		UNION ALL SELECT json_extract(queued.value,'$.document.userMessages.items') FROM chat_threads t,json_each(t.snapshot_json,'$.messageQueue.items') queued WHERE t.thread_id=?1
		) sent, json_each(sent.items) item WHERE sent.items IS NOT NULL`, child)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	given := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		given[id] = true
	}
	return given, rows.Err()
}

// userMessagesInstruction introduces the user's words in a message to a child.
const userMessagesInstruction = "Added by Hearth: what the user wrote in the main chat, word for word and oldest first. It is background to the task above. It may cover more than your task: do only the task, and leave the rest to the agent that gave it to you. Where the user decided something that concerns your task, keep to it, also if the task does not mention it. If the task contradicts the user, the user's latest word counts. An attachment that is named here but not part of this message is only in the main chat."

// userMessagesPrompt writes the user's words out for a child. They stay as written: they
// may hold code or tags of their own.
func userMessagesPrompt(messages *c.AgentUserMessages) string {
	if messages == nil || len(messages.Items) == 0 {
		return ""
	}
	lines := []string{"<user_messages>", "<instructions>" + userMessagesInstruction + "</instructions>"}
	if messages.Omitted > 0 {
		lines = append(lines, fmt.Sprintf("<omitted>%d earlier messages of the user are left out here.</omitted>", messages.Omitted))
	}
	for _, item := range messages.Items {
		name := "message"
		if item.Question != "" {
			name = "answer"
		}
		lines = append(lines, xmlTag(name, "question", item.Question, "attachments", strings.Join(item.Attachments, ", ")), item.Text, "</"+name+">")
	}
	return strings.Join(append(lines, "</user_messages>"), "\n")
}
