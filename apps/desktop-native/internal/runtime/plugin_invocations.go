package runtime

import (
	"context"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"regexp"
	"slices"
	"strings"
)

const skillTokenWhitespace = "\u0009\u000a\u000b\u000c\u000d\u0020\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

var skillFence = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})([^\\r\\n\\x{2028}\\x{2029}]*)$")
var skillParagraph = regexp.MustCompile("\x00|\n[ \t]*\n")
var skillBackticks = regexp.MustCompile("`+")

func maskSkillInlineCode(text string) string {
	runs := skillBackticks.FindAllStringIndex(text, -1)
	cursor := 0
	var out strings.Builder
	for i := 0; i < len(runs); i++ {
		opening := runs[i]
		closing := i + 1
		for closing < len(runs) && runs[closing][1]-runs[closing][0] != opening[1]-opening[0] {
			closing++
		}
		if closing == len(runs) {
			continue
		}
		out.WriteString(text[cursor:opening[0]])
		out.WriteByte(0)
		cursor = runs[closing][1]
		i = closing
	}
	out.WriteString(text[cursor:])
	return out.String()
}

// InvokedSkillNames recognizes explicit tokens outside quotes, fences and code
// spans. NUL masks prevent removed code from creating a new token boundary.
func InvokedSkillNames(prompt string) []string {
	lines := strings.Split(prompt, "\n")
	prose := make([]string, 0, len(lines))
	fence := ""
	for index, line := range lines {
		if index < len(lines)-1 {
			line = strings.TrimSuffix(line, "\r")
		}
		if strings.HasPrefix(strings.TrimLeft(line, skillTokenWhitespace), ">") {
			prose = append(prose, "\x00")
			continue
		}
		marker := skillFence.FindStringSubmatch(line)
		if fence != "" {
			if marker != nil && marker[1][0] == fence[0] && len(marker[1]) >= len(fence) && strings.Trim(marker[2], skillTokenWhitespace) == "" {
				fence = ""
			}
			prose = append(prose, "\x00")
			continue
		}
		if marker != nil {
			fence = marker[1]
			prose = append(prose, "\x00")
			continue
		}
		prose = append(prose, line)
	}
	parts := skillParagraph.Split(strings.Join(prose, "\n"), -1)
	for i, part := range parts {
		parts[i] = maskSkillInlineCode(part)
	}
	text := []rune(strings.Join(parts, "\n\x00\n"))
	names := []string{}
	seen := map[string]bool{}
	whitespace := func(r rune) bool { return strings.ContainsRune(skillTokenWhitespace, r) }
	for i := 0; i < len(text); i++ {
		if text[i] != '/' || (i > 0 && !whitespace(text[i-1])) {
			continue
		}
		end := i + 1
		for end < len(text) && !whitespace(text[end]) && !strings.ContainsRune("/`\"'<>\x00", text[end]) {
			end++
		}
		if end == i+1 || (end < len(text) && !whitespace(text[end])) {
			continue
		}
		name := string(text[i+1 : end])
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
		i = end - 1
	}
	return names
}

type PluginCall struct {
	PluginID    string `json:"pluginId"`
	ComponentID string `json:"componentId"`
}

// Calls returns catalog order and stable identities, never host filesystem paths.
func (catalog *BundledPluginCatalog) Calls(prompt string) []PluginCall {
	names := InvokedSkillNames(prompt)
	result := []PluginCall{}
	for _, entry := range catalog.entries {
		for _, component := range entry.Components {
			if slices.Contains(names, "hearth-"+entry.Name+":"+component.Invocation) {
				result = append(result, PluginCall{PluginID: entry.ID, ComponentID: component.ID})
			}
		}
	}
	return result
}
func (catalog *BundledPluginCatalog) AssertAvailable(ctx context.Context, policy *PluginPolicyState, prompt string) error {
	for _, call := range catalog.Calls(prompt) {
		entry, err := catalog.Read(ctx, policy, call.PluginID)
		if err != nil {
			return err
		}
		if !entry.Enabled {
			return sshPromptError("PLUGIN_DISABLED", "The selected Skill is unavailable. Enable its plugin in Settings → Plugins or remove it from your message.")
		}
	}
	return nil
}

// Expand parses only the original user prompt. Already-expanded resource text
// cannot trigger an additional plugin invocation.
func (catalog *BundledPluginCatalog) Expand(ctx context.Context, policy *PluginPolicyState, prompt string, expanded *string) (string, error) {
	if err := catalog.AssertAvailable(ctx, policy, prompt); err != nil {
		return "", err
	}
	body := prompt
	if expanded != nil {
		body = *expanded
	}
	return catalog.ExpandCalls(ctx, policy, catalog.Calls(prompt), body)
}
func (catalog *BundledPluginCatalog) ExpandCalls(ctx context.Context, policy *PluginPolicyState, calls []PluginCall, prompt string) (string, error) {
	selected := map[string]bool{}
	blocks := []string{}
	for _, call := range calls {
		entry, err := catalog.Read(ctx, policy, call.PluginID)
		if err != nil {
			return "", err
		}
		if !entry.Enabled {
			return "", sshPromptError("PLUGIN_DISABLED", "Enable its plugin in Settings → Plugins.")
		}
		if !slices.ContainsFunc(entry.Components, func(component c.PluginComponent) bool { return component.ID == call.ComponentID }) {
			return "", errors.New("Unknown plugin component.")
		}
		if selected[entry.ID] {
			continue
		}
		selected[entry.ID] = true
		blocks = append(blocks, entry.Markdown)
	}
	if len(blocks) == 0 {
		return prompt, nil
	}
	return "The user explicitly invoked the following Hearth skills. Follow their instructions.\n\n" + strings.Join(blocks, "\n\n") + "\n\n---\n\n" + prompt, nil
}
