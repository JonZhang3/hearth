package main

import (
	"slices"
	"strings"

	n "github.com/egoist/mygo/ui"
)

type chatHookNote struct {
	blocked bool
	text    string
}

// A submission block belongs
// to the prompt that preceded it; stop feedback belongs to the final reply.
func projectChatHooks(entries []chatTimelineEntry) map[string][]chatHookNote {
	if !slices.ContainsFunc(entries, func(e chatTimelineEntry) bool { return e.activity != nil && e.activity.Hook != nil }) {
		return nil
	}
	type owners struct{ answer, user string }
	turns := map[string]owners{}
	type fragment struct{ turn, run, text string }
	prompts := map[fragment]bool{}
	for _, entry := range entries {
		turn := entry.turnID()
		o := turns[turn]
		if m := entry.message; m != nil {
			if chatFinalAnswer(m) {
				o.answer = entry.key()
			}
		} else if a := entry.activity; a.Kind == "hook-feedback" {
			fragments, _ := a.Payload["fragments"].([]any)
			for _, raw := range fragments {
				part, _ := raw.(map[string]any)
				id, _ := part["hookRunId"].(string)
				body, _ := part["text"].(string)
				prompts[fragment{turn, id, strings.TrimSpace(body)}] = true
			}
		}
		turns[turn] = o
	}
	rows := map[string][]chatHookNote{}
	for _, entry := range entries {
		turn := entry.turnID()
		o := turns[turn]
		if entry.message != nil {
			if entry.message.Role == "user" {
				o.user = entry.key()
				turns[turn] = o
			}
			continue
		}
		a := entry.activity
		if a.Hook == nil || a.Status == "running" {
			continue
		}
		run := *a.Hook
		if run.Status == "running" {
			run.Status = a.Status
		}
		blocked := run.Status == "blocked"

		target := o.answer
		if run.Event == "userPromptSubmit" {
			target = o.user
		}
		if target == "" || run.Event != "stop" && run.Event != "userPromptSubmit" {
			target = entry.key()
		}
		var parts []string
		for _, part := range run.Entries {
			if part.Kind == "feedback" && !prompts[fragment{turn, run.ID, part.Text}] {
				parts = append(parts, part.Text)
			}
		}
		if blocked && len(parts) == 0 && run.StatusMessage != "" && !prompts[fragment{turn, run.ID, run.StatusMessage}] {
			parts = append(parts, run.StatusMessage)
		}
		if blocked || len(parts) > 0 {
			rows[target] = append(rows[target], chatHookNote{blocked: blocked, text: strings.Join(parts, "\n")})
		}
	}
	return rows
}

func (d *desktop) chatHookNote(ctx *n.Context, label, body string) {
	t := d.theme
	n.Column(ctx).FillWidth().Gap(4).Children(func() {
		n.Text(ctx, label).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground"))
		if body != "" {
			n.Text(ctx, body).FillWidth().Wrap().Selectable().FontSize(t.UIFontSize)
		}
	})
}

func (d *desktop) chatMessageHooks(ctx *n.Context, notes []chatHookNote) {
	for i, note := range notes {
		label := d.tr.ToolHookFeedback()
		if note.blocked {
			label = d.tr.ChatHookBlocked()
		}
		d.chatHookNote(ctx.Key(i), label, note.text)
	}
}
