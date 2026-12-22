package core

import (
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ChatClearCommand recognizes `/clear`, which starts over in a new Chat.
// Claude Code gives its own command an argument, and also calls it /new and
// /reset unless another command has that name.
func ChatClearCommand(text, provider string, commands []c.ChatResource) bool {
	text = strings.TrimSpace(text)
	if text == "/clear" {
		return true
	}
	words := strings.Fields(text)
	if provider != "claude" || len(words) == 0 {
		return false
	}
	switch words[0] {
	case "/clear":
		return true
	case "/new", "/reset":
		return !slices.ContainsFunc(commands, func(item c.ChatResource) bool { return "/"+item.Name == words[0] })
	}
	return false
}
