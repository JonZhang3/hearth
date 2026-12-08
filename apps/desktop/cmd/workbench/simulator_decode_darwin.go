//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework VideoToolbox -framework CoreMedia -framework CoreVideo -framework CoreFoundation
#include <VideoToolbox/VideoToolbox.h>
#include <CoreVideo/CoreVideo.h>
#include <stdlib.h>
#include <stdint.h>

extern void simulatorDecoded(uintptr_t handle, uintptr_t sequence, void *buffer);

static int decoderMatrix(CVPixelBufferRef image) {
  CFTypeRef matrix = CVBufferCopyAttachment(image, kCVImageBufferYCbCrMatrixKey, NULL);
  int result = 1;
  if (matrix) {
    if (CFEqual(matrix, kCVImageBufferYCbCrMatrix_ITU_R_601_4)) result = 0;
    if (CFEqual(matrix, kCVImageBufferYCbCrMatrix_ITU_R_2020)) result = 2;
    CFRelease(matrix);
  }
  return result;
}

typedef struct {
	CMVideoFormatDescriptionRef format;
	VTDecompressionSessionRef session;
	uintptr_t handle;
} Decoder;

static void decoded(void *context, void *frame, OSStatus status, VTDecodeInfoFlags flags,
					CVImageBufferRef image, CMTime pts, CMTime duration) {
	Decoder *d = context;
	if (status || !image) {
		simulatorDecoded(d->handle, (uintptr_t)frame, NULL);
		return;
	}
	simulatorDecoded(d->handle, (uintptr_t)frame, (void *)image);
}

static void destroyDecoder(Decoder *d) {
	if (!d) return;
	if (d->session) {
		VTDecompressionSessionWaitForAsynchronousFrames(d->session);
		VTDecompressionSessionInvalidate(d->session);
		CFRelease(d->session);
	}
	if (d->format) CFRelease(d->format);
	free(d);
}

static Decoder *createDecoder(const uint8_t *sps, size_t spsSize, const uint8_t *pps, size_t ppsSize, uintptr_t handle) {
	Decoder *d = calloc(1, sizeof(Decoder));
	if (!d) return NULL;
 d->handle = handle;
	const uint8_t *sets[] = {sps, pps};
	size_t sizes[] = {spsSize, ppsSize};
	if (CMVideoFormatDescriptionCreateFromH264ParameterSets(NULL, 2, sets, sizes, 4, &d->format)) {
		destroyDecoder(d);
		return NULL;
	}
	int32_t format = kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange;
	CFNumberRef value = CFNumberCreate(NULL, kCFNumberSInt32Type, &format);
	const void *keys[] = {kCVPixelBufferPixelFormatTypeKey};
	const void *values[] = {value};
	CFDictionaryRef attributes = CFDictionaryCreate(NULL, keys, values, 1,
		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	VTDecompressionOutputCallbackRecord callback = {decoded, d};
	OSStatus status = VTDecompressionSessionCreate(NULL, d->format, NULL, attributes, &callback, &d->session);
	CFRelease(attributes);
	CFRelease(value);
	if (status) {
		destroyDecoder(d);
		return NULL;
	}
	return d;
}

static void waitForFrames(Decoder *d) {
 VTDecompressionSessionWaitForAsynchronousFrames(d->session);
}

static OSStatus decodeSample(Decoder *d, const uint8_t *bytes, size_t size, uintptr_t sequence) {
	CMBlockBufferRef block = NULL;
	OSStatus status = CMBlockBufferCreateWithMemoryBlock(NULL, NULL, size, NULL, NULL, 0, size,
		kCMBlockBufferAssureMemoryNowFlag, &block);
	if (status) return status;
	status = CMBlockBufferReplaceDataBytes(bytes, block, 0, size);
	CMSampleBufferRef sample = NULL;
	if (!status) status = CMSampleBufferCreateReady(NULL, block, d->format, 1, 0, NULL, 1, &size, &sample);
	if (!status) {
		status = VTDecompressionSessionDecodeFrame(d->session, sample,
            kVTDecodeFrame_EnableAsynchronousDecompression, (void *)sequence, NULL);
	}
	if (sample) CFRelease(sample);
	CFRelease(block);
	return status;
}
*/
import "C"

import (
	"errors"
	n "github.com/egoist/mygo/ui"
	"runtime/cgo"
	"sync"
	"sync/atomic"
	"unsafe"
)

type simulatorMacDecoder struct {
	decoder         *C.Decoder
	sps, pps        []byte
	handle          cgo.Handle
	pending         int
	failed          atomic.Bool
	sequence        uintptr
	sourcesMu       sync.Mutex
	sources         [simulatorDecodeDepth]simulatorPendingSource
	deliver         func(*simulatorFrame)
	requestKeyframe func()
}

// At most this many samples are in flight between waits, so each one keeps
// its source in its own slot until its callback runs.
const simulatorDecodeDepth = 4

type simulatorPendingSource struct {
	sequence uintptr // Zero marks an empty slot.
	source   simulatorVideoSource
}

func (d *simulatorMacDecoder) storeSource(sequence uintptr, source simulatorVideoSource) {
	d.sourcesMu.Lock()
	d.sources[sequence%simulatorDecodeDepth] = simulatorPendingSource{sequence, source}
	d.sourcesMu.Unlock()
}

func (d *simulatorMacDecoder) takeSource(sequence uintptr) (simulatorVideoSource, bool) {
	d.sourcesMu.Lock()
	defer d.sourcesMu.Unlock()
	slot := &d.sources[sequence%simulatorDecodeDepth]
	if slot.sequence != sequence {
		return simulatorVideoSource{}, false
	}
	slot.sequence = 0
	return slot.source, true
}

func newSimulatorDecoder(deliver func(*simulatorFrame), requestKeyframe func()) simulatorVideoDecoder {
	d := &simulatorMacDecoder{deliver: deliver, requestKeyframe: requestKeyframe}
	d.handle = cgo.NewHandle(d)
	return d
}

func (d *simulatorMacDecoder) reset() {
	C.destroyDecoder(d.decoder)
	d.sourcesMu.Lock()
	d.sources = [simulatorDecodeDepth]simulatorPendingSource{}
	d.sourcesMu.Unlock()
	d.decoder = nil
	d.pending = 0
	d.failed.Store(false)
}

func (d *simulatorMacDecoder) Close() {
	d.reset()
	d.handle.Delete()
}

func (d *simulatorMacDecoder) Decode(data []byte, source simulatorVideoSource) error {
	if d.failed.Load() {
		d.reset()
	}
	sample, changed, keyframe := simulatorAccessUnit(data, &d.sps, &d.pps)
	if changed {
		d.reset()
	}
	if d.decoder == nil {
		if !keyframe || len(d.sps) == 0 || len(d.pps) == 0 {
			return nil
		}
		d.decoder = C.createDecoder((*C.uint8_t)(unsafe.Pointer(&d.sps[0])), C.size_t(len(d.sps)),
			(*C.uint8_t)(unsafe.Pointer(&d.pps[0])), C.size_t(len(d.pps)), C.uintptr_t(d.handle))
		if d.decoder == nil {
			return errors.New("Could not configure the simulator video decoder")
		}
	}
	if len(sample) == 0 {
		return nil
	}
	d.sequence++
	d.storeSource(d.sequence, source)
	if C.decodeSample(d.decoder, (*C.uint8_t)(unsafe.Pointer(&sample[0])), C.size_t(len(sample)), C.uintptr_t(d.sequence)) != 0 {
		d.reset() // Recover on the next IDR after a display transition.
		return errors.New("Could not decode the simulator video frame")
	}
	d.pending++
	if d.pending == simulatorDecodeDepth {
		// Bound submissions while letting callbacks present frames as they are decoded.
		C.waitForFrames(d.decoder)
		d.pending = 0
	}
	return nil
}

//export simulatorDecoded
func simulatorDecoded(handle C.uintptr_t, sequence C.uintptr_t, raw unsafe.Pointer) {
	d := cgo.Handle(handle).Value().(*simulatorMacDecoder)
	source, ok := d.takeSource(uintptr(sequence))
	if !ok {
		return
	}
	if raw == nil {
		if !d.failed.Swap(true) {
			d.requestKeyframe()
		}
		return
	}
	if frame := simulatorVideoPlanes((*C.struct___CVBuffer)(raw)); frame != nil {
		d.deliver(&simulatorFrame{video: frame, source: source})
	}
}

func simulatorVideoPlanes(buffer *C.struct___CVBuffer) *n.YUVImage {
	flags := C.CVPixelBufferLockFlags(C.kCVPixelBufferLock_ReadOnly)
	if C.CVPixelBufferLockBaseAddress(buffer, flags) != 0 {
		return nil
	}
	defer C.CVPixelBufferUnlockBaseAddress(buffer, flags)
	width, height := int(C.CVPixelBufferGetWidth(buffer)), int(C.CVPixelBufferGetHeight(buffer))
	if width <= 0 || height <= 0 || width > 8192 || height > 8192 || C.CVPixelBufferGetPlaneCount(buffer) != 2 {
		return nil
	}
	frame := &n.YUVImage{Format: n.NV12, Width: width, Height: height, Matrix: n.YUVMatrix(C.decoderMatrix(buffer)), FullRange: C.CVPixelBufferGetPixelFormatType(buffer) == C.kCVPixelFormatType_420YpCbCr8BiPlanarFullRange}
	for plane, rows := range []int{height, (height + 1) / 2} {
		stride := int(C.CVPixelBufferGetBytesPerRowOfPlane(buffer, C.size_t(plane)))
		minStride := width
		if plane == 1 {
			minStride = 2 * ((width + 1) / 2)
		}
		base := C.CVPixelBufferGetBaseAddressOfPlane(buffer, C.size_t(plane))
		if base == nil || stride < minStride || stride > 16384 || plane == 1 && stride%2 != 0 ||
			int(C.CVPixelBufferGetHeightOfPlane(buffer, C.size_t(plane))) < rows {
			return nil
		}
		// Keep plane data after VideoToolbox reclaims its output buffer.
		frame.Planes[plane] = simulatorPlane(plane, stride*rows)
		copy(frame.Planes[plane], unsafe.Slice((*byte)(base), stride*rows))
		frame.Strides[plane] = stride
	}
	return frame
}
