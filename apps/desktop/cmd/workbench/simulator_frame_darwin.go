//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework CoreGraphics -framework CoreFoundation
#include <CoreGraphics/CoreGraphics.h>
#include <stdlib.h>
#include <string.h>
#include <math.h>

static uint8_t *simulatorReadMask(const char *path, int *width, int *height) {
	CFURLRef url = CFURLCreateFromFileSystemRepresentation(NULL, (const UInt8 *)path, strlen(path), false);
	if (!url) return NULL;
	CGPDFDocumentRef document = CGPDFDocumentCreateWithURL(url);
	CFRelease(url);
	if (!document) return NULL;
	CGPDFPageRef page = CGPDFDocumentGetPage(document, 1);
	CGRect box = page ? CGPDFPageGetBoxRect(page, kCGPDFMediaBox) : CGRectZero;
	CGFloat w = box.size.width, h = box.size.height;
	uint8_t *alpha = NULL;
	if (isfinite(w) && isfinite(h) && w >= 1 && h >= w && h/w <= 4) {
		*height = (int)fmin(h, 1800);
		*width = (int)round(w * (*height) / h);
		alpha = calloc((size_t)*width, *height);
		CGContextRef context = alpha ? CGBitmapContextCreate(alpha, *width, *height, 8, *width, NULL, kCGImageAlphaOnly) : NULL;
		if (context) {
			CGContextScaleCTM(context, *width / w, *height / h);
			CGContextTranslateCTM(context, -box.origin.x, -box.origin.y);
			CGContextDrawPDFPage(context, page);
			CGContextRelease(context);
		} else {
			free(alpha);
			alpha = NULL;
		}
	}
	CGPDFDocumentRelease(document);
	return alpha;
}
*/
import "C"

import (
	"context"
	"encoding/json"
	"image"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"
)

func loadSimulatorScreenMasks(ctx context.Context, profile string, includeDisplayGeometry bool) []*simulatorScreenMask {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	resources := filepath.Join(profile, "Contents", "Resources")
	if includeDisplayGeometry {
		if masks := loadSimulatorDisplayMasks(ctx, resources); len(masks) > 0 {
			return masks
		}
	}
	raw, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-extract", "framebufferMask", "raw", "-o", "-", filepath.Join(resources, "profile.plist")).Output()
	if err != nil {
		return nil
	}
	if mask := readSimulatorScreenMask(resources, strings.TrimSpace(string(raw))); mask != nil {
		return []*simulatorScreenMask{mask}
	}
	return nil
}

func loadSimulatorDisplayMasks(ctx context.Context, resources string) []*simulatorScreenMask {
	raw, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-extract", "capabilities.displays", "json", "-o", "-", filepath.Join(resources, "capabilities.plist")).Output()
	if err != nil {
		return nil
	}
	var displays []struct {
		DisplayType, FramebufferMaskIdentifier                         string
		Width, Height, Scale                                           float32
		CornerRadiusUL, CornerRadiusUR, CornerRadiusLR, CornerRadiusLL float32
	}
	if json.Unmarshal(raw, &displays) != nil {
		return nil
	}
	var masks []*simulatorScreenMask
	for _, display := range displays {
		short := min(display.Width, display.Height)
		if display.DisplayType != "integrated" || short <= 0 || display.Scale <= 0 {
			continue
		}
		mask := readSimulatorScreenMask(resources, display.FramebufferMaskIdentifier)
		if mask == nil {
			continue
		}
		scale := display.Scale / short
		mask.radii = [4]float32{display.CornerRadiusUL * scale, display.CornerRadiusUR * scale, display.CornerRadiusLR * scale, display.CornerRadiusLL * scale}
		masks = append(masks, mask)
	}
	return masks
}

func readSimulatorScreenMask(resources, name string) *simulatorScreenMask {
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name {
		return nil
	}
	path := C.CString(filepath.Join(resources, name+".pdf"))
	defer C.free(unsafe.Pointer(path))
	var width, height C.int
	pixels := C.simulatorReadMask(path, &width, &height)
	if pixels == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(pixels))
	return newSimulatorScreenMask(&image.Alpha{Pix: C.GoBytes(unsafe.Pointer(pixels), width*height), Stride: int(width), Rect: image.Rect(0, 0, int(width), int(height))})
}
