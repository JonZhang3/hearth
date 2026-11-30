package runtime

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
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
		item, err := s.persistHistoryImage(thread, image.name, mime, b)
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
func (s *SQLiteStorage) persistHistoryImage(thread, name, mime string, b []byte) (c.ChatAttachment, error) {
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
		existing, _, err := readChatImage(dir, item)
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
