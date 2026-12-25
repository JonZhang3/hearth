package runtime

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type missingCodexRollout struct{ prompt string }

func (*missingCodexRollout) Error() string { return "Original Codex rollout is missing" }

var errCodexImageMissing = errors.New("Codex history image is unavailable")

// Resolve the imported item's owner server-side; the caller selects no account, rollout or file path.
func (s *ChatService) readCodexHistoryImage(ctx context.Context, in c.CodexHistoryImageRead) ([]byte, error) {
	if in.Index < 0 || in.Index >= c.ChatDraftImageLimit {
		return nil, errCodexImageMissing
	}
	return s.readCodexHistoryPart(ctx, in, func(parts []codexRolloutPart) []byte { return imageFromRolloutParts(parts, in.Index) })
}

type rolloutSelect func([]codexRolloutPart) []byte

func (s *ChatService) readCodexHistoryPart(ctx context.Context, in c.CodexHistoryImageRead, selectPart rolloutSelect) ([]byte, error) {
	worktree, err := s.historyWorktree(in.WorktreeID)
	if err != nil {
		return nil, err
	}
	var message c.ChatMessage
	var raw string
	s.storage.mu.Lock()
	err = s.storage.conn.QueryRowContext(ctx, `SELECT m.snapshot_json FROM chat_messages m JOIN chat_threads t ON t.thread_id=m.thread_id WHERE m.message_id=? AND m.thread_id=? AND t.chat_id IN (SELECT id FROM chats WHERE worktree_id=?)`, in.MessageID, in.ThreadID, in.WorktreeID).Scan(&raw)
	var origin codexRolloutOrigin
	if err == nil {
		err = json.Unmarshal([]byte(raw), &message)
	}
	if err == nil {
		origin, err = s.storage.codexRolloutOriginLocked(ctx, message, in.WorktreeID)
	}
	s.storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	visited := false
	data, err := s.visitOwnedRollout(ctx, origin, worktree.Path, func(r io.Reader) ([]byte, error) {
		visited = true
		return readRolloutPart(ctx, r, origin.Session, worktree.Path, message.TurnID, strings.TrimSuffix(message.ItemID, "/images"), message.Content, selectPart)
	})
	if !visited && errors.Is(err, errCodexImageMissing) {
		return nil, &missingCodexRollout{prompt: message.Content}
	}
	return data, err
}

func (s *ChatService) visitOwnedRollout(ctx context.Context, origin codexRolloutOrigin, cwd string, visit func(io.Reader) ([]byte, error)) ([]byte, error) {
	config, err := s.registry.Config(origin.Instance)
	if err != nil {
		return nil, err
	}
	if config == nil || config.Kind != "codex" {
		return nil, errCodexImageMissing
	}
	var account *string
	if origin.Account != "" {
		account = &origin.Account
	}
	env, home, err := s.historyEnvironment(*config, account, cwd)
	if err != nil {
		return nil, err
	}
	select {
	case s.codexImageReads <- struct{}{}:
		defer func() { <-s.codexImageReads }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return visitCodexRollout(ctx, codexHome(env, home), origin.Session, visit)
}

// Forks retain the original Provider binding even if the parent Chat is deleted.
type codexRolloutOrigin struct {
	Instance string `json:"instance"`
	Account  string `json:"account,omitempty"`
	Session  string `json:"session"`
	Worktree string `json:"worktree"`
}

func (s *SQLiteStorage) codexRolloutOriginLocked(ctx context.Context, m c.ChatMessage, worktree string) (codexRolloutOrigin, error) {
	var refs struct {
		Provider, SessionID, TurnID, ItemID string
		Rollout                             *codexRolloutOrigin
	}
	if m.Role != "user" || json.Unmarshal(m.NativeRefs, &refs) != nil || refs.Provider != "codex" || refs.SessionID == "" || refs.TurnID != m.TurnID || refs.ItemID != m.ItemID {
		return codexRolloutOrigin{}, sql.ErrNoRows
	}
	if refs.Rollout != nil {
		if refs.Rollout.Worktree != worktree || refs.Rollout.Session != refs.SessionID || refs.Rollout.Instance == "" {
			return codexRolloutOrigin{}, sql.ErrNoRows
		}
		return *refs.Rollout, nil
	}
	// Older copied messages retain the original projection ID in VersionKey.
	projection := m.ID
	if m.VersionKey != "" {
		projection = m.VersionKey
	}
	origin := codexRolloutOrigin{Session: refs.SessionID, Worktree: worktree}
	err := s.conn.QueryRowContext(ctx, `SELECT h.provider_instance_id,h.provider_account_id
 FROM provider_history_items i JOIN provider_history_imports h USING(provider_instance_id,provider_account_id,native_session_id)
 JOIN chat_threads t ON t.thread_id=h.thread_id
 WHERE t.chat_id IN (SELECT id FROM chats WHERE worktree_id=?) AND h.native_session_id=? AND i.projection_kind='message' AND i.projection_id=? AND i.native_item_key=?`, worktree, refs.SessionID, projection, "message\x00"+m.TurnID+"\x00"+m.ItemID).Scan(&origin.Instance, &origin.Account)
	return origin, err
}

// The visitor verifies session and Worktree identity inside each candidate rollout.
func visitCodexRollout(ctx context.Context, home, session string, visit func(io.Reader) ([]byte, error)) ([]byte, error) {
	if session == "" || len(session) > 100 || strings.ContainsAny(session, `/\*?[]`) {
		return nil, errCodexImageMissing
	}
	for _, dir := range []string{"sessions", "archived_sessions"} {
		root, err := os.OpenRoot(filepath.Join(home, dir))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		data, err := findCodexPart(ctx, root, dir == "sessions", session, visit)
		_ = root.Close()
		if err != nil || data != nil {
			return data, err
		}
	}
	return nil, errCodexImageMissing
}

func findCodexPart(ctx context.Context, root *os.Root, dated bool, session string, visit func(io.Reader) ([]byte, error)) ([]byte, error) {
	// The filename may contain both a parent and a branch ID. The session_meta
	// record decides ownership, even when several candidates match the filename.
	pattern := "rollout-*" + session + "*.jsonl"
	if dated {
		pattern = "*/*/*/" + pattern
	}
	paths, err := fs.Glob(root.FS(), pattern)
	if err != nil {
		return nil, err
	}
	for i := len(paths) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := filepath.FromSlash(paths[i])
		info, err := root.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		f, err := root.Open(name)
		if err != nil {
			return nil, err
		}
		b, err := visit(f)
		_ = f.Close()
		if err != nil || b != nil {
			return b, err
		}
	}
	return nil, nil
}

type codexRolloutPart = map[string]any

func imageFromRolloutParts(parts []codexRolloutPart, index int) []byte {
	for _, p := range parts {
		switch chatProviderString(p, "type") {
		case "local_image", "localImage", "image", "input_image", "inputImage":
		default:
			continue
		}
		if index > 0 {
			index--
			continue
		}
		encoded := chatProviderString(p, "data")
		if encoded == "" {
			url := chatProviderString(p, "image_url", "imageUrl", "url")
			header, body, ok := strings.Cut(url, ",")
			if !ok || !strings.HasPrefix(header, "data:image/") || !strings.HasSuffix(header, ";base64") {
				return nil
			}
			encoded = body
		}
		b := (historyImage{encoded: encoded}).read()
		if !c.ChatImageAttachment(http.DetectContentType(b)) {
			return nil
		}
		return b
	}
	return nil
}

// Desktop rollouts sometimes bracket an image with synthetic input_text tags
// that thread/read omits from the projected user prompt.
func rolloutPromptMatches(parts []codexRolloutPart, content string) bool {
	content = strings.TrimSpace(content)
	if content == "" {
		return false
	}
	if strings.TrimSpace(historyText(parts)) == content {
		return true
	}
	plain := make([]codexRolloutPart, 0, len(parts))
	for i := 0; i < len(parts); i++ {
		if i+2 < len(parts) && parts[i]["type"] == "input_text" && parts[i+1]["type"] == "input_image" && parts[i+2]["type"] == "input_text" {
			open := strings.TrimSpace(chatProviderString(parts[i], "text"))
			closeTag := strings.TrimSpace(chatProviderString(parts[i+2], "text"))
			if closeTag == "</image>" && (open == "<image>" || strings.HasPrefix(open, "<image ") && strings.HasSuffix(open, ">")) {
				i += 2
				continue
			}
		}
		plain = append(plain, parts[i])
	}
	return len(plain) < len(parts) && strings.TrimSpace(historyText(plain)) == content
}

func readRolloutPart(ctx context.Context, r io.Reader, session, cwd, turn, item, content string, selectPart rolloutSelect) ([]byte, error) {
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 64*1024), c.MaxRPCFrameBytes)
	owner, inTurn := false, false
	var pending, legacy []codexRolloutPart
	pendingMatches := false
	matches := 0
	for scan.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		line := scan.Bytes()
		if owner && !inTurn && !bytes.Contains(line, []byte(`"turn_context"`)) && !bytes.Contains(line, []byte(`"task_started"`)) && !bytes.Contains(line, []byte(`"session_meta"`)) {
			continue
		}
		var ev struct {
			Type    string
			Payload struct {
				Type, ID, Role, Cwd string
				Turn                string `json:"turn_id"`
				Thread              string `json:"thread_id"`
				Content             []codexRolloutPart
				Item                struct {
					Type, ID string
					Content  []codexRolloutPart
				}
			}
		}
		if json.Unmarshal(line, &ev) != nil {
			pending = nil
			continue
		}
		p := ev.Payload
		if ev.Type == "session_meta" {
			owner = p.ID == session && sameHistoryPath(p.Cwd, cwd)
			inTurn = false
			pending = nil
			continue
		}
		if !owner {
			continue
		}
		if ev.Type == "turn_context" || ev.Type == "event_msg" && p.Type == "task_started" {
			if inTurn && p.Turn != turn {
				break
			}
			inTurn = p.Turn == turn
			continue
		}
		if !inTurn {
			continue
		}
		if ev.Type == "response_item" {
			pending = nil
			pendingMatches = false
			if p.Type != "message" || p.Role != "user" {
				continue
			}
			pending = p.Content
			if p.ID == item {
				if b := selectPart(pending); b != nil {
					return b, nil
				}
			}
			// Some older rollouts omit item_completed. Only a unique matching prompt
			// in this turn can identify an image without its native item ID.
			if rolloutPromptMatches(p.Content, content) {
				pendingMatches = true
				matches++
				legacy = pending
			}
		}
		if ev.Type == "event_msg" && p.Type == "item_completed" && strings.EqualFold(p.Item.Type, "UserMessage") {
			if p.Turn == turn && (p.Thread == "" || p.Thread == session) && p.Item.ID == item {
				if b := selectPart(p.Item.Content); b != nil {
					return b, nil
				}
				if pendingMatches || content == "" {
					return selectPart(pending), nil
				}
				return nil, nil
			}
			// A known different native item can never supply the legacy fallback.
			if pendingMatches {
				legacy = nil
			}
			pending = nil
		}
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if matches == 1 {
		return selectPart(legacy), nil
	}
	return nil, nil
}

// Read recorded tool output, never the external path supplied by a transcript.
func (s *ChatService) readCodexToolImage(ctx context.Context, in c.ChatToolImageRead) ([]byte, error) {
	worktree, err := s.historyWorktree(in.WorktreeID)
	if err != nil {
		return nil, err
	}
	var turn, item string
	var origin codexRolloutOrigin
	s.storage.mu.Lock()
	err = s.storage.conn.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(json_extract(a.snapshot_json,'$.nativeTurnId'),''),json_extract(a.snapshot_json,'$.turnId')),json_extract(a.snapshot_json,'$.itemId'),
	COALESCE(NULLIF(json_extract(p.snapshot_json,'$.nativeSessionId'),''),
 CASE WHEN json_extract(p.snapshot_json,'$.resumeCursor.provider')='codex' THEN NULLIF(json_extract(p.snapshot_json,'$.resumeCursor.threadId'),'') END),
 json_extract(p.snapshot_json,'$.providerInstanceId'), coalesce(json_extract(p.snapshot_json,'$.providerAccountId'),'')
	FROM chat_activities a JOIN chat_threads t USING(thread_id) JOIN (`+chatSessionSpans+`) p USING(thread_id)
	WHERE CAST(json_extract(a.snapshot_json,'$.ordinal') AS INTEGER)>=p.began AND CAST(json_extract(a.snapshot_json,'$.ordinal') AS INTEGER)<p.ended AND a.activity_id=? AND t.thread_id=? AND t.chat_id IN (SELECT id FROM chats WHERE worktree_id=?) AND json_extract(p.snapshot_json,'$.provider')='codex'`, in.ActivityID, in.ThreadID, in.WorktreeID).Scan(&turn, &item, &origin.Session, &origin.Instance, &origin.Account)
	s.storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return s.visitOwnedRollout(ctx, origin, worktree.Path, func(r io.Reader) ([]byte, error) {
		return readRolloutToolImage(ctx, r, origin.Session, worktree.Path, turn, item)
	})
}

// Nested tool events identify the image view while the enclosing call owns its
// output. Only accept a single image from an unambiguous call in the same turn.
func readRolloutToolImage(ctx context.Context, r io.Reader, session, cwd, turn, item string) ([]byte, error) {
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 64*1024), c.MaxRPCFrameBytes)
	owner, active := false, false
	pending := map[string]bool{}
	var call string
	var matched bool
	var views int
	for scan.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var ev struct {
			Type    string
			Payload struct {
				Type, ID, Cwd string
				Turn          string `json:"turn_id"`
				Thread        string `json:"thread_id"`
				Call          string `json:"call_id"`
				Item          struct{ Type, ID string }
				Output        json.RawMessage
			}
		}
		if json.Unmarshal(scan.Bytes(), &ev) != nil {
			continue
		}
		p := ev.Payload
		switch ev.Type {
		case "session_meta":
			clear(pending)
			call = ""
			owner = p.ID == session && sameHistoryPath(p.Cwd, cwd)
			active = false
		case "turn_context", "event_msg":
			if !owner {
				continue
			}
			if ev.Type == "turn_context" || p.Type == "task_started" {
				if active && p.Turn != turn {
					return nil, nil
				}
				if !active {
					clear(pending)
					call = ""
				}
				active = p.Turn == turn
			}
			if active && p.Type == "item_completed" && p.Turn == turn && (p.Thread == "" || p.Thread == session) && strings.EqualFold(p.Item.Type, "imageView") {
				views++
				matched = matched || p.Item.ID == item
			}
		case "response_item":
			if !owner || !active {
				continue
			}
			switch p.Type {
			case "function_call", "custom_tool_call":
				pending[p.Call] = true
				call, matched, views = p.Call, false, 0
				if len(pending) != 1 {
					call = ""
				}
			case "function_call_output", "custom_tool_call_output":
				delete(pending, p.Call)
				if call != "" && p.Call == call && matched && views == 1 {
					var parts []codexRolloutPart
					if json.Unmarshal(p.Output, &parts) == nil {
						var images []codexRolloutPart
						for _, part := range parts {
							if part["type"] == "input_image" || part["type"] == "image" {
								images = append(images, part)
							}
						}
						if len(images) == 1 {
							return imageFromRolloutParts(images, 0), nil
						}
					}
				}
				call, matched, views = "", false, 0
			}
		}
	}
	return nil, scan.Err()
}
