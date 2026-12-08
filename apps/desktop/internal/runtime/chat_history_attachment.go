package runtime

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/JonZhang3/hearth/internal/core"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

var errHistoryFileMissing = errors.New("The original attachment is unavailable")

// Keep encoded content transient. Only file names and native selection keys are projected.
type historyFile struct {
	ref      c.HistoryFileRef
	data     string
	encoding string
	// thread/read identifies a file by message and content-part ID. The rollout
	// catalog numbers merged attachments, independently of surrounding text.
	messageID string
	partID    string
}

func providerFile(part map[string]any) (historyFile, bool) {
	switch chatProviderString(part, "type") {
	case "file", "document", "input_file", "inputFile", "local_file", "localFile":
	default:
		return historyFile{}, false
	}
	src := accountObject(part["source"])
	if strings.HasPrefix(chatProviderString(part, "mime", "mimeType", "media_type"), "image/") {
		return historyFile{}, false
	}
	f := historyFile{}
	f.ref.Path = chatProviderString(part, "path", "file_path", "filePath")
	if f.ref.Path == "" {
		f.ref.Path = chatProviderString(src, "path")
	}
	rawURL := chatProviderString(part, "url", "file_url", "fileUrl")
	if rawURL == "" {
		rawURL = chatProviderString(src, "url")
	}
	if f.ref.Path == "" && filepath.IsAbs(rawURL) {
		f.ref.Path = rawURL
	}
	if strings.HasPrefix(rawURL, "file:") {
		if u, err := url.Parse(rawURL); err == nil && (u.Host == "" || u.Host == "localhost") && u.User == nil {
			p := u.Path
			if filepath.Separator == '\\' && len(p) > 3 && p[0] == '/' && p[2] == ':' {
				p = p[1:]
			}
			f.ref.Path = filepath.FromSlash(p)
		}
	}
	f.ref.Name = chatProviderString(part, "filename", "name", "title")
	if f.ref.Name == "" {
		f.ref.Name = f.ref.Path
	}
	f.ref.Name = filepath.Base(strings.ReplaceAll(f.ref.Name, `\`, "/"))
	if !validAttachmentName(f.ref.Name) {
		f.ref.Name = "document"
	}
	for _, key := range []string{"file_data", "fileData", "data"} {
		if v, ok := part[key].(string); ok {
			f.data, f.encoding = v, "base64"
			break
		}
	}
	if f.encoding == "" {
		if v, ok := src["data"].(string); ok {
			f.data, f.encoding = v, chatProviderString(src, "type")
		}
	}
	if strings.HasPrefix(rawURL, "data:") && f.encoding == "" {
		f.data, f.encoding = rawURL, "data-url"
	}
	if strings.HasPrefix(f.data, "data:") && f.encoding != "text" {
		header, body, ok := strings.Cut(f.data, ",")
		if !ok {
			f.encoding = "invalid"
		} else {
			f.data = body
			f.encoding = "url"
			if strings.HasSuffix(header, ";base64") {
				f.encoding = "base64"
			}
		}
	}
	return f, true
}

func (f historyFile) content() (c.HistoryFileContent, error) {
	var data []byte
	var err error
	switch f.encoding {
	case "":
		if f.ref.Path != "" {
			return c.HistoryFileContent{Path: f.ref.Path}, nil
		}
		return c.HistoryFileContent{}, errHistoryFileMissing
	case "base64":
		if len(f.data) <= base64.StdEncoding.EncodedLen(c.ChatFileAttachmentLimit) {
			data, err = base64.StdEncoding.DecodeString(f.data)
		}
	case "text":
		if len(f.data) <= c.ChatFileAttachmentLimit {
			data = []byte(f.data)
		}
	case "url":
		if len(f.data) <= 3*c.ChatFileAttachmentLimit {
			var decoded string
			decoded, err = url.PathUnescape(f.data)
			data = []byte(decoded)
		}
	}
	if data == nil || err != nil || len(data) > c.ChatFileAttachmentLimit {
		return c.HistoryFileContent{}, errors.New("Invalid or oversized history attachment")
	}
	return c.HistoryFileContent{Data: data}, nil
}

func (t *historyTranscript) recordFile(part map[string]any, item, turn string) (historyFile, bool) {
	f, ok := providerFile(part)
	if ok {
		f.ref.Turn, f.ref.Item = turn, item
		t.files = append(t.files, f)
	}
	return f, ok
}

func historyEnvelopePath(prompt string, in c.HistoryFileRequest) string {
	_, files, _ := core.ParseChatUserAttachments(prompt)
	occurrence := 0
	for _, f := range files {
		if f.Image || f.Name != in.Name {
			continue
		}
		if occurrence == in.Occurrence && f.Path == in.Path {
			return f.Path
		}
		occurrence++
	}
	return ""
}

func (s *ChatService) historyFiles(ctx context.Context, in c.HistoryFileRequest, list bool) (any, error) {
	if !list && in.ActivityID != "" {
		return s.storedToolFile(ctx, in)
	}
	if !list && in.MessageID != "" {
		// Use only inline bytes here. Local path references go through the desktop's
		// normal Worktree or external-file permission flow after an explicit action.
		var selectedErr error
		var pathOnly string
		data, err := s.readCodexHistoryPart(ctx, c.CodexHistoryImageRead{WorktreeID: in.WorktreeID, ThreadID: in.ThreadID, MessageID: in.MessageID}, func(parts []codexRolloutPart) []byte {
			occurrence := 0
			for _, p := range parts {
				f, ok := providerFile(p)
				if !ok || f.ref.Name != in.Name {
					continue
				}
				if occurrence != in.Occurrence {
					occurrence++
					continue
				}
				if f.ref.Path != "" && in.Path != "" && f.ref.Path != in.Path {
					selectedErr = errHistoryFileMissing
					return nil
				}
				if f.encoding == "" {
					pathOnly = f.ref.Path
					return nil
				}
				result, e := f.content()
				selectedErr = e
				return result.Data
			}
			if path := historyEnvelopePath(historyText(parts), in); path != "" {
				pathOnly = path
			}
			return nil
		})
		if selectedErr != nil {
			return nil, selectedErr
		}
		// A legacy envelope can be the only surviving path reference after its
		// rollout was removed. Read and decoding errors must reach the caller.
		var missing *missingCodexRollout
		if errors.As(err, &missing) {
			if path := historyEnvelopePath(missing.prompt, in); path != "" {
				return c.HistoryFileContent{Path: path, OriginalUnavailable: true}, nil
			}
		}
		if errors.Is(err, errCodexImageMissing) && pathOnly != "" {
			return c.HistoryFileContent{Path: pathOnly}, nil
		}
		return c.HistoryFileContent{Data: data}, err
	}
	binding, err := s.storage.historyBindingForThread(in.ThreadID)
	if err != nil {
		return nil, err
	}
	if binding == nil || binding.worktree != in.WorktreeID {
		return nil, errHistoryFileMissing
	}
	var account *string
	native, err := s.storage.readChatNativeSession(in.ThreadID)
	if err != nil {
		return nil, err
	}
	if native == nil || json.Unmarshal(native.ProviderAccountID, &account) != nil || historyScope(native.Provider, account) != binding.scope {
		return nil, errHistoryFileMissing
	}
	if native.Provider == "codex" {
		worktree, e := s.historyWorktree(in.WorktreeID)
		if e != nil {
			return nil, e
		}
		config, e := s.registry.Config(binding.instance)
		if e != nil {
			return nil, e
		}
		if config == nil || config.Kind != "codex" {
			return nil, errHistoryFileMissing
		}
		env, home, e := s.historyEnvironment(*config, account, worktree.Path)
		if e != nil {
			return nil, e
		}
		var refs []c.HistoryFileRef
		var candidate historyFile
		matches := 0
		best := 0
		_, e = visitCodexRollout(ctx, codexHome(env, home), binding.id, func(r io.Reader) ([]byte, error) {
			return scanCodexFiles(ctx, r, binding.id, worktree.Path, func(f historyFile) error {
				if list {
					refs = append(refs, f.ref)
				} else if rank := f.codexMatch(in); rank > 0 && rank >= best {
					if rank > best {
						matches = 0
						best = rank
					}
					candidate = f
					matches++
				}
				return nil
			})
		})
		if e != nil && !errors.Is(e, errCodexImageMissing) {
			return nil, e
		}
		if !list && matches == 1 {
			return candidate.content()
		}
		if !list && (in.Rollout || matches > 1) {
			return nil, errHistoryFileMissing
		}
		if list && e == nil {
			return refs, nil
		}
	}
	h, _, _, err := s.readProviderHistorySelection(ctx, c.ProviderHistoryRequest{WorktreeID: in.WorktreeID, ProviderInstanceID: binding.instance, SessionKey: historyKey{binding.id, account}.encode()}, native)
	if err != nil {
		return nil, err
	}
	var refs []c.HistoryFileRef
	for _, f := range h.files {
		if list {
			refs = append(refs, f.ref)
			continue
		}
		if f.ref.Turn == in.Turn && f.ref.Item == in.Item && f.ref.Name == in.Name {
			content, err := f.content()
			if native.Provider == "codex" && content.Path != "" {
				// Only a thread/read path survived. The user must opt into exporting the current disk version.
				content.OriginalUnavailable = true
			}
			return content, err
		}
	}
	if list {
		return refs, nil
	}
	return nil, errHistoryFileMissing
}

// A stored card uses the native part ID, while details uses the merged rollout
// index. If a completion omitted its parts, accept only an unambiguous file.
func (f historyFile) codexMatch(in c.HistoryFileRequest) int {
	if f.ref.Turn != in.Turn || f.ref.Name != in.Name {
		return 0
	}
	if in.Rollout {
		if f.ref.Item == in.Item {
			return 2
		}
		return 0
	}
	if f.messageID == "" || !strings.HasPrefix(in.Item, f.messageID+"/") || (in.Path != "" && f.ref.Path != "" && in.Path != f.ref.Path) {
		return 0
	}
	if f.partID != "" && in.Item == f.messageID+"/"+f.partID {
		return 2
	}
	return 1
}

// Pair each response with its completion. The same file can be embedded in
// one representation and referenced only by path in the other.
func scanCodexFiles(ctx context.Context, r io.Reader, session, cwd string, emit func(historyFile) error) ([]byte, error) {
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 64<<10), c.MaxRPCFrameBytes)
	owner := false
	turn := ""
	sequence := 0
	nativeItem := ""
	var pending []historyFile
	flush := func() error {
		identity := nativeItem
		if identity == "" {
			identity = fmt.Sprintf("ordinal:%d", sequence)
		} else {
			identity = "id:" + identity
		}
		for i, f := range pending {
			f.messageID = nativeItem
			f.ref.Turn, f.ref.Item, f.ref.Rollout = turn, fmt.Sprintf("%s/%d", identity, i), true
			if err := emit(f); err != nil {
				return err
			}
		}
		pending = nil
		nativeItem = ""
		sequence++
		return nil
	}
	merge := func(files []historyFile) {
		positions := map[string][]int{}
		for i, f := range pending {
			positions[f.ref.Name] = append(positions[f.ref.Name], i)
		}
		for _, f := range files {
			matches := positions[f.ref.Name]
			if len(matches) == 0 {
				pending = append(pending, f)
				continue
			}
			match := matches[0]
			positions[f.ref.Name] = matches[1:]
			if f.partID != "" {
				pending[match].partID = f.partID
			}
			if f.encoding != "" && pending[match].encoding == "" {
				pending[match].data, pending[match].encoding = f.data, f.encoding
			}
			if pending[match].ref.Path == "" {
				pending[match].ref.Path = f.ref.Path
			}
		}
	}
	add := func(parts []codexRolloutPart) {
		var embedded, paths []historyFile
		for i, p := range parts {
			if f, ok := providerFile(p); ok {
				f.partID = historyItemID(p, i)
				embedded = append(embedded, f)
				continue
			}
			if p["type"] == "input_text" || p["type"] == "text" {
				_, refs, _ := core.ParseChatUserAttachments(chatProviderString(p, "text"))
				for _, file := range refs {
					if !file.Image {
						paths = append(paths, historyFile{ref: c.HistoryFileRef{Name: file.Name, Path: file.Path}})
					}
				}
			}
		}
		merge(embedded)
		merge(paths)
	}
	for scan.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var ev struct {
			Type    string
			Payload struct {
				ID, Cwd, Type, Role string
				Turn                string `json:"turn_id"`
				Thread              string `json:"thread_id"`
				Content             []codexRolloutPart
				Item                struct {
					Type, ID string
					Content  []codexRolloutPart
				}
			}
		}
		if json.Unmarshal(scan.Bytes(), &ev) != nil {
			continue
		}
		p := ev.Payload
		switch {
		case ev.Type == "session_meta":
			if owner {
				if err := flush(); err != nil {
					return nil, err
				}
			}
			owner = p.ID == session && sameHistoryPath(p.Cwd, cwd)
			turn = ""
		case !owner:
			continue
		case ev.Type == "turn_context" || ev.Type == "event_msg" && p.Type == "task_started":
			if turn != p.Turn {
				if err := flush(); err != nil {
					return nil, err
				}
				turn = p.Turn
				sequence = 0
			}
		case ev.Type == "response_item":
			if err := flush(); err != nil {
				return nil, err
			}
			if p.Type == "message" && p.Role == "user" {
				nativeItem = p.ID
				add(p.Content)
			}
		case ev.Type == "event_msg" && p.Type == "item_completed" && strings.EqualFold(p.Item.Type, "UserMessage") && (p.Thread == "" || p.Thread == session) && p.Turn == turn:
			if p.Item.ID != "" {
				nativeItem = p.Item.ID
			}
			add(p.Item.Content)
			if err := flush(); err != nil {
				return nil, err
			}
		}
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if !owner {
		return nil, nil
	}
	return []byte{1}, flush()
}

// Resolve only a persisted result in the requested Worktree; clients never supply a disk path.
func (s *ChatService) storedToolFile(ctx context.Context, in c.HistoryFileRequest) (c.HistoryFileContent, error) {
	var result c.HistoryFileContent
	worktree, err := s.storage.chatThreadWorktree(ctx, in.ThreadID)
	if err != nil || worktree != in.WorktreeID {
		return result, errHistoryFileMissing
	}
	var raw []byte
	s.storage.mu.Lock()
	err = s.storage.conn.QueryRowContext(ctx, "SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND activity_id=?", in.ThreadID, in.ActivityID).Scan(&raw)
	s.storage.mu.Unlock()
	var a c.ChatActivity
	if err != nil || json.Unmarshal(raw, &a) != nil || a.Tool == nil || in.ResultIndex < 0 || in.ResultIndex >= len(a.Tool.Results) {
		return result, errHistoryFileMissing
	}
	block := a.Tool.Results[in.ResultIndex]
	if block.Kind != "file" || block.File == nil || block.File.Name != in.Name {
		return result, errHistoryFileMissing
	}
	root, err := s.openChatAttachmentDirectory(in.ThreadID)
	if err != nil {
		return result, err
	}
	defer func() { _ = root.Close() }()
	f, err := openChatAttachment(root, *block.File, c.ChatFileAttachmentLimit)
	if err != nil {
		return result, err
	}
	defer func() { _ = f.Close() }()
	result.Data, err = io.ReadAll(io.LimitReader(f, c.ChatFileAttachmentLimit+1))
	return result, err
}
