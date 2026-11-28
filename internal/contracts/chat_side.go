package contracts

// ChatCreatedBySide marks a side chat: a Thread forked from its parent Chat's
// latest position that lets the user ask questions without derailing the
// parent. It is presented beside its parent, never as a top-level Chat.
const ChatCreatedBySide = "side"

// Side chat modes describe what the side chat's native session can do.
const (
	// ChatSideModeFull runs on its own forked Provider session and may use tools.
	ChatSideModeFull = "full"
	// ChatSideModeQuestion answers each question from the parent's context
	// without tools, after its own session could not start. Only Claude Code
	// offers it, through its side_question request.
	ChatSideModeQuestion = "question"
	// ChatSideModeTemporary lives only in the app-server process that forked
	// it, like Codex's temporary side chats; it expires with that process.
	ChatSideModeTemporary = "temporary"
	// ChatSideModeExpired is a temporary side chat whose process has gone. Its
	// transcript stays readable; a new side chat continues the question.
	ChatSideModeExpired = "expired"
)

// ChatSideCreateMethod forks a side chat from a parent Chat.
const ChatSideCreateMethod = "chat.side.create"

// ChatSideDetachMethod turns a side chat into a top-level Chat of its own.
// Its input is the side chat's {"threadId"}.
const ChatSideDetachMethod = "chat.side.detach"

// ChatSideCreateInput identifies the parent Chat. OperationID becomes the side
// chat's Thread ID, so a retried request resolves to the same side chat.
type ChatSideCreateInput struct {
	ThreadID    string `json:"threadId"`
	OperationID string `json:"operationId"`
}

// ChatSideChat summarizes one side chat for its parent's views. ArchivedAt is
// set once the side chat is closed; it can be reopened by restoring it.
type ChatSideChat struct {
	ThreadID     string  `json:"threadId"`
	Title        string  `json:"title"`
	ManualTitle  bool    `json:"manualTitle"`
	SideIndex    int     `json:"sideIndex"`
	SideMode     string  `json:"sideMode"`
	Status       string  `json:"status"`
	MessageCount int     `json:"messageCount"`
	ArchivedAt   *string `json:"archivedAt"`
	CreatedAt    string  `json:"createdAt"`
	UpdatedAt    string  `json:"updatedAt"`
}

// IsSideChat reports whether the Thread is a side chat of another Chat.
func (t ChatThread) IsSideChat() bool {
	return t.CreatedBy == ChatCreatedBySide && t.ParentThreadID != nil
}
