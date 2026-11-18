package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

func (service *ChatService) chatAttachmentDirectory(threadID string) string {
	return filepath.Join(filepath.Dir(service.storage.path), "chat-attachments", fmt.Sprintf("%x", sha256.Sum256([]byte(threadID))))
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
	dir := filepath.Join(service.chatAttachmentDirectory(input.ThreadID), item.ID)
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, item.Name), input.Data, 0600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return item, nil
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
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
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
	file, err := root.Open(filepath.Join(item.ID, item.Name))
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(item.SizeBytes) {
		_ = file.Close()
		return nil, errors.New("Chat attachment is unavailable")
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
		return nil, "", errors.New("Chat image is unavailable")
	}
	return data, mimeType, nil
}

func (service *ChatService) readNativeChatImage(threadID string, item c.ChatAttachment) ([]byte, error) {
	root, err := os.OpenRoot(service.chatAttachmentDirectory(threadID))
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
	root, err := os.OpenRoot(service.chatAttachmentDirectory(input.ThreadID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	file, err := openNativeChatAttachment(root, input.Image, c.ChatImageAttachmentLimit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	header := make([]byte, min(512, input.Image.SizeBytes))
	if _, err := file.ReadAt(header, 0); err != nil {
		return nil, err
	}
	if !c.ChatImageAttachment(http.DetectContentType(header)) {
		return nil, errors.New("Chat image is unavailable")
	}
	data := make([]byte, min(c.ChatImageRelayChunkBytes, input.Image.SizeBytes-input.Offset))
	if _, err := file.ReadAt(data, int64(input.Offset)); err != nil {
		return nil, err
	}
	return data, nil
}
