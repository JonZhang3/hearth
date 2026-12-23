package contracts

// ChatSuggestionMethod answers with the message the user may send after a Turn
// that has ended. The answer waits until the suggestion is ready, and is empty
// when there is none. ChatSuggestionCancelMethod gives up one not ready yet.
const (
	ChatSuggestionMethod       = "chat.suggestion.get"
	ChatSuggestionCancelMethod = "chat.suggestion.cancel"
)

// ChatSuggestionInput names the Turn, so an answer never reaches a later one.
type ChatSuggestionInput struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
}

func (input ChatSuggestionInput) Valid() bool { return input.ThreadID != "" && input.TurnID != "" }

type ChatSuggestion struct {
	Text string `json:"text,omitempty"`
}
