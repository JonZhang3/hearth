package contracts

const (
	MarkdownImageOpenMethod  = "website.markdownImage.open"
	MarkdownImageReadMethod  = "website.markdownImage.read"
	MarkdownImageCloseMethod = "website.markdownImage.close"
	MarkdownImageByteLimit   = 12 << 20
	MarkdownImageChunkLimit  = 1 << 20
)

type MarkdownImageRequest struct {
	URL        string `json:"url,omitempty"`
	ResourceID string `json:"resourceId,omitempty"`
}

type MarkdownImageResource struct {
	ResourceID string `json:"resourceId"`
	Size       int64  `json:"size"`
}

type MarkdownImageChunk struct {
	Data []byte `json:"data,omitempty"`
	EOF  bool   `json:"eof,omitempty"`
}
