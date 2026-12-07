// Package jsonlines reads bounded newline-delimited frames from process pipes.
package jsonlines

import (
	"bufio"
	"errors"
	"io"
)

var errFrameTooLarge = errors.New("JSON line exceeds frame limit")

// Reader reuses a small read buffer. Large frames are owned by the caller
// until it finishes decoding them, rather than by the long-lived connection.
type Reader struct {
	input *bufio.Reader
	limit int
	err   error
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
	var frame []byte
	for {
		part, err := r.input.ReadSlice('\n')
		if err == nil {
			part = part[:len(part)-1]
		}
		if len(part) >= r.limit-len(frame) {
			r.err = errFrameTooLarge
			return nil, r.err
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
