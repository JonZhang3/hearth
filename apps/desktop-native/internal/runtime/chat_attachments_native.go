package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type nativeChatAttachments struct {
	Images []c.ChatAttachment
	Files  []c.ChatAttachment
}

func chatAttachmentPath(threadID string) string {
	return filepath.Join("chat-attachments", fmt.Sprintf("%x", sha256.Sum256([]byte(threadID))))
}

func (service *ChatService) chatAttachmentDirectory(threadID string) string {
	return filepath.Join(filepath.Dir(service.storage.path), chatAttachmentPath(threadID))
}

func (service *ChatService) openChatAttachmentDirectory(threadID string) (*os.Root, error) {
	data, err := os.OpenRoot(filepath.Dir(service.storage.path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = data.Close() }()
	return openOwnedAttachmentDirectory(data, chatAttachmentPath(threadID))
}

func validNativeAttachmentName(name string) bool {
	return name != "" && name != "." && name != ".." && len([]rune(name)) <= 255 &&
		!strings.ContainsAny(name, `/\:`) && strings.IndexFunc(name, unicode.IsControl) == -1
}

func (service *ChatService) importNativeChatAttachment(input c.ChatNativeAttachmentImport) (*c.ChatAttachment, error) {
	if !validNativeAttachmentName(input.Name) || len(input.Data) > c.ChatFileAttachmentLimit {
		return nil, errors.New("invalid Chat attachment")
	}
	snapshot, err := service.storage.readChatSnapshotPage(input.ThreadID, 1, nil, nil)
	if err != nil {
		return nil, err
	}
	if snapshot == nil || snapshot.Thread.ArchivedAt != nil {
		return nil, errors.New("Chat is unavailable")
	}
	mimeType := http.DetectContentType(input.Data)
	if c.ChatImageAttachment(mimeType) && len(input.Data) > c.ChatImageAttachmentLimit {
		return nil, errors.New("Chat image exceeds 10 MiB")
	}
	if !c.ChatImageAttachment(mimeType) {
		if extension := mime.TypeByExtension(filepath.Ext(input.Name)); extension != "" {
			if media, _, err := mime.ParseMediaType(extension); err == nil && !c.ChatImageAttachment(media) {
				mimeType = media
			}
		}
	}
	if c.ChatImageAttachment(mimeType) {
		var draft nativeChatAttachments
		_ = json.Unmarshal(snapshot.Thread.DraftDocument, &draft)
		if len(draft.Images) >= c.ChatDraftImageLimit {
			return nil, errors.New("Chat accepts up to eight images")
		}
	}
	item := &c.ChatAttachment{ID: uuid.NewString(), Name: input.Name, MimeType: mimeType, SizeBytes: len(input.Data)}
	data, err := os.OpenRoot(filepath.Dir(service.storage.path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = data.Close() }()
	thread := chatAttachmentPath(input.ThreadID)
	if err := data.MkdirAll(thread, 0700); err != nil {
		return nil, err
	}
	dir, err := openOwnedAttachmentDirectory(data, thread)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	if err := writeChatAttachment(data, dir, item, input.Data, syncStorageDirectory); err != nil {
		return nil, err
	}
	return item, nil
}

func writeChatAttachment(data, dir *os.Root, item *c.ChatAttachment, contents []byte, syncDir func(*os.Root, string) error) (err error) {
	pending := ".pending-" + item.ID
	if err := dir.Mkdir(pending, 0700); err != nil {
		return err
	}
	cleanup := pending
	defer func() {
		if err != nil {
			err = errors.Join(err, dir.RemoveAll(cleanup))
		}
	}()
	file, err := dir.OpenFile(filepath.Join(pending, item.Name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(contents)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := syncDir(dir, pending); err != nil {
		return err
	}
	if err := dir.Rename(pending, item.ID); err != nil {
		return err
	}
	cleanup = item.ID
	if err := syncDir(dir, "."); err != nil {
		return err
	}
	for _, parent := range []string{"chat-attachments", "."} {
		if err := syncDir(data, parent); err != nil {
			return err
		}
	}
	return nil
}

// The attachment namespace has no links, even between Threads in the same data root.
func openOwnedAttachmentDirectory(root *os.Root, relative string) (*os.Root, error) {
	for _, name := range []string{"chat-attachments", relative} {
		info, err := root.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, missingChatAttachment()
		}
	}
	return root.OpenRoot(relative)
}

// RecoverChatAttachments removes staging directories left by an interrupted import.
// The Runtime must hold the exclusive data-root lock. Scan failures are reported
// together so one unreadable Thread cannot prevent cleanup for others.
func (s *SQLiteStorage) RecoverChatAttachments() error {
	if s.path == ":memory:" {
		return nil
	}
	data, err := os.OpenRoot(filepath.Dir(s.path))
	if err != nil {
		return err
	}
	defer func() { _ = data.Close() }()
	root, err := openOwnedAttachmentDirectory(data, "chat-attachments")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	threads, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	var failures []error
	for _, thread := range threads {
		if _, err := hex.DecodeString(thread.Name()); !thread.IsDir() || len(thread.Name()) != sha256.Size*2 || err != nil {
			continue
		}
		dir, err := root.Open(thread.Name())
		if err != nil {
			failures = append(failures, err)
			continue
		}
		items, err := dir.ReadDir(-1)
		if err = errors.Join(err, dir.Close()); err != nil {
			failures = append(failures, err)
			continue
		}
		for _, item := range items {
			id, staged := strings.CutPrefix(item.Name(), ".pending-")
			parsed, err := uuid.Parse(id)
			if staged && item.IsDir() && err == nil && parsed.String() == id {
				if err := root.RemoveAll(filepath.Join(thread.Name(), item.Name())); err != nil {
					failures = append(failures, err)
				}
			}
		}
	}
	return errors.Join(failures...)
}

func missingChatAttachment() error {
	return &c.RuntimeError{Code: "CHAT_ATTACHMENT_UNAVAILABLE", Message: "A Chat attachment is unavailable. Remove it and attach the file again."}
}

func (service *ChatService) validateChatAttachments(input c.ChatSendInput) error {
	if len(input.Document) == 0 {
		return nil
	}
	var doc nativeChatAttachments
	if err := json.Unmarshal(input.Document, &doc); err != nil {
		return err
	}
	if len(doc.Images)+len(doc.Files) == 0 {
		return nil
	}
	root, err := service.openChatAttachmentDirectory(input.ThreadID)
	if err != nil {
		return missingChatAttachment()
	}
	defer func() { _ = root.Close() }()
	for _, group := range []struct {
		items []c.ChatAttachment
		limit int64
		image bool
	}{{doc.Files, c.ChatFileAttachmentLimit, false}, {doc.Images, c.ChatImageAttachmentLimit, true}} {
		for _, item := range group.items {
			file, err := openNativeChatAttachment(root, item, group.limit)
			if err != nil {
				return err
			}
			if group.image {
				err = validateNativeChatImageHeader(file, item.SizeBytes)
			}
			_ = file.Close()
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// Attachment metadata is resolved against the owning thread before exposing copies to a Provider.
func (service *ChatService) resolveNativeChatAttachments(input c.ChatSendInput, prompt string) ([]codex.TurnInput, error) {
	var doc nativeChatAttachments
	if len(input.Document) > 0 {
		if err := json.Unmarshal(input.Document, &doc); err != nil {
			return nil, err
		}
	}
	if len(doc.Images)+len(doc.Files) == 0 {
		return []codex.TurnInput{{Type: "text", Text: prompt}}, nil
	}
	dir := service.chatAttachmentDirectory(input.ThreadID)
	root, err := service.openChatAttachmentDirectory(input.ThreadID)
	if err != nil {
		return nil, missingChatAttachment()
	}
	defer func() { _ = root.Close() }()

	for _, item := range doc.Files {
		file, err := openNativeChatAttachment(root, item, c.ChatFileAttachmentLimit)
		if err != nil {
			return nil, err
		}
		_ = file.Close()
		filePath := filepath.Join(dir, item.ID, item.Name)
		prompt = strings.TrimSpace(prompt + fmt.Sprintf("\n\nUploaded file: %s\nPath: %s\nMIME: %s\nSize: %d bytes", item.Name, filePath, item.MimeType, item.SizeBytes))
	}
	var result []codex.TurnInput
	if prompt != "" {
		result = append(result, codex.TurnInput{Type: "text", Text: prompt})
	}
	for _, item := range doc.Images {
		data, mimeType, err := readNativeChatImage(root, item)
		if err != nil {
			return nil, err
		}
		result = append(result, codex.TurnInput{Type: "image", URL: "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data)})
	}
	return result, nil
}

func openNativeChatAttachment(root *os.Root, item c.ChatAttachment, limit int64) (*os.File, error) {
	id, err := uuid.Parse(item.ID)
	if err != nil || id.String() != item.ID || !validNativeAttachmentName(item.Name) || item.SizeBytes < 0 || int64(item.SizeBytes) > limit {
		return nil, errors.New("invalid Chat attachment reference")
	}
	dir, err := root.Lstat(item.ID)
	if err != nil || !dir.IsDir() {
		return nil, missingChatAttachment()
	}
	path := filepath.Join(item.ID, item.Name)
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, missingChatAttachment()
	}
	file, err := root.Open(path)
	if err != nil {
		return nil, missingChatAttachment()
	}
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(item.SizeBytes) {
		_ = file.Close()
		return nil, missingChatAttachment()
	}
	return file, nil
}

func readNativeChatImage(root *os.Root, item c.ChatAttachment) ([]byte, string, error) {
	file, err := openNativeChatAttachment(root, item, c.ChatImageAttachmentLimit)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, c.ChatImageAttachmentLimit+1))
	if err != nil {
		return nil, "", err
	}
	mimeType := http.DetectContentType(data)
	if len(data) != item.SizeBytes || !c.ChatImageAttachment(mimeType) {
		return nil, "", missingChatAttachment()
	}
	return data, mimeType, nil
}

func (service *ChatService) readNativeChatImage(threadID string, item c.ChatAttachment) ([]byte, error) {
	root, err := service.openChatAttachmentDirectory(threadID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	data, _, err := readNativeChatImage(root, item)
	return data, err
}

func (service *ChatService) readNativeChatImageChunk(ctx context.Context, input c.ChatImageChunkInput) ([]byte, error) {
	if !input.Valid() {
		return nil, errors.New("invalid Chat image chunk")
	}
	workspace, err := service.storage.chatThreadWorkspace(ctx, input.ThreadID)
	if err != nil {
		return nil, err
	}
	if workspace != input.WorkspaceID {
		return nil, sshPromptError("WORKSPACE_HOST_MISMATCH", "The selected Workspace does not own this Chat.")
	}
	root, err := service.openChatAttachmentDirectory(input.ThreadID)
	if err != nil {
		return nil, missingChatAttachment()
	}
	defer func() { _ = root.Close() }()
	file, err := openNativeChatAttachment(root, input.Image, c.ChatImageAttachmentLimit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	if err := validateNativeChatImageHeader(file, input.Image.SizeBytes); err != nil {
		return nil, err
	}
	data := make([]byte, min(c.ChatImageRelayChunkBytes, input.Image.SizeBytes-input.Offset))
	if _, err := file.ReadAt(data, int64(input.Offset)); err != nil {
		return nil, err
	}
	return data, nil
}

func validateNativeChatImageHeader(file *os.File, size int) error {
	header := make([]byte, min(512, size))
	if _, err := file.ReadAt(header, 0); err != nil || !c.ChatImageAttachment(http.DetectContentType(header)) {
		return missingChatAttachment()
	}
	return nil
}
