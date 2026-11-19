package core

import "strings"

// ProposedPlan recognizes provider document markers outside Markdown fences.
func ProposedPlan(content string) (before, plan, after string, complete bool) {
	const open, close = "<proposed_plan>", "</proposed_plan>"
	start, offset := -1, 0
	var fence byte
	var width int
	for line := range strings.SplitSeq(content, "\n") {
		text := strings.TrimLeft(line, " \t")
		if len(line)-len(text) <= 3 && len(text) >= 3 && (text[0] == '`' || text[0] == '~') {
			n := 0
			for n < len(text) && text[n] == text[0] {
				n++
			}
			if n >= 3 {
				if fence == 0 {
					fence, width = text[0], n
				} else if fence == text[0] && n >= width {
					fence = 0
				}
				offset += len(line) + 1
				continue
			}
		}
		if fence == 0 {
			if i := strings.Index(line, open); start < 0 && i >= 0 {
				start = offset + i + len(open)
			}
			if start >= 0 {
				from := max(0, start-offset)
				if i := strings.Index(line[from:], close); i >= 0 {
					end := offset + from + i
					return strings.TrimSpace(content[:start-len(open)]), strings.TrimSpace(content[start:end]), strings.TrimSpace(content[end+len(close):]), true
				}
			}
		}
		offset += len(line) + 1
	}
	if start >= 0 {
		return strings.TrimSpace(content[:start-len(open)]), strings.TrimSpace(content[start:]), "", false
	}
	return "", "", "", false
}
