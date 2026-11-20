package contracts

const (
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

type ChatNativeAttachmentImport struct {
	BatchID  string `json:"batchId,omitempty"`
	ThreadID string `json:"threadId"`
	Name     string `json:"name"`
	Data     []byte `json:"data"`
}

type ChatAttachment struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	MimeType  string `json:"mimeType"`
	SizeBytes int    `json:"sizeBytes"`
}

type ChatImageReadInput struct {
	ThreadID    string         `json:"threadId"`
	WorkspaceID string         `json:"workspaceId,omitempty"`
	Image       ChatAttachment `json:"image"`
}

type ChatImageChunkInput struct {
	ChatImageReadInput
	Offset int `json:"offset"`
}

func (input ChatImageChunkInput) Valid() bool {
	return input.WorkspaceID != "" && input.ThreadID != "" &&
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
