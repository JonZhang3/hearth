package contracts

const (
	// ChatFileAttachmentLimit bounds contents carried in a message. A file named
	// by its path has no limit, since its contents are never held in memory.
	ChatFileAttachmentLimit  = 50 * 1024 * 1024
	ChatImageAttachmentLimit = 10 * 1024 * 1024
	ChatDraftImageLimit      = 8
	// ChatImageRelayChunkBytes leaves room for base64 encoding in a Relay frame.
	ChatImageRelayChunkBytes = 4 * 1024 * 1024
)

// Staged imports become readable only after the desktop accepts the whole selection.
type ChatAttachmentBatch struct {
	ThreadID string `json:"threadId"`
	BatchID  string `json:"batchId"`
	Commit   bool   `json:"commit"`
}

// ChatLocalAttachmentImport attaches Data as a copy that the Chat keeps, or the
// file at Path. A local Chat only refers to that file, so moving or deleting it
// makes the attachment unavailable, unless Copy asks for a copy of a file that
// will not stay. An SSH host always receives a copy.
type ChatLocalAttachmentImport struct {
	Replacement     string `json:"replacement,omitempty"`
	SeparateMessage bool   `json:"separateMessage,omitempty"`
	BatchID         string `json:"batchId,omitempty"`
	ThreadID        string `json:"threadId"`
	Name            string `json:"name"`
	Data            []byte `json:"data,omitempty"`
	Path            string `json:"path,omitempty"`
	Copy            bool   `json:"copy,omitempty"`
}

// ChatAttachmentProgressMethod reports how much of a batch's current file was
// copied, and stops it when asked. The import itself then fails.
const ChatAttachmentProgressMethod = "chat.attachments.progress"

type ChatAttachmentProgressInput struct {
	BatchID string `json:"batchId"`
	Cancel  bool   `json:"cancel,omitempty"`
}

type ChatAttachmentProgress struct {
	CopiedBytes int64 `json:"copiedBytes"`
}

type ChatAttachment struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	MimeType  string `json:"mimeType"`
	SizeBytes int    `json:"sizeBytes"`
}

// CodexHistoryImageRead identifies a projected user message, never a client-supplied path.
type CodexHistoryImageRead struct {
	WorktreeID string `json:"worktreeId"`
	ThreadID   string `json:"threadId"`
	MessageID  string `json:"messageId"`
	Index      int    `json:"index"`
}

// ChatToolImageRead identifies a tool result in its owning chat.
type ChatToolImageRead struct {
	WorktreeID string `json:"worktreeId"`
	ThreadID   string `json:"threadId"`
	ActivityID string `json:"activityId"`
}

// ChatAttachmentStateMethod reports whether an attachment of a local Chat can
// still be read. It takes a ChatImageReadInput, for files as well.
const ChatAttachmentStateMethod = "chat.attachments.state"

type ChatAttachmentState struct {
	Available bool `json:"available"`
	// Version changes with the contents of the person's own file. It is empty
	// for a copy, which never changes.
	Version string `json:"version,omitempty"`
	// Path is the person's own file, or the copy the Chat keeps.
	Path string `json:"path,omitempty"`
}

type ChatImageReadInput struct {
	ThreadID   string         `json:"threadId"`
	WorktreeID string         `json:"worktreeId,omitempty"`
	Image      ChatAttachment `json:"image"`
}

type ChatImageChunkInput struct {
	ChatImageReadInput
	Offset int `json:"offset"`
}

func (input ChatImageChunkInput) Valid() bool {
	return input.WorktreeID != "" && input.ThreadID != "" &&
		input.Image.SizeBytes > 0 && input.Image.SizeBytes <= ChatImageAttachmentLimit &&
		input.Offset >= 0 && input.Offset < input.Image.SizeBytes && input.Offset%ChatImageRelayChunkBytes == 0
}

func ChatImageAttachment(mime string) bool {
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

// ChatComposerMCPServer describes one Provider-reported server in Chat.
type ChatComposerMCPServer struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// HistoryFileRef locates a file in a Provider transcript without retaining its bytes.
type HistoryFileRef struct {
	Rollout bool   `json:"rollout,omitempty"`
	Turn    string `json:"turn"`
	Item    string `json:"item"`
	Name    string `json:"name"`
	Path    string `json:"path,omitempty"`
}

type HistoryFileRequest struct {
	// ActivityID and ResultIndex address a stored tool attachment in its owning Chat.
	ActivityID  string `json:"activityId,omitempty"`
	ResultIndex int    `json:"resultIndex,omitempty"`
	WorktreeID  string `json:"worktreeId"`
	ThreadID    string `json:"threadId"`
	MessageID   string `json:"messageId,omitempty"`
	HistoryFileRef
	Occurrence int `json:"occurrence,omitempty"`
}

type HistoryFileContent struct {
	// OriginalUnavailable marks an unverified legacy path after the source rollout disappeared.
	OriginalUnavailable bool   `json:"originalUnavailable,omitempty"`
	Data                []byte `json:"data"`
	Path                string `json:"path,omitempty"`
}
