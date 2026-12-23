package core

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SuggestionMessage is one message of the conversation a suggestion follows.
type SuggestionMessage struct {
	Role string `json:"role"` // "user" or "assistant"
	Text string `json:"text"`
}

// What a suggestion is written from, in estimated tokens. The user's own
// messages say what they want, so they go first; the last reply is what the
// next message answers.
const (
	suggestionBudget     = 4000
	suggestionLastReply  = 1500 // Its end, where an Agent asks or concludes.
	suggestionUserLimit  = 400
	suggestionReplyLimit = 60
	suggestionMaxRunes   = 600
)

// estimateTokens is close enough to bound a request: about four bytes of
// ASCII, or one other character, to a token.
func estimateTokens(text string) int {
	ascii, other := 0, 0
	for _, r := range text {
		if r < utf8.RuneSelf {
			ascii++
		} else {
			other++
		}
	}
	return ascii/4 + other + 1
}

func headTokens(text string, limit int) string {
	if estimateTokens(text) <= limit {
		return text
	}
	quarters := 0
	for i, r := range text {
		if quarters += tokenQuarters(r); quarters > limit*4 {
			return text[:i] + "…"
		}
	}
	return text
}

func tailTokens(text string, limit int) string {
	if estimateTokens(text) <= limit {
		return text
	}
	quarters := 0
	for i := len(text); i > 0; {
		r, size := utf8.DecodeLastRuneInString(text[:i])
		if quarters += tokenQuarters(r); quarters > limit*4 {
			return "…" + text[i:]
		}
		i -= size
	}
	return text
}

func tokenQuarters(r rune) int {
	if r < utf8.RuneSelf {
		return 1
	}
	return 4
}

// SuggestionConversation picks what a suggestion is written from: the end of
// the last reply, the user's first message, then the user's other messages and
// the beginnings of earlier replies, each from the newest back while they fit.
// It returns nothing unless the conversation ends with a reply.
func SuggestionConversation(messages []SuggestionMessage) []SuggestionMessage {
	last := len(messages) - 1
	if last < 0 || messages[last].Role != "assistant" || strings.TrimSpace(messages[last].Text) == "" {
		return nil
	}
	chosen := make([]string, len(messages))
	chosen[last] = tailTokens(strings.TrimSpace(messages[last].Text), suggestionLastReply)
	left := suggestionBudget - estimateTokens(chosen[last])
	take := func(i, limit int) bool {
		text := headTokens(strings.TrimSpace(messages[i].Text), limit)
		if text == "" || chosen[i] != "" {
			return true
		}
		cost := estimateTokens(text)
		if cost > left {
			return false
		}
		chosen[i] = text
		left -= cost
		return true
	}
	for i, message := range messages {
		if message.Role == "user" {
			take(i, suggestionUserLimit)
			break
		}
	}
	for _, part := range []struct {
		role  string
		limit int
	}{{"user", suggestionUserLimit}, {"assistant", suggestionReplyLimit}} {
		for i := last - 1; i >= 0; i-- {
			if messages[i].Role == part.role && !take(i, part.limit) {
				break
			}
		}
	}
	var result []SuggestionMessage
	for i, text := range chosen {
		if text != "" {
			result = append(result, SuggestionMessage{Role: messages[i].Role, Text: text})
		}
	}
	return result
}

// ParseSuggestion reads a model's answer, {"asks": string, "suggestion": string
// or null}, which some models wrap in a code fence. An answer in any other form
// gives nothing: what a model says around its answer must not reach the
// Composer. Neither does a suggestion for the user to state a fact or to
// approve what cannot be undone, which smaller models make up all the same.
func ParseSuggestion(answer string) string {
	answer = strings.TrimSpace(answer)
	if fenced, ok := strings.CutPrefix(answer, "```"); ok {
		answer = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(fenced, "json"), "```"))
	}
	var value struct {
		Asks       string  `json:"asks"`
		Suggestion *string `json:"suggestion"`
	}
	if json.Unmarshal([]byte(answer), &value) != nil || value.Suggestion == nil {
		return ""
	}
	switch value.Asks {
	case "nothing", "approval", "choice":
	default:
		return ""
	}
	return CleanSuggestion(*value.Suggestion)
}

// CleanSuggestion keeps a suggestion only as one short paragraph.
func CleanSuggestion(text string) string {
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > suggestionMaxRunes || strings.ContainsFunc(text, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf) && r != '\u200d'
	}) {
		return ""
	}
	return text
}
