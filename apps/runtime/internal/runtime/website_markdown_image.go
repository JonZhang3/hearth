package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type websiteImage struct {
	mu         sync.Mutex
	body       io.ReadCloser
	cancel     context.CancelFunc
	stopExpiry func() bool
	remaining  int
	closed     bool
}

// HandleMarkdownImage streams credential-free public images in bounded chunks.
// The Runtime owns each response body until EOF, explicit close or timeout.
func (m *WebsiteMetadata) HandleMarkdownImage(ctx context.Context, request c.Request) (any, error) {
	var input c.MarkdownImageRequest
	if len(request.Host) != 0 || json.Unmarshal(request.Params, &input) != nil {
		return nil, errors.New("Invalid Markdown image request")
	}
	switch request.Method {
	case c.MarkdownImageOpenMethod:
		return m.openMarkdownImage(ctx, input.URL)
	case c.MarkdownImageReadMethod:
		return m.readMarkdownImage(ctx, input.ResourceID)
	case c.MarkdownImageCloseMethod:
		m.closeMarkdownImage(input.ResourceID)
		return nil, nil
	default:
		return nil, errors.New("Unknown Markdown image request")
	}
}

func (m *WebsiteMetadata) openMarkdownImage(ctx context.Context, dest string) (*c.MarkdownImageResource, error) {
	target, err := url.Parse(dest)
	if err != nil || !websiteMetadataURL(target) || !websiteMetadataHost(target.Hostname()) {
		return nil, errors.New("Markdown image is not publicly available")
	}
	target.Fragment, target.RawFragment = "", ""
	select {
	case m.images <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
		return nil, errors.New("Too many Markdown images are loading")
	}

	// Cancellation owns connection setup; a successful open transfers the
	// bounded HTTP lifetime to its resource so it can be read across RPCs.
	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
	stopOpen := context.AfterFunc(ctx, cancel)
	defer stopOpen()
	transferred := false
	defer func() {
		if !transferred {
			cancel()
			<-m.images
		}
	}()
	response, err := m.fetchImage(fetchCtx, target)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("Markdown image request failed")
	}
	defer func() {
		if !transferred {
			_ = response.Body.Close()
		}
	}()
	if !validMarkdownImageResponse(response) {
		return nil, errors.New("Markdown image response is unavailable or too large")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id := uuid.NewString()
	remaining := c.MarkdownImageByteLimit
	if response.ContentLength > 0 {
		remaining = int(response.ContentLength)
	}
	resource := &websiteImage{body: response.Body, cancel: cancel, remaining: remaining}
	m.mu.Lock()
	m.imageBodies[id] = resource
	resource.stopExpiry = context.AfterFunc(fetchCtx, func() { m.closeMarkdownImage(id) })
	m.mu.Unlock()
	transferred = true
	return &c.MarkdownImageResource{ResourceID: id, Size: response.ContentLength}, nil
}

func validMarkdownImageResponse(response *http.Response) bool {
	mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	encoding := response.Header.Get("Content-Encoding")
	return response.StatusCode == http.StatusOK && strings.HasPrefix(mediaType, "image/") &&
		(encoding == "" || strings.EqualFold(encoding, "identity")) &&
		response.ContentLength != 0 && response.ContentLength <= c.MarkdownImageByteLimit
}

func (m *WebsiteMetadata) readMarkdownImage(ctx context.Context, id string) (*c.MarkdownImageChunk, error) {
	m.mu.Lock()
	resource := m.imageBodies[id]
	m.mu.Unlock()
	if resource == nil {
		return nil, errors.New("Markdown image is unavailable")
	}
	resource.mu.Lock()
	if resource.closed || ctx.Err() != nil {
		resource.mu.Unlock()
		return nil, errors.New("Markdown image is unavailable")
	}
	data := make([]byte, min(c.MarkdownImageChunkLimit, resource.remaining+1))
	count := 0
	var err error
	for count < len(data) && err == nil {
		var read int
		read, err = resource.body.Read(data[count:])
		count += read
	}
	resource.remaining -= count
	oversized := resource.remaining < 0
	if err != nil || oversized {
		resource.closed = true
	}
	resource.mu.Unlock()

	if err != nil || oversized {
		m.closeMarkdownImage(id)
	}
	if oversized {
		return nil, errors.New("Markdown image response is too large")
	}
	if err != nil && err != io.EOF {
		return nil, errors.New("Markdown image response could not be read")
	}
	return &c.MarkdownImageChunk{Data: data[:count], EOF: err != nil}, nil
}

func (m *WebsiteMetadata) closeMarkdownImage(id string) {
	m.mu.Lock()
	resource := m.imageBodies[id]
	if resource != nil {
		delete(m.imageBodies, id)
	}
	m.mu.Unlock()
	if resource == nil {
		return
	}
	if resource.stopExpiry != nil {
		resource.stopExpiry()
	}
	resource.cancel()
	resource.mu.Lock()
	resource.closed = true
	_ = resource.body.Close()
	resource.mu.Unlock()
	<-m.images
}
