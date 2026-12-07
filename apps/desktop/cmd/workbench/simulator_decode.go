package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"sync"
	"time"

	n "github.com/egoist/mygo/ui"
)

// simulatorAccessUnit converts the helper's Annex B access unit to AVCC, keeping
// the latest parameter sets for decoder startup and display reconfiguration.
func simulatorAccessUnit(data []byte, sps, pps *[]byte) (sample []byte, changed, keyframe bool) {
	start, length := simulatorStartCode(data)
	for start >= 0 {
		data = data[start+length:]
		next, nextLength := simulatorStartCode(data)
		nal := data
		if next >= 0 {
			nal = data[:next]
		}
		if len(nal) != 0 {
			switch nal[0] & 31 {
			case 7:
				if !bytes.Equal(*sps, nal) {
					*sps = bytes.Clone(nal)
					changed = true
				}
			case 8:
				if !bytes.Equal(*pps, nal) {
					*pps = bytes.Clone(nal)
					changed = true
				}
			case 9:
				// The access-unit delimiter belongs to the transport, not the picture.
			default:
				keyframe = keyframe || nal[0]&31 == 5
				sample = binary.BigEndian.AppendUint32(sample, uint32(len(nal)))
				sample = append(sample, nal...)
			}
		}
		start, length = next, nextLength
	}
	return
}

func simulatorStartCode(data []byte) (int, int) {
	for index := 0; index+2 < len(data); index++ {
		if data[index] != 0 || data[index+1] != 0 {
			continue
		}
		if data[index+2] == 1 {
			return index, 3
		}
		if data[index+2] == 0 && index+3 < len(data) && data[index+3] == 1 {
			return index, 4
		}
	}
	return -1, 0
}

type simulatorVideoDecoder interface {
	Decode(data []byte) error
	Close()
}

// A preview frame owns the decoded video buffer.
type simulatorFrame struct {
	video    *n.YUVImage
	recycled bool
}

// Decoded planes are reused instead of allocating a full picture per frame.
// A frame gives its planes back only when nothing can read them again: it
// was dropped before presentation, or the bitmap moved on to the next frame.
var simulatorPlanes [2]sync.Pool

func simulatorPlane(index, size int) []byte {
	if buffer, ok := simulatorPlanes[index].Get().(*[]byte); ok && cap(*buffer) >= size {
		return (*buffer)[:size]
	}
	return make([]byte, size)
}

func (f *simulatorFrame) recycle() {
	if f == nil || f.video == nil || f.recycled {
		return
	}
	f.recycled = true
	for index := range simulatorPlanes {
		if plane := f.video.Planes[index]; plane != nil {
			simulatorPlanes[index].Put(&plane)
		}
	}
}

func (f *simulatorFrame) size() image.Point {
	return image.Pt(f.video.Width, f.video.Height)
}

// blackVideo reports an unlit framebuffer from a sparse grid of luma samples.
func (f *simulatorFrame) blackVideo() bool {
	video := f.video
	if video == nil || video.Width <= 0 || video.Height <= 0 {
		return false
	}
	threshold := byte(22)
	if video.FullRange {
		threshold = 7
	}
	stride := video.Strides[0]
	for y := 1; y < 16; y += 2 {
		for x := 1; x < 16; x += 2 {
			offset := (video.Height*y/16)*stride + video.Width*x/16
			if offset >= len(video.Planes[0]) || video.Planes[0][offset] > threshold {
				return false
			}
		}
	}
	return true
}

func (s *simulatorTabView) previewFrame(frame *simulatorFrame, size image.Point, now time.Time) *simulatorFrame {
	if !s.bezel.duo {
		return frame
	}
	if frame != nil {
		if s.paintedLit && now.Before(s.hingePreviewUntil) && frame.blackVideo() {
			// The departing display can lose its backlight before the new surface produces a frame.
			if s.deferredDarkFrame != frame {
				s.deferredDarkFrame.recycle()
			}
			s.deferredDarkFrame = frame
			return nil
		}
		s.deferredDarkFrame.recycle()
		s.deferredDarkFrame = nil
		s.paintedLit = !frame.blackVideo()
		return frame
	}
	if s.deferredDarkFrame != nil && !now.Before(s.hingePreviewUntil) {
		frame, s.deferredDarkFrame = s.deferredDarkFrame, nil
		if frame.size() == size {
			s.paintedLit = false
			return frame
		}
		frame.recycle()
	}
	return nil
}
