package runtime

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type historyImage struct {
	name, encoded string
}

// Keep image bytes out of preview responses and attach them to the last text
// part of the same native message. An image-only prompt still owns a row.
func (t *historyTranscript) collectImages(role string, parts []map[string]any, before int, id, turn, stamp string) {
	var images []historyImage
	for _, part := range parts {
		if len(images) >= c.ChatDraftImageLimit {
			break
		}
		image := historyImage{name: chatProviderString(part, "filename")}
		switch chatProviderString(part, "type") {
		case "image", "inputImage", "input_image", "file":
			if part["type"] == "file" && !strings.HasPrefix(chatProviderString(part, "mime"), "image/") {
				continue
			}
			image.encoded = chatProviderString(part, "data")
			if image.encoded == "" {
				image.encoded = chatProviderString(accountObject(part["source"]), "data")
			}
			if image.encoded == "" {
				header, body, found := strings.Cut(chatProviderString(part, "url", "imageUrl"), ",")
				if !found || !strings.HasPrefix(header, "data:image/") || !strings.HasSuffix(header, ";base64") {
					continue
				}
				image.encoded = body
			}
		default:
			continue
		}
		if !validAttachmentName(image.name) {
			image.name = "Imported image"
		}
		images = append(images, image)
	}
	if len(images) == 0 {
		return
	}
	index := len(t.messages) - 1
	for index >= before && (t.messages[index].Role != role || t.messages[index].Stream == "reasoning") {
		index--
	}
	if index < before {
		index = len(t.messages)
		t.messages = append(t.messages, c.ChatMessage{Role: role, Source: "user", Stream: "assistant", ItemID: id + "/images", TurnID: turn, LogicalTurnID: turn, Ordinal: t.nextOrdinal, Status: "done", CreatedAt: stamp, UpdatedAt: stamp})
		t.nextOrdinal++
	}
	if t.images == nil {
		t.images = make(map[int][]historyImage)
	}
	t.images[index] = images
}

func (image historyImage) read() []byte {
	// Provider transcripts can supply image bytes, never local file read authority.
	if len(image.encoded) > base64.StdEncoding.EncodedLen(c.ChatImageAttachmentLimit) {
		return nil
	}
	b, err := base64.StdEncoding.Strict().DecodeString(image.encoded)
	if err != nil || len(b) > c.ChatImageAttachmentLimit {
		return nil
	}
	return b
}

func (s *SQLiteStorage) historyImageDocument(thread string, images []historyImage) (json.RawMessage, error) {
	var items []c.ChatAttachment
	for _, image := range images {
		b := image.read()
		mime := http.DetectContentType(b)
		if !c.ChatImageAttachment(mime) {
			continue
		}
		item, err := s.persistHistoryAttachment(thread, image.name, mime, b)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil, nil
	}
	return json.Marshal(map[string]any{"version": 1, "contexts": []any{}, "images": items})
}

// Content-addressed files make retries after a failed history transaction idempotent.
func (s *SQLiteStorage) persistHistoryAttachment(thread, name, mime string, b []byte) (c.ChatAttachment, error) {
	digest := sha256.Sum256(b)
	item := c.ChatAttachment{ID: uuid.NewSHA1(uuid.NameSpaceOID, append(digest[:], name...)).String(), Name: name, MimeType: mime, SizeBytes: len(b)}
	root, err := os.OpenRoot(filepath.Dir(s.path))
	if err != nil {
		return item, err
	}
	defer func() { _ = root.Close() }()
	path := chatAttachmentPath(thread)
	if err = root.MkdirAll(path, 0700); err != nil {
		return item, err
	}
	dir, err := openOwnedAttachmentDirectory(root, path)
	if err != nil {
		return item, err
	}
	defer func() { _ = dir.Close() }()
	if _, err = dir.Lstat(item.ID); err == nil {
		file, err := openChatAttachment(dir, item, c.ChatFileAttachmentLimit)
		if err != nil {
			return item, err
		}
		defer func() { _ = file.Close() }()
		existing, err := io.ReadAll(io.LimitReader(file, int64(item.SizeBytes)+1))
		if err == nil && !bytes.Equal(existing, b) {
			err = errors.New("imported image content changed")
		}
		return item, err
	} else if !errors.Is(err, os.ErrNotExist) {
		return item, err
	}
	return item, writeChatAttachment(root, dir, &item, b, syncStorageDirectory)
}

// Codex retains its images in the rollout. Preserve only display names and ordinal positions.
func (t *historyTranscript) codexImageReferences(parts []map[string]any, before int, item, turn, stamp string) {
	var names []string
	for _, part := range parts {
		switch chatProviderString(part, "type") {
		case "localImage", "local_image", "image", "input_image", "inputImage":
			name := chatProviderString(part, "filename")
			if name == "" {
				name = filepath.Base(chatProviderString(part, "path"))
			}
			if !validAttachmentName(name) {
				name = "Imported image"
			}
			names = append(names, name)
		}
		if len(names) == c.ChatDraftImageLimit {
			break
		}
	}
	if len(names) == 0 {
		return
	}
	if before == len(t.messages) {
		t.messages = append(t.messages, c.ChatMessage{Role: "user", Source: "user", Stream: "assistant", ItemID: item + "/images", TurnID: turn, LogicalTurnID: turn, Ordinal: t.nextOrdinal, Status: "done", CreatedAt: stamp, UpdatedAt: stamp})
		t.nextOrdinal++
	}
	t.messages[before].CodexImageNames = names
}

// A saved image outside the worktree is readable only inside this provider
// session's generation directory. A transcript path cannot select another owner.
func codexGeneratedImage(home, session, path string) string {
	if !filepath.IsAbs(home) || !filepath.IsAbs(path) || session == "." || !filepath.IsLocal(session) || session != filepath.Base(session) {
		return ""
	}
	directory := filepath.Join("generated_images", session)
	name, err := filepath.Rel(filepath.Join(home, directory), path)
	if err != nil || !filepath.IsLocal(name) || name != filepath.Base(name) {
		return ""
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return ""
	}
	defer func() { _ = root.Close() }()
	for _, part := range []string{"generated_images", directory} {
		st, err := root.Lstat(part)
		if err != nil || !st.IsDir() {
			return ""
		}
	}
	owned, err := root.OpenRoot(directory)
	if err != nil {
		return ""
	}
	defer func() { _ = owned.Close() }()
	before, err := owned.Lstat(name)
	if err != nil || !before.Mode().IsRegular() {
		return ""
	}
	// A replacement between Lstat and Open must not block the projection.
	file, err := owned.OpenFile(name, fileReadFlags(), 0)
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()
	st, err := file.Stat()
	if err != nil || !os.SameFile(before, st) || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > c.ChatImageAttachmentLimit {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(file, c.ChatImageAttachmentLimit+1))
	if err != nil || len(b) > c.ChatImageAttachmentLimit || !c.ChatImageAttachment(http.DetectContentType(b)) {
		return ""
	}
	return base64.StdEncoding.EncodeToString(b)
}

// restoreCodexImage returns a with the saved image of its generation inline, so
// that only the activity being stored holds image data.
func (t *historyTranscript) restoreCodexImage(a c.ChatActivity) c.ChatActivity {
	if t.codexHome == "" || a.Tool == nil || a.Tool.Action != "generate-image" {
		return a
	}
	path := chatProviderString(a.Payload, "savedPath")
	index := slices.IndexFunc(a.Tool.Results, func(b c.ChatToolResult) bool { return b.Kind == "image-file" && b.URI == path })
	if path == "" || index < 0 {
		return a
	}
	raw := codexGeneratedImage(t.codexHome, t.session.id, path)
	if raw == "" {
		return a
	}
	tool := *a.Tool
	tool.Results = slices.Replace(slices.Clone(tool.Results), index, index+1,
		c.ChatToolResult{Kind: "image", URI: raw}, c.ChatToolResult{Kind: "file", URI: path})
	a.Tool = &tool
	return a
}

// Store inline result media as ordinary thread-owned attachments before the
// activity enters a snapshot. SSH reads these through the existing chunk API.
func (s *SQLiteStorage) marshalToolActivity(a c.ChatActivity) ([]byte, error) {
	if a.Tool == nil {
		return marshalChatActivity(a)
	}
	tool := *a.Tool
	tool.Results = slices.Clone(tool.Results)
	copied := map[string]bool{}
	for i, b := range tool.Results {
		if b.Kind == "file" && strings.HasPrefix(b.URI, "data:") {
			f, ok := providerFile(map[string]any{"type": "file", "filename": b.Text, "url": b.URI})
			if !ok {
				continue
			}
			content, err := f.content()
			if err != nil {
				tool.Results[i] = c.ChatToolResult{Kind: "text", Text: b.Text}
				continue
			}
			mime, _, _ := strings.Cut(strings.TrimPrefix(b.URI, "data:"), ";")
			if strings.Contains(mime, ",") {
				mime = http.DetectContentType(content.Data)
			}
			file, err := s.persistHistoryAttachment(a.ThreadID, f.ref.Name, mime, content.Data)
			if err != nil {
				return nil, err
			}
			tool.Results[i] = c.ChatToolResult{Kind: "file", Text: file.Name, File: &file}
			copied[b.URI] = true
			continue
		}
		if b.Kind != "image" || strings.HasPrefix(b.URI, "https://") || strings.HasPrefix(b.URI, "http://") {
			continue
		}
		encoded := b.URI
		if strings.HasPrefix(encoded, "data:") {
			_, encoded, _ = strings.Cut(encoded, ",")
		}
		data := (historyImage{encoded: encoded}).read()
		mime := http.DetectContentType(data)
		if !c.ChatImageAttachment(mime) {
			if strings.HasPrefix(b.URI, "data:") {
				tool.Results[i] = c.ChatToolResult{Kind: "text", Text: b.Text}
			}
			continue
		}
		name := filepath.Base(b.Text)
		if !validAttachmentName(name) || name == "." {
			name = filepath.Base(chatProviderString(a.Payload, "savedPath"))
		}
		if !validAttachmentName(name) || name == "." {
			name = "Tool image"
		}
		image, err := s.persistHistoryAttachment(a.ThreadID, name, mime, data)
		if err != nil {
			return nil, err
		}
		copied[b.URI] = true
		copied[encoded] = true
		tool.Results[i] = c.ChatToolResult{Kind: "image", Image: &image}
	}
	if len(copied) > 0 {
		// Drop only byte strings that were stored successfully. Keep metadata,
		// provider identities and unrelated result blocks available to old readers.
		a.Payload = omitStoredToolImages(a.Payload, copied).(map[string]any)
	}
	a.Tool = &tool
	return marshalChatActivity(a)
}

func omitStoredToolImages(value any, copied map[string]bool) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			if s, ok := x.(string); ok && copied[s] {
				continue
			}
			out[k] = omitStoredToolImages(x, copied)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = omitStoredToolImages(x, copied)
		}
		return out
	default:
		return value
	}
}
