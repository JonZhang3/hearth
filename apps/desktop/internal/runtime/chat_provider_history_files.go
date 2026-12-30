package runtime

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

var claudeProjectEscape = regexp.MustCompile(`[^a-zA-Z0-9]`)

// piSessionRoot is where Pi keeps the sessions of a folder.
func piSessionRoot(config c.ProviderInstanceConfig, env map[string]string, home, cwd string) string {
	agent := providerPiAgentDir(config, home, cwd)
	root, _ := providerPiTerminalFiles(agent, env, home, cwd, config.LaunchArgs)
	if root == filepath.Join(agent, "sessions") {
		return filepath.Join(root, piSessionFolder(cwd))
	}
	return root
}

func fileProviderHistory(config c.ProviderInstanceConfig, env map[string]string, home, cwd string) historyAdapter {
	directory := hookTarget(config.Kind, env, providerHome(config.Kind, env, home), cwd).Directory
	root := filepath.Join(directory, "projects", claudeProjectEscape.ReplaceAllString(cwd, "-"))
	if config.Kind == "pi" {
		root = piSessionRoot(config, env, home, cwd)
	}
	return historyAdapter{
		close: func() {},
		list: func(ctx context.Context) ([]historySession, error) {
			dir, err := os.ReadDir(root)
			if errors.Is(err, os.ErrNotExist) {
				return []historySession{}, nil
			}
			if err != nil {
				return nil, err
			}
			var result []historySession
			var candidates []struct {
				path string
				info os.FileInfo
			}
			for _, entry := range dir {
				if !entry.Type().IsRegular() || filepath.Ext(entry.Name()) != ".jsonl" {
					continue
				}
				if stat, err := entry.Info(); err == nil {
					candidates = append(candidates, struct {
						path string
						info os.FileInfo
					}{filepath.Join(root, entry.Name()), stat})
				}
			}
			slices.SortStableFunc(candidates, func(a, b struct {
				path string
				info os.FileInfo
			}) int {
				return b.info.ModTime().Compare(a.info.ModTime())
			})
			for _, entry := range candidates {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if len(result) >= 200 {
					break
				}
				meta, err := scanHistoryFile(ctx, entry.path, cwd, config, historySession{}, true)
				if errors.Is(err, os.ErrNotExist) {
					// The Provider removed this transcript after the directory read.
					continue
				}
				if err != nil {
					return result, err
				}
				if meta.session.id != "" {
					result = append(result, meta.session)
				}
			}
			return result, nil
		},
		read: func(ctx context.Context, session historySession) (historyTranscript, error) {
			path := session.cursor
			if config.Kind == "claude" {
				if filepath.Base(session.id) != session.id || strings.ContainsAny(session.id, "/\\") {
					return historyTranscript{}, errors.New("Invalid Claude session identity.")
				}
				path = filepath.Join(root, session.id+".jsonl")
				if _, err := os.Stat(path); err != nil && session.own {
					path = cmp.Or(claudeSessionFile(env, home, cwd, session.id), path)
				}
			} else if !filepath.IsAbs(path) || filepath.Ext(path) != ".jsonl" || !session.readableIn(filepath.Dir(path), root) {
				return historyTranscript{}, errors.New("Pi transcript is outside the owning session directory.")
			}
			history, err := scanHistoryFile(ctx, path, cwd, config, session, false)
			if errors.Is(err, os.ErrNotExist) || err == nil && history.session.id == "" {
				return history, errors.New("Provider session is no longer available in this Worktree.")
			}
			if err != nil {
				return history, err
			}
			if history.session.id != session.id {
				return history, errors.New("Provider transcript identity changed.")
			}
			return history, nil
		},
	}
}

// Claude emits <synthetic> on locally generated errors. Keep the message
// content but exclude this sentinel from both the catalog and the transcript.
func historyReplyModel(kind string, message map[string]any) string {
	model := chatProviderString(message, "model")
	if model == "" || kind == "claude" && model == "<synthetic>" {
		return ""
	}
	if provider := chatProviderString(message, "provider"); kind == "pi" && provider != "" {
		return provider + "/" + model
	}
	return model
}

func scanHistoryFile(ctx context.Context, path, cwd string, config c.ProviderInstanceConfig, session historySession, metadataOnly bool) (historyTranscript, error) {
	result := historyTranscript{worktreePath: cwd}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return result, err
	}
	if info.Size() > 128<<20 {
		if metadataOnly {
			return result, nil
		}
		return result, errors.New("Provider transcript exceeds the supported import size.")
	}
	file, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer func() { _ = file.Close() }()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return result, errors.New("Provider transcript changed during discovery.")
	}
	lines := newHistoryLines(file, info.Size(), metadataOnly && config.Kind == "claude")
	var records []map[string]any
	claudeParents := map[string]string{}
	claudeChildren := map[string]string{}
	claudeSummaryParents := map[string]string{}
	claudeCompactions := map[string]bool{}
	claudeMessages := map[string]bool{} // The rows of what was said, by UUID.
	claudeForked := false
	var visible, model, id, title, created string
	timestamp := info.ModTime().UTC().Format("2006-01-02T15:04:05.000Z")
	owned := false
	tailModel := false
	for lines.next(owned && visible != "", tailModel) {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		var row map[string]any
		if json.Unmarshal(lines.scanner.Bytes(), &row) != nil {
			continue
		}
		kind := chatProviderString(row, "type")
		stamp := historyTime(row["timestamp"], timestamp)
		if config.Kind == "pi" && kind == "session" {
			if metadataOnly && (row["parentSession"] != nil || row["parentSessionPath"] != nil) || !session.readableIn(chatProviderString(row, "cwd"), cwd) {
				return result, nil
			}
			id = chatProviderString(row, "id")
			created, owned = stamp, true
		}
		if config.Kind == "claude" {
			if kind == "custom-title" {
				title = chatProviderString(row, "customTitle")
			}
			sessionID := chatProviderString(row, "sessionId")
			rowCWD := chatProviderString(row, "cwd")
			fileSessionID := strings.TrimSuffix(filepath.Base(path), ".jsonl")
			detachedSummary := claudeDetachedHistorySummary(row)
			if !metadataOnly && kind == "tool_use_summary" {
				// Summary events can omit the message envelope. Projection still
				// requires every referenced call to belong to the selected turn.
				sessionID = chatProviderString(row, "sessionId", "session_id")
				if sessionID == "" {
					sessionID = fileSessionID
				}
			}
			// Progress entries can connect two visible messages on the selected branch.
			if !metadataOnly && !detachedSummary && row["isSidechain"] != true && sessionID == fileSessionID {
				if uuid := chatProviderString(row, "uuid"); uuid != "" {
					parent := chatProviderString(row, "parentUuid")
					// Claude resumes from a compaction, so that row has no parent
					// and names the message it followed separately.
					if parent == "" && row["subtype"] == "compact_boundary" {
						parent = chatProviderString(row, "logicalParentUuid")
						claudeCompactions[uuid] = true
					}
					claudeParents[uuid] = parent
					claudeMessages[uuid] = kind == "user" || kind == "assistant"
					// Keep summary UUIDs traversable when another row references
					// them, but count forks between the surrounding history rows.
					if ancestor, ok := claudeSummaryParents[parent]; ok {
						parent = ancestor
					}
					if kind == "tool_use_summary" {
						claudeSummaryParents[uuid] = parent
					} else if parent != "" {
						if child := claudeChildren[parent]; child != "" && child != uuid {
							claudeForked = true
						}
						claudeChildren[parent] = uuid
					}
				}
			}
			isFile := kind == "attachment" && !metadataOnly && chatProviderString(accountObject(row["attachment"]), "type") == "file"
			if kind != "user" && kind != "assistant" && !isFile && (metadataOnly || !claudeHistoryEvent(row)) {
				continue
			}
			if row["isSidechain"] == true || chatProviderString(row, "parent_tool_use_id", "parentToolUseId") != "" {
				continue
			}
			if sessionID == "" || sessionID != fileSessionID {
				continue
			}
			// Claude wrote this message for itself. The compaction row marks its place.
			if row["isCompactSummary"] == true {
				continue
			}
			if kind != "tool_use_summary" {
				// Each row records the shell's directory, which follows the agent's
				// cd. The session belongs where it started, and keeps the rows it
				// wrote after changing directory.
				if !owned && rowCWD != "" {
					if !session.readableIn(rowCWD, cwd) {
						return result, nil
					}
					owned = true
				}
				id = sessionID
				if created == "" {
					created = stamp
				}
			}
		}
		if kind == "session_info" {
			title = chatProviderString(row, "name")
		}
		message := accountObject(row["message"])
		role := chatProviderString(message, "role")
		if visible == "" && role == "user" {
			visible = historyText(message)
		}
		if role == "assistant" {
			if value := historyReplyModel(config.Kind, message); value != "" {
				model, tailModel = value, lines.start >= 0
			}
		}
		if !metadataOnly {
			records = append(records, row)
			if len(records) > maxHistoryItems {
				return result, errors.New("Provider transcript exceeds the supported import size.")
			}
		}
	}
	if err = lines.failure; err != nil {
		return result, err
	}
	if !owned || id == "" {
		return result, nil
	}
	if title == "" {
		title = visible
	}
	result.session = newHistorySession(id, title, config.DisplayName, created, timestamp)
	result.session.ProviderKind = config.Kind
	result.session.ModelID = model
	if config.Kind == "pi" {
		result.session.cursor = path
	}
	if metadataOnly {
		return result, nil
	}
	if config.Kind == "pi" {
		records = piHistoryBranch(records)
		result.session.ModelID = ""
	} else if claudeForked && len(records) > 0 {
		leaf := ""
		for i := len(records) - 1; i >= 0; i-- {
			if records[i]["type"] != "tool_use_summary" {
				leaf = chatProviderString(records[i], "uuid")
				break
			}
		}
		active := map[string]bool{}
		compacted := false
		for leaf != "" {
			parent, known := claudeParents[leaf]
			if active[leaf] || !known {
				// A copy of a compacted session can lack what came before, or
				// hold the followed message after the compaction instead.
				if compacted {
					break
				}
				return result, errors.New("Claude history branch is incomplete.")
			}
			active[leaf] = true
			compacted = compacted || claudeCompactions[leaf]
			leaf = parent
		}
		keepClaudeParallelCalls(records, active)
		records = slices.DeleteFunc(records, func(row map[string]any) bool {
			uuid := chatProviderString(row, "uuid")
			if row["type"] == "tool_use_summary" {
				return !claudeDetachedHistorySummary(row) && !active[uuid] && !active[claudeSummaryParents[uuid]]
			}
			return !active[uuid]
		})
		result.session.ModelID = ""
	}
	claudeState := claudeHistoryState{}
	var piDiffRows map[string]int
	planTools := map[string]bool{}
	if config.Kind == "claude" {
		for _, row := range records {
			message := accountObject(row["message"])
			if chatProviderString(message, "role") != "assistant" {
				continue
			}
			for _, block := range historyBlocks(message["content"]) {
				if id := chatProviderString(block, "id"); id != "" && claudeHistoryPlan(block) != "" {
					planTools[id] = true
				}
			}
		}
	}
	models := historyTurnModels{}
	assistantIDs := map[string]bool{}
	// said is the last message up to a row of Claude's, which also records things
	// such as a snapshot of its prompt between two messages. It is empty before
	// the first message.
	said := func(uuid string) string {
		for range claudeParents {
			parent, known := claudeParents[uuid]
			if !known || claudeMessages[uuid] || claudeCompactions[uuid] {
				break
			}
			uuid = parent
		}
		return uuid
	}
	turn := ""
	for i, row := range records {
		kind := chatProviderString(row, "type")
		message := accountObject(row["message"])
		item := chatProviderString(row, "id", "uuid")
		if item == "" {
			item = historyItemID(row, i)
		}
		stamp := historyTime(row["timestamp"], created)
		if config.Kind == "claude" && claudeState.event(&result, row, item, turn, stamp) {
			continue
		}
		if config.Kind == "claude" && kind == "attachment" {
			attachment := accountObject(row["attachment"])
			content := accountObject(attachment["content"])
			if chatProviderString(content, "type") == "image" {
				continue
			}
			file := accountObject(content["file"])
			path := chatProviderString(file, "filePath")
			if path == "" {
				path = chatProviderString(attachment, "filename")
			}
			part := map[string]any{"type": "file", "path": path}
			// A Claude Read result can contain an excerpt. Only a complete
			// text result can stand in for the original file on export.
			lines, ok := file["numLines"].(float64)
			if text, isText := file["content"].(string); isText && content["type"] == "text" && file["startLine"] == float64(1) && ok && file["totalLines"] == lines {
				part["source"] = map[string]any{"type": "text", "data": text}
			}
			if f, ok := result.recordFile(part, item, turn); ok {
				result.activity("file", item, turn, stamp, "done", map[string]any{"filename": f.ref.Name, "path": f.ref.Path})
			}
			continue
		}
		if config.Kind == "pi" && kind == "model_change" {
			if provider, model := chatProviderString(row, "provider"), chatProviderString(row, "modelId"); provider != "" && model != "" {
				result.session.ModelID = provider + "/" + model
			}
			continue
		}
		if kind == "branch_summary" {
			result.activity("status", item, turn, stamp, "resolved", map[string]any{"type": kind})
			a := &result.activities[len(result.activities)-1]
			a.Title, a.Detail = "Branch summary", historyText(row)
			continue
		}
		if kind == "compaction" {
			result.activity("compaction", item, turn, stamp, "done", map[string]any{"trigger": "auto"})
			result.activities[len(result.activities)-1].Detail = historyText(row)
			continue
		}
		role := chatProviderString(message, "role")
		if turn == "" || role == "user" && !claudeToolResultOnly(message["content"]) {
			turn = item
		}
		if role == "assistant" {
			if model := historyReplyModel(config.Kind, message); model != "" {
				models.record(turn, model)
				result.session.ModelID = model
				result.lastUsedModelID = model
			} else if config.Kind == "pi" {
				// A reply confirms the session selection, but it does not name
				// its own model. Leave this turn's user messages unlabelled.
				result.lastUsedModelID = result.session.ModelID
			}
		}
		if role == "toolResult" {
			result.historyTool(message, item, turn, stamp)
			if config.Kind == "pi" {
				call := chatProviderString(message, "toolCallId")
				if idx, ok := result.toolCalls[[2]string{turn, call}]; ok {
					a := result.activities[idx]
					if a.Status == "done" && a.Tool != nil {
						for _, change := range a.Tool.Changes {
							result.recordHistoryEdits(&piDiffRows, turn, stamp, fileEdit{Path: change.Path})
						}
					}
				}
			}
			continue
		}
		if role == "assistant" || role == "user" {
			blocks := historyBlocks(message["content"])
			if role == "user" && len(planTools) != 0 {
				blocks = slices.DeleteFunc(blocks, func(block map[string]any) bool {
					return chatProviderString(block, "type") == "tool_result" && planTools[chatProviderString(block, "tool_use_id")]
				})
			}
			before := len(result.messages)
			if config.Kind == "claude" {
				claudeState.blocks(&result, row, role, blocks, item, turn, stamp)
			} else {
				result.appendBlocks(role, blocks, item, turn, stamp)
			}
			if config.Kind == "pi" && role == "user" && chatProviderString(row, "id") != "" {
				result.setEditBoundary(before, "pi", "before-entry", item)
			}
			if config.Kind == "claude" {
				result.lastAssistant = ""
				if role == "assistant" {
					if id := chatProviderString(row, "uuid"); id != "" {
						assistantIDs[id] = true
						result.lastAssistant = id
					}
				} else if parent := said(chatProviderString(row, "parentUuid")); assistantIDs[parent] {
					result.setEditBoundary(before, "claude", "through-message", parent)
				} else if i == 0 && parent == "" {
					result.setEditBoundary(before, "claude", "empty", "")
				}
			}
		}
	}
	for _, idx := range claudeState.jobs {
		a := &result.activities[idx]
		if a.Payload["backgroundStatus"] == "running" {
			a.Status = "unknown"
		}
	}
	models.apply(result.messages)
	return result, nil
}

const (
	historyHeadLimit  = 8 << 20
	historyTailWindow = 1 << 20
	historyTailLimit  = 32 << 20
)

// historyLines reads transcript lines. Listing a Claude transcript needs its
// session identity and first prompt from the head, and its title and latest
// model from the tail, where Claude re-appends its title entries. A sampled
// read skips the middle so that listing does not parse every transcript in
// full.
type historyLines struct {
	file    *os.File
	scanner *bufio.Scanner
	failure error
	size    int64
	offset  int64 // bytes the head scanner has consumed
	start   int64 // tail window start, or -1 while reading the head
	window  int64
	sampled bool
}

func newHistoryLines(file *os.File, size int64, sampled bool) *historyLines {
	lines := &historyLines{file: file, size: size, start: -1, window: historyTailWindow, sampled: sampled}
	lines.scanner = historyScanner(io.LimitReader(file, (128<<20)+1))
	lines.scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		advance, token, err := bufio.ScanLines(data, atEOF)
		lines.offset += int64(advance)
		return advance, token, err
	})
	return lines
}

func historyScanner(reader io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(reader)
	// A valid image can occupy over 13 MiB after base64 encoding.
	scanner.Buffer(make([]byte, 4096), 128<<20)
	return scanner
}

func (l *historyLines) next(identified, modeled bool) bool {
	if l.sampled && l.start < 0 && (identified || l.offset > historyHeadLimit) {
		if l.size-l.window <= l.offset {
			// The tail starts within what the head already read.
			l.sampled = false
		} else if !l.seek() {
			return false
		}
	}
	if l.scanner.Scan() {
		return true
	}
	if l.failure = l.scanner.Err(); l.failure != nil {
		return false
	}
	// A reply with a very long tool result can push the last model out of the
	// window. Re-reading a wider tail keeps the last title entry in order.
	if l.sampled && l.start > l.offset && !modeled && l.window < historyTailLimit {
		l.window *= 2
		return l.seek() && l.next(identified, modeled)
	}
	return false
}

func (l *historyLines) seek() bool {
	l.start = max(l.size-l.window, l.offset)
	from := l.start
	if from > l.offset {
		// Start one byte early and drop through the first newline, so a window
		// that begins exactly at a line keeps that line.
		from--
	}
	if _, err := l.file.Seek(from, io.SeekStart); err != nil {
		l.failure = err
		return false
	}
	l.scanner = historyScanner(io.LimitReader(l.file, (128<<20)+1))
	if from < l.start && !l.scanner.Scan() {
		l.failure = l.scanner.Err()
		return false
	}
	return true
}

// Pi writes branch entries chronologically. Only the ancestry of its active
// leaf belongs to the conversation that --session will resume.
func piHistoryBranch(rows []map[string]any) []map[string]any {
	byID := map[string]map[string]any{}
	var leaf string
	for _, row := range rows {
		id := chatProviderString(row, "id")
		if id == "" || chatProviderString(row, "type") == "session" {
			continue
		}
		byID[id], leaf = row, id
	}
	var branch []map[string]any
	for leaf != "" {
		row := byID[leaf]
		if row == nil {
			break
		}
		delete(byID, leaf)
		branch = append(branch, row)
		leaf = chatProviderString(row, "parentId")
	}
	slices.Reverse(branch)
	return branch
}

// Claude wraps tool receipts in user envelopes even though the same turn continues.
func claudeToolResultOnly(content any) bool {
	parts := historyBlocks(content)
	return len(parts) > 0 && !slices.ContainsFunc(parts, func(p map[string]any) bool { return p["type"] != "tool_result" })
}
