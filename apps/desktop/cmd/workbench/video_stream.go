package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

const videoChunkLimit = 1 << 20

// videoStream is a video that the system's player reads a range at a time, so
// its size does not matter. The Runtime serves each range, from this machine or
// an SSH host, and stops when the file changes.
type videoStream struct {
	url, mimeType string
	size          int64
	// read loses its context whenever the player seeks, which must not
	// interrupt the connection it shares with every other request.
	read    func(ctx context.Context, offset int64, length int) ([]byte, error)
	release func()
	// slots keeps the player's connections within the Runtime's read limit.
	slots chan struct{}
	life  context.Context
	end   context.CancelFunc
}

// videoStreams serves open videos to the system's player, which reads files and
// URLs only. It listens on the loopback interface, at addresses that cannot be
// guessed and that end with the player.
type videoStreams struct {
	mu      sync.Mutex
	address string
	streams map[string]*videoStream
}

func (s *videoStreams) add(stream *videoStream, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.address == "" {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return err
		}
		s.address, s.streams = listener.Addr().String(), map[string]*videoStream{}
		server := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
		go func() { _ = server.Serve(listener) }()
	}
	// Some systems tell the format from the extension.
	id := "/" + uuid.NewString() + strings.ToLower(path.Ext(name))
	stream.url = "http://" + s.address + id
	stream.slots = make(chan struct{}, 3)
	stream.life, stream.end = context.WithCancel(context.Background())
	s.streams[id] = stream
	return nil
}

// close ends the address, its reads and the Runtime's hold on the file. It may
// be called on a nil stream.
func (s *videoStreams) close(stream *videoStream) {
	if stream == nil {
		return
	}
	s.mu.Lock()
	_, open := s.streams[strings.TrimPrefix(stream.url, "http://"+s.address)]
	delete(s.streams, strings.TrimPrefix(stream.url, "http://"+s.address))
	s.mu.Unlock()
	if !open {
		return
	}
	stream.end()
	if stream.release != nil {
		go stream.release()
	}
}

func (s *videoStreams) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	stream := s.streams[r.URL.Path]
	local := r.Host == s.address
	s.mu.Unlock()
	if stream == nil || !local || r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(stream.life, cancel)()
	w.Header().Set("Content-Type", stream.mimeType)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", time.Time{}, &videoRange{ctx: ctx, stream: stream})
}

// videoRange reads one response's part of a stream. Its reads start small,
// since a player first asks for a few bytes.
type videoRange struct {
	ctx    context.Context
	stream *videoStream
	offset int64
	chunk  []byte
	length int
}

func (r *videoRange) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += r.offset
	case io.SeekEnd:
		offset += r.stream.size
	}
	if offset < 0 {
		return 0, errors.New("invalid video offset")
	}
	r.offset, r.chunk = offset, nil
	return offset, nil
}

func (r *videoRange) Read(p []byte) (int, error) {
	if r.offset >= r.stream.size {
		return 0, io.EOF
	}
	if len(r.chunk) == 0 {
		r.length = min(max(64<<10, r.length*2), videoChunkLimit)
		length := int(min(int64(r.length), r.stream.size-r.offset))
		select {
		case r.stream.slots <- struct{}{}:
		case <-r.ctx.Done():
			return 0, r.ctx.Err()
		}
		ctx, cancel := context.WithTimeout(r.ctx, 45*time.Second)
		chunk, err := r.stream.read(ctx, r.offset, length)
		cancel()
		<-r.stream.slots
		if err != nil {
			return 0, err
		}
		if len(chunk) != length {
			return 0, io.ErrUnexpectedEOF
		}
		r.chunk = chunk
	}
	count := copy(p, r.chunk)
	r.chunk = r.chunk[count:]
	r.offset += int64(count)
	return count, nil
}

// openWorktreeVideo streams the Worktree's current file.
func (d *desktop) openWorktreeVideo(ctx context.Context, worktree, relative string) (*videoStream, error) {
	owner := uuid.NewString()
	var resource c.FilePreviewResource
	if err := d.client.RequestWithIndependentWrite(ctx, c.FilePreviewOpenMethod, c.FileRequest{WorktreeID: worktree, RelativePath: relative, OwnerID: owner}, &resource); err != nil {
		return nil, err
	}
	request := c.FileRequest{OwnerID: owner, ResourceID: resource.ResourceID, Version: resource.Version}
	stream := &videoStream{
		mimeType: resource.MimeType, size: resource.Size,
		read: func(ctx context.Context, offset int64, length int) (chunk []byte, err error) {
			request := request
			request.Offset, request.Length = offset, length
			err = d.client.RequestWithIndependentWrite(ctx, c.FilePreviewReadMethod, request, &chunk)
			return chunk, err
		},
		release: func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = d.client.Request(ctx, "files.preview.close", c.FileRequest{OwnerID: owner, ResourceID: resource.ResourceID}, nil)
		},
	}
	err := ctx.Err()
	if err == nil && (resource.Size <= 0 || !strings.HasPrefix(resource.MimeType, "video/")) {
		err = errors.New("invalid video resource")
	}
	if err == nil {
		err = d.videoStreams.add(stream, relative)
	}
	if err != nil {
		stream.release()
		return nil, err
	}
	return stream, nil
}

// openExternalVideo streams the file outside the Worktree that tab may read.
func (d *desktop) openExternalVideo(tab *c.FileTab, result *c.FileReadResult) (*videoStream, error) {
	if result.Size <= 0 {
		return nil, errors.New("invalid video resource")
	}
	request := terminalFileRequest(tab)
	request.FileBaseline = &c.FileDiskBaseline{Kind: "existing", Size: &result.Size, Mtime: &result.Mtime}
	stream := &videoStream{
		mimeType: result.MimeType, size: result.Size,
		read: func(ctx context.Context, offset int64, length int) (chunk []byte, err error) {
			request := request
			request.FileOffset, request.FileLength = offset, length
			err = d.client.RequestWithIndependentWrite(ctx, "terminal.link.previewChunk", request, &chunk)
			return chunk, err
		},
	}
	if err := d.videoStreams.add(stream, *tab.ExternalPath); err != nil {
		return nil, err
	}
	return stream, nil
}
