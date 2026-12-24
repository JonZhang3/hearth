package providers

import (
	"bytes"
	"strings"
	"time"
)

// CommandOptions describes a fully owned launch. Env is complete, not a patch;
// an empty environment never implicitly inherits the Hearth process environment.
type CommandOptions struct {
	Cwd         string
	Env         []string
	Timeout     time.Duration
	MaxBuffer   int
	WindowsHide bool
}
type CommandOutput struct{ Stdout, Stderr string }

// DecodeUTF8Text matches Node's UTF-8 replacement behavior for runtime data
// originally read with Buffer.toString or readFileSync's utf8 encoding.
func DecodeUTF8Text(data []byte) string { return decodeCommandUTF8(data) }

// decodeCommandUTF8 follows Buffer.toString replacement of invalid UTF-8,
// including one replacement for an incomplete but otherwise valid prefix.
func decodeCommandUTF8(data []byte) string {
	text, _ := decodeCommandUTF8Prefix(data, true)
	return text
}

func decodeCommandUTF8Prefix(data []byte, final bool) (string, []byte) {
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		first := data[i]
		if first < 0x80 {
			out = append(out, first)
			i++
			continue
		}
		length := 0
		switch {
		case first >= 0xc2 && first <= 0xdf:
			length = 2
		case first >= 0xe0 && first <= 0xef:
			length = 3
		case first >= 0xf0 && first <= 0xf4:
			length = 4
		}
		consumed := 1
		valid := length > 0
		for valid && consumed < length {
			if i+consumed >= len(data) {
				if !final {
					return string(out), append([]byte{}, data[i:]...)
				}
				valid = false
				break
			}
			next := data[i+consumed]
			low, high := byte(0x80), byte(0xbf)
			if consumed == 1 {
				switch first {
				case 0xe0:
					low = 0xa0
				case 0xed:
					high = 0x9f
				case 0xf0:
					low = 0x90
				case 0xf4:
					high = 0x8f
				}
			}
			if next < low || next > high {
				valid = false
				break
			}
			consumed++
		}
		if valid {
			out = append(out, data[i:i+length]...)
			i += length
		} else {
			out = append(out, 0xef, 0xbf, 0xbd)
			i += consumed
		}
	}
	return string(out), nil
}

func trimCommandText(text string) string {
	return strings.TrimFunc(text, func(r rune) bool {
		return strings.ContainsRune("\u0009\u000a\u000b\u000c\u000d\u0020\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff", r)
	})
}

type providerCommandCapture struct {
	name     string
	maximum  int
	size     int
	data     bytes.Buffer
	overflow func(string)
}

func (capture *providerCommandCapture) Write(data []byte) (int, error) {
	capture.size += len(data)
	if capture.size > capture.maximum {
		capture.overflow(capture.name)
	} else {
		_, _ = capture.data.Write(data)
	}
	return len(data), nil
}
