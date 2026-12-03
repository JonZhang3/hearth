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
	"slices"
	"strings"
	"unicode"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type chatAttachments struct {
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

func validAttachmentName(name string) bool {
	return name != "" && name != "." && name != ".." && len([]rune(name)) <= 255 &&
		!strings.ContainsAny(name, `/\:`) && strings.IndexFunc(name, unicode.IsControl) == -1
}

func (service *ChatService) importChatAttachment(input c.ChatLocalAttachmentImport) (*c.ChatAttachment, error) {
	if !validAttachmentName(input.Name) || len(input.Data) > c.ChatFileAttachmentLimit {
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
		var draft chatAttachments
		_ = json.Unmarshal(snapshot.Thread.DraftDocument, &draft)
		if len(draft.Images) >= c.ChatDraftImageLimit && !input.SeparateMessage && !slices.ContainsFunc(draft.Images, func(v c.ChatAttachment) bool { return v.ID == input.Replacement }) {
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
	destination := dir
	if input.BatchID != "" {
		stage, err := chatImportStage(input.BatchID)
		if err != nil {
			return nil, err
		}
		if err := dir.Mkdir(stage, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		info, err := dir.Lstat(stage)
		if err != nil || !info.IsDir() {
			return nil, errors.New("invalid attachment stage")
		}
		destination, err = dir.OpenRoot(stage)
		if err != nil {
			return nil, err
		}
		defer func() { _ = destination.Close() }()
	}
	if err := writeChatAttachment(data, destination, item, input.Data, syncStorageDirectory); err != nil {
		return nil, err
	}
	return item, nil
}

func chatImportStage(batch string) (string, error) {
	id, err := uuid.Parse(batch)
	if err != nil || id.String() != batch {
		return "", errors.New("invalid attachment batch")
	}
	return ".batch-" + batch, nil
}

// Only unpublished files in this thread's staging directory are eligible for rollback.
func (service *ChatService) finishAttachmentBatch(input c.ChatAttachmentBatch) error {
	stage, err := chatImportStage(input.BatchID)
	if err != nil {
		return err
	}
	dir, err := service.openChatAttachmentDirectory(input.ThreadID)
	if !input.Commit && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	if !input.Commit {
		return dir.RemoveAll(stage)
	}
	info, err := dir.Lstat(stage)
	if err != nil || !info.IsDir() {
		return errors.New("attachment batch is unavailable")
	}
	entries, err := fs.ReadDir(dir.FS(), stage)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		id, parseErr := uuid.Parse(name)
		if parseErr != nil || id.String() != name || !entry.IsDir() {
			return errors.New("invalid staged attachment")
		}
		if _, err := dir.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			return errors.New("attachment destination already exists")
		}
		ids = append(ids, name)
	}
	// Make the complete list durable before the first rename. The receipt
	// outlives this RPC because the desktop saves the draft independently.
	receipt := ".receipt-" + input.BatchID
	tmp := filepath.Join(stage, "receipt")
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(attachmentPublication{input.ThreadID, ids})
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = dir.Link(tmp, receipt); err != nil {
		return err
	}
	if err = syncStorageDirectory(dir, "."); err != nil {
		return err
	}
	for _, id := range ids {
		if err = dir.Rename(filepath.Join(stage, id), id); err != nil {
			// A restart can repeat cleanup if this rollback is interrupted.
			var rollback error
			for _, published := range ids {
				if published == id {
					break
				}
				rollback = errors.Join(rollback, dir.RemoveAll(published))
			}
			return errors.Join(err, rollback, dir.RemoveAll(stage))
		}
	}
	if err = syncStorageDirectory(dir, "."); err != nil {
		return err
	}
	return dir.RemoveAll(stage)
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

type attachmentPublication struct {
	ThreadID string
	IDs      []string
}

func (s *SQLiteStorage) retainedChatAttachments(threadID string) (map[string]bool, error) {
	// Drafts, queued sends, submitted messages and recovery submissions can
	// all retain attachment IDs after the original Composer has been cleared.
	rows, err := s.conn.QueryContext(context.Background(), `WITH documents(doc) AS (
		SELECT snapshot_json FROM chat_threads WHERE thread_id=?
		UNION ALL SELECT snapshot_json FROM chat_messages WHERE thread_id=?
		UNION ALL SELECT snapshot_json FROM chat_activities WHERE thread_id=?
        UNION ALL SELECT snapshot_json FROM chat_composer_submissions WHERE thread_id=?
	) SELECT DISTINCT j.atom FROM documents, json_tree(doc) j
	WHERE lower(j.key)='id' AND j.type='text' AND
	(lower(j.fullkey) GLOB '*.images[[]*].id' OR lower(j.fullkey) GLOB '*.files[[]*].id' OR lower(j.fullkey) GLOB '*.tool.results[[]*].image.id')`, threadID, threadID, threadID, threadID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	owned := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		owned[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return owned, nil
}

// A crash can happen on either side of the draft save. Only delete files
// recorded by this publication and still unreferenced by the owning Chat.
func (s *SQLiteStorage) recoverAttachmentPublication(dir *os.Root, threadDir, receipt string, retained *map[string]bool) error {
	raw, err := dir.ReadFile(receipt)
	if err != nil {
		return err
	}
	var publication attachmentPublication
	if json.Unmarshal(raw, &publication) != nil || filepath.Base(chatAttachmentPath(publication.ThreadID)) != threadDir {
		return errors.New("invalid attachment publication")
	}
	for _, id := range publication.IDs {
		parsed, err := uuid.Parse(id)
		if err != nil || parsed.String() != id {
			return errors.New("invalid published attachment identity")
		}
	}
	if *retained == nil {
		ids, err := s.retainedChatAttachments(publication.ThreadID)
		if err != nil {
			return err
		}
		*retained = ids
	}
	for _, id := range publication.IDs {
		if !(*retained)[id] {
			if err := dir.RemoveAll(id); err != nil {
				return err
			}
		}
	}
	if err := syncStorageDirectory(dir, "."); err != nil {
		return err
	}
	return dir.Remove(receipt)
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
		dir, err := root.OpenRoot(thread.Name())
		if err == nil {
			err = errors.Join(s.recoverThreadAttachments(dir, thread.Name()), dir.Close())
		}
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (s *SQLiteStorage) recoverThreadAttachments(dir *os.Root, threadDir string) error {
	items, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return err
	}
	var retained map[string]bool
	var failures []error
	for _, item := range items {
		prefix, id, ok := strings.Cut(item.Name(), "-")
		if !ok {
			continue
		}
		parsed, err := uuid.Parse(id)
		if err != nil || parsed.String() != id {
			continue
		}
		switch {
		case prefix == ".receipt" && item.Type().IsRegular():
			err = s.recoverAttachmentPublication(dir, threadDir, item.Name(), &retained)
		case (prefix == ".pending" || prefix == ".batch") && item.IsDir():
			err = dir.RemoveAll(item.Name())
		}
		if err != nil {
			failures = append(failures, err)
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
	var doc chatAttachments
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
			file, err := openChatAttachment(root, item, group.limit)
			if err != nil {
				return err
			}
			if group.image {
				err = validateChatImageHeader(file, item.SizeBytes)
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
func (service *ChatService) resolveChatAttachments(input c.ChatSendInput, prompt string) ([]codex.TurnInput, error) {
	return service.resolveChatMedia(input, prompt, nil)
}

func (service *ChatService) resolveChatMedia(input c.ChatSendInput, prompt string, overrides map[string]codex.TurnInput) ([]codex.TurnInput, error) {
	var doc chatAttachments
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
		file, err := openChatAttachment(root, item, c.ChatFileAttachmentLimit)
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
		if merged, ok := overrides[item.ID]; ok {
			result = append(result, merged)
			continue
		}
		data, mimeType, err := readChatImage(root, item)
		if err != nil {
			return nil, err
		}
		result = append(result, codex.TurnInput{Type: "image", URL: "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data)})
	}
	return result, nil
}

func openChatAttachment(root *os.Root, item c.ChatAttachment, limit int64) (*os.File, error) {
	id, err := uuid.Parse(item.ID)
	if err != nil || id.String() != item.ID || !validAttachmentName(item.Name) || item.SizeBytes < 0 || int64(item.SizeBytes) > limit {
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

func readChatImage(root *os.Root, item c.ChatAttachment) ([]byte, string, error) {
	file, err := openChatAttachment(root, item, c.ChatImageAttachmentLimit)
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

func (service *ChatService) readChatImage(threadID string, item c.ChatAttachment) ([]byte, error) {
	root, err := service.openChatAttachmentDirectory(threadID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	data, _, err := readChatImage(root, item)
	return data, err
}

func (service *ChatService) readChatImageChunk(ctx context.Context, input c.ChatImageChunkInput) ([]byte, error) {
	if !input.Valid() {
		return nil, errors.New("invalid Chat image chunk")
	}
	worktree, err := service.storage.chatThreadWorktree(ctx, input.ThreadID)
	if err != nil {
		return nil, err
	}
	if worktree != input.WorktreeID {
		return nil, sshPromptError("WORKTREE_HOST_MISMATCH", "The selected Worktree does not own this Chat.")
	}
	root, err := service.openChatAttachmentDirectory(input.ThreadID)
	if err != nil {
		return nil, missingChatAttachment()
	}
	defer func() { _ = root.Close() }()
	file, err := openChatAttachment(root, input.Image, c.ChatImageAttachmentLimit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	if err := validateChatImageHeader(file, input.Image.SizeBytes); err != nil {
		return nil, err
	}
	data := make([]byte, min(c.ChatImageRelayChunkBytes, input.Image.SizeBytes-input.Offset))
	if _, err := file.ReadAt(data, int64(input.Offset)); err != nil {
		return nil, err
	}
	return data, nil
}

func validateChatImageHeader(file *os.File, size int) error {
	header := make([]byte, min(512, size))
	if _, err := file.ReadAt(header, 0); err != nil || !c.ChatImageAttachment(http.DetectContentType(header)) {
		return missingChatAttachment()
	}
	return nil
}
