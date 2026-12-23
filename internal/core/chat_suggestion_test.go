package core

import (
	"strings"
	"testing"
)

// What a suggestion is written from must stay small however long the Chat is,
// and still hold what the user set out to do, what they asked last and what the
// Agent asks now. Otherwise it answers the wrong question or costs more with
// every turn.
func TestSuggestionConversationKeepsTheGoalAndTheQuestionWithinItsBudget(t *testing.T) {
	long := strings.Repeat("输出 output ", 2000)
	messages := []SuggestionMessage{{"user", "修三个问题，每次改完先跑 lint"}}
	for range 60 {
		messages = append(messages, SuggestionMessage{"assistant", "Fixed one. " + long}, SuggestionMessage{"user", "next one, but " + long[:3000]})
	}
	messages = append(messages, SuggestionMessage{"user", "再检查一下导出"}, SuggestionMessage{"assistant", long + "要我提交吗？"})
	chosen := SuggestionConversation(messages)
	total := 0
	for _, message := range chosen {
		total += estimateTokens(message.Text)
	}
	if n := len(chosen); total > suggestionBudget || n < 4 || chosen[0] != messages[0] || chosen[n-2] != messages[len(messages)-2] || !strings.HasSuffix(chosen[n-1].Text, "要我提交吗？") {
		t.Fatalf("a suggestion is written from %d tokens in %d messages: %+v", total, len(chosen), chosen)
	}
	if got := SuggestionConversation(messages[:3]); got != nil {
		t.Fatalf("a message without a reply gets a suggestion from %+v", got)
	}
}

// Only an answer in the agreed form may reach the Composer: a model that
// explains itself or refuses must not put words in the user's mouth. Nor may it
// answer for them with a fact it made up, or approve what cannot be undone.
func TestSuggestionAnswerInAnotherFormIsNone(t *testing.T) {
	for answer, want := range map[string]string{
		`{"asks":"nothing","suggestion":"跑一下测试"}`: "跑一下测试", "```json\n{\"asks\":\"approval\",\"suggestion\": \"commit it\"}\n```": "commit it",
		`{"asks":"nothing","suggestion":null}`: "", `NONE`: "", `The user would commit.`: "", `Sure! {"asks":"nothing","suggestion":"x"}`: "", `{"asks":"nothing","suggestion":"a\nb"}`: "", `{}`: "",
		`{"asks":"information","suggestion":"the password is hunter2"}`: "", `{"asks":"irreversible","suggestion":"delete them"}`: "", `{"suggestion":"yes"}`: "",
	} {
		if got := ParseSuggestion(answer); got != want {
			t.Errorf("%q suggests %q, want %q", answer, got, want)
		}
	}
}
