// Package jsonlines reads bounded newline-delimited frames from process pipes.
package jsonlines

import (
	"bufio"
	"io"
)

// headLimit is how much of an oversized frame its error keeps.
const headLimit = 4096

// FrameTooLargeError reports a frame over the limit. Reading can continue: the
// next call starts after that frame. Head is the beginning of the frame.
type FrameTooLargeError struct{ Head []byte }

func (*FrameTooLargeError) Error() string { return "JSON line exceeds frame limit" }

// Reader reuses a small read buffer. Large frames are owned by the caller
// until it finishes decoding them, rather than by the long-lived connection.
type Reader struct {
	input *bufio.Reader
	limit int
	err   error
	skip  bool // The rest of an oversized frame is still unread.
}

// NewReader limits frames to fewer than limit bytes before the newline,
// matching bufio.Scanner's limit for newline-delimited input.
func NewReader(input io.Reader, limit int) *Reader {
	return &Reader{input: bufio.NewReader(input), limit: limit}
}

// ReadFrame returns the next frame without its CRLF or LF terminator.
// A small frame may share the read buffer and is valid until the next call.
func (r *Reader) ReadFrame() ([]byte, error) {
	if r.err != nil {
		return nil, r.err
	}
	for r.skip {
		_, err := r.input.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			continue
		}
		r.skip = false
		if err != nil {
			r.err = err
			return nil, err
		}
	}
	var frame []byte
	for {
		part, err := r.input.ReadSlice('\n')
		if err == nil {
			part = part[:len(part)-1]
		}
		if len(part) >= r.limit-len(frame) {
			head := append(append([]byte(nil), frame[:min(len(frame), headLimit)]...), part...)
			r.skip = err == bufio.ErrBufferFull
			if err != nil && !r.skip {
				r.err = err
			}
			return nil, &FrameTooLargeError{Head: head[:min(len(head), headLimit)]}
		}
		if err == bufio.ErrBufferFull {
			frame = append(frame, part...)
			continue
		}
		if frame == nil {
			frame = part
		} else {
			frame = append(frame, part...)
		}
		r.err = err
		if len(frame) == 0 && err != nil {
			return nil, err
		}
		if len(frame) > 0 && frame[len(frame)-1] == '\r' {
			frame = frame[:len(frame)-1]
		}
		return frame, nil
	}
}
