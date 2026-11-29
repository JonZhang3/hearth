package platform

import (
	"errors"
	"github.com/ebitengine/purego/objc"
)

// CopyNativeFile writes an NSURL object, preserving Finder's file clipboard
// format rather than replacing it with path text. Call on the App main thread.
func CopyNativeFile(path string) error {
	str := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), path)
	url := objc.ID(objc.GetClass("NSURL")).Send(objc.RegisterName("fileURLWithPath:"), str)
	array := objc.ID(objc.GetClass("NSArray")).Send(objc.RegisterName("arrayWithObject:"), url)
	board := objc.ID(objc.GetClass("NSPasteboard")).Send(objc.RegisterName("generalPasteboard"))
	board.Send(objc.RegisterName("clearContents"))
	if !objc.Send[bool](board, objc.RegisterName("writeObjects:"), array) {
		return errors.New("Could not copy file to clipboard")
	}
	return nil
}
