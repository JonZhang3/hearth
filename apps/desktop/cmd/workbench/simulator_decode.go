package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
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
	Decode(data []byte, source simulatorVideoSource) error
	Close()
}

// A preview frame owns the decoded video buffer.
type simulatorFrame struct {
	video    *n.YUVImage
	source   simulatorVideoSource
	recycled bool
}

type simulatorVideoSource struct {
	Mount         uint64 `json:"mount"`
	DisplayID     string `json:"displayId"`
	Feed          string `json:"feed"`
	Timestamp     uint64 `json:"timestamp"`
	SurfaceWidth  int    `json:"surfaceWidth"`
	SurfaceHeight int    `json:"surfaceHeight"`
}

func (source simulatorVideoSource) matches(geometry c.SimulatorResult) bool {
	if source.Mount == 0 || geometry.Width <= 0 || geometry.Height <= 0 {
		return true
	}
	if source.DisplayID != "" && geometry.DisplayID != "" {
		return source.DisplayID == geometry.DisplayID
	}
	// The active framebuffer can mount before display discovery. Duo's panels
	// have distinct physical surface sizes, regardless of encoding scale.
	return min(source.SurfaceWidth, source.SurfaceHeight) == int(min(geometry.Width, geometry.Height)+.5) &&
		max(source.SurfaceWidth, source.SurfaceHeight) == int(max(geometry.Width, geometry.Height)+.5)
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
	if frame != nil && !s.canPresentSimulatorSource(frame) {
		if s.shownFrame == nil || frame.source.Mount >= s.shownFrame.source.Mount {
			s.deferredSourceFrame.recycle()
			s.deferredSourceFrame = frame
		} else {
			frame.recycle()
		}
		frame = nil
	}
	if pending := s.deferredSourceFrame; pending != nil {
		switch {
		case frame == nil && s.canPresentSimulatorSource(pending):
			frame = pending
			s.deferredSourceFrame = nil
		case frame != nil && frame.source.Mount >= pending.source.Mount:
			pending.recycle()
			s.deferredSourceFrame = nil
		}
	}
	if frame != nil {
		dark := frame.blackVideo()
		confirmedIncoming := frame.source.Mount != 0 && s.shownFrame != nil && frame.source.Mount > s.shownFrame.source.Mount &&
			!s.duoDisplay.geometry.Transitioning && s.duoDisplay.geometry.DisplayID != "" && !s.shownFrame.source.matches(s.duoDisplay.geometry)
		if s.paintedLit && now.Before(s.hingePreviewUntil) && dark && !confirmedIncoming {
			if s.deferredHandoffFrame != frame {
				s.deferredHandoffFrame.recycle()
			}
			s.deferredHandoffFrame = frame
			return nil
		}
		s.deferredHandoffFrame.recycle()
		s.deferredHandoffFrame = nil
		s.paintedLit = !dark
		return frame
	}
	if s.deferredHandoffFrame != nil && (s.duoDisplay.geometry.DisplayID != "" && !s.duoDisplay.geometry.Transitioning || !now.Before(s.hingePreviewUntil)) {
		frame, s.deferredHandoffFrame = s.deferredHandoffFrame, nil
		confirmedIncoming := frame.source.Mount != 0 && s.shownFrame != nil && !s.shownFrame.source.matches(s.duoDisplay.geometry)
		if frame.size() == size && s.canPresentSimulatorSource(frame) && (confirmedIncoming || !now.Before(s.hingePreviewUntil)) {
			s.paintedLit = !frame.blackVideo()
			return frame
		}
		if s.canPresentSimulatorSource(frame) && now.Before(s.hingePreviewUntil) {
			s.deferredHandoffFrame = frame
			return nil
		}
		frame.recycle()
	}
	return nil
}

func simulatorSamePanel(a, b *simulatorFrame) bool {
	if a.source.DisplayID != "" && b.source.DisplayID != "" {
		return a.source.DisplayID == b.source.DisplayID
	}
	first, next := a.size(), b.size()
	return simulatorDuoInner(float32(first.X), float32(first.Y)) == simulatorDuoInner(float32(next.X), float32(next.Y))
}

func (s *simulatorTabView) canPresentSimulatorSource(frame *simulatorFrame) bool {
	return (s.shownFrame == nil || frame.source.Mount >= s.shownFrame.source.Mount) &&
		frame.source.matches(s.duoDisplay.geometry) && s.simulatorDuoTargetAllows(frame)
}

// Only exact preset endpoints predict the active side. Intermediate slider
// values continue to follow the simulator's display reports.
func (s *simulatorTabView) simulatorDuoTargetAllows(frame *simulatorFrame) bool {
	if s.hingeDraft != nil || s.hingeRequested.IsZero() && s.hingeRest == nil || s.hingeTarget > 0 && s.hingeTarget < 180 {
		return true
	}
	size := frame.size()
	return simulatorDuoInner(float32(size.X), float32(size.Y)) == (s.hingeTarget == 180)
}

func (s *simulatorTabView) simulatorDisplayWaiting() bool {
	return s.bezel.duo && s.shownFrame != nil &&
		(!s.shownFrame.source.matches(s.duoDisplay.geometry) || !s.simulatorDuoTargetAllows(s.shownFrame))
}

// Allow the active stream one keyframe and then one reopen to recover a
// missing incoming picture. The displayed texture stays mounted throughout.
func (s *simulatorTabView) recoverSimulatorDisplay(p *n.Painter, conn *simulatorConnection, now time.Time) {
	switch {
	case s.duoDisplay.waitUntil.IsZero():
	case !s.duoDisplay.geometry.Transitioning && !s.simulatorDisplayWaiting():
		s.duoDisplay.waitUntil = time.Time{}
	case now.Before(s.duoDisplay.waitUntil):
		p.After(s.duoDisplay.waitUntil.Sub(now))
	case !s.duoDisplay.askedForKeyframe:
		if !s.duoDisplay.hingeRetried && s.hingeDraft == nil && s.hingeRest != nil &&
			s.shownFrame != nil && !s.simulatorDuoTargetAllows(s.shownFrame) {
			// A reversed sweep can reach its final angle without activating
			// that side. Give the final HID angle one more chance to settle.
			s.duoDisplay.hingeRetried = true
			conn.queueHinge(simulatorHingeCommand(conn, s.hingeTarget))
			s.duoDisplay.waitUntil = now.Add(simulatorDuoHandoffWindow)
			p.After(simulatorDuoHandoffWindow)
			return
		}
		s.duoDisplay.askedForKeyframe = true
		s.duoDisplay.waitUntil = now.Add(time.Second)
		p.After(time.Second)
		select {
		case conn.needKeyframe <- struct{}{}:
		default:
		}
	default:
		s.duoDisplay.waitUntil = time.Time{}
		select {
		case conn.reopenPreview <- struct{}{}:
		default:
		}
	}
}
