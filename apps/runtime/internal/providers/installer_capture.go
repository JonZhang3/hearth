package providers

import "unicode/utf16"

// Installer streams retain trailing UTF-16 units, unlike ordinary command byte
// limits. Pending UTF-8 prefixes are decoded only when complete or at stream EOF.
type installerTailCapture struct {
	limit   int
	pending []byte
	units   []uint16
}

// Write takes output directly from a command.
func (capture *installerTailCapture) Write(data []byte) (int, error) {
	capture.write(data)
	return len(data), nil
}

func (capture *installerTailCapture) write(data []byte) {
	combined := make([]byte, 0, len(capture.pending)+len(data))
	combined = append(combined, capture.pending...)
	combined = append(combined, data...)
	text, pending := decodeCommandUTF8Prefix(combined, false)
	capture.pending = pending
	capture.append(text)
}
func (capture *installerTailCapture) append(text string) {
	capture.units = append(capture.units, utf16.Encode([]rune(text))...)
	if len(capture.units) > capture.limit {
		capture.units = append([]uint16{}, capture.units[len(capture.units)-capture.limit:]...)
	}
}
func (capture *installerTailCapture) finish() {
	capture.append(decodeCommandUTF8(capture.pending))
	capture.pending = nil
}
func (capture *installerTailCapture) text() string { return string(utf16.Decode(capture.units)) }
