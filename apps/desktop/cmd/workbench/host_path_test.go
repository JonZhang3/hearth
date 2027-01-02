package main

import (
	"runtime"
	"testing"
)

func TestProjectSourceIsNamedByItsFolder(t *testing.T) {
	for path, want := range map[string]string{`C:\Users\jon\Desktop\hearth`: "hearth", "/home/jo/x/": "x", "/": ""} {
		if got := (&projectSource{host: "host", path: path}).name(); got != want {
			t.Errorf("%q is named %q, want %q", path, got, want)
		}
	}
}

// Agents name files by absolute paths, those of the host's system.
func TestChatPathOnAHostWithAnotherSystem(t *testing.T) {
	root, full := `C:\Users\jon\hearth`, `C:\Users\jon\hearth\src\a b.go`
	paths := []string{full, "c:/users/jon/hearth/src/a b.go", "/C:/Users/jon/hearth/src/a b.go", "src/a b.go"}
	outside := []string{`C:\Users\jon\hearth2\a.go`, `C:\Users\jon\hearth\..\a.go`, "https://example.com/a.go", "mailto:a@example.com"}
	if runtime.GOOS == "windows" {
		root, full = "/home/jo/hearth", "/home/jo/hearth/src/a b.go"
		paths, outside = []string{full, "src/a b.go"}, []string{"/home/jo/hearth2/a.go", "/home/jo/hearth/../a.go"}
	}
	for _, path := range paths {
		for _, destination := range []bool{false, true} {
			for suffix, line := range map[string]int{"": 0, ":3": 3} {
				target, ok := resolveChatPath(path+suffix, root, destination)
				if !ok || !target.inside || target.full != full || target.relative != "src/a b.go" || target.line != line {
					t.Errorf("resolveChatPath(%q, %v) = %+v, %v", path+suffix, destination, target, ok)
				}
			}
		}
	}
	for _, path := range outside {
		if target, ok := resolveChatPath(path, root, true); ok && target.inside {
			t.Errorf("resolveChatPath(%q) = %+v", path, target)
		}
	}
	if !chatInlineLooksLikePath(full, root) {
		t.Errorf("%q is no path", full)
	}
}

// Inline code opens a web page only when all of it is a valid address, so a
// command or a template never sends the user to a wrong place.
func TestChatInlineCodeIsALinkOnlyForAWholeAddress(t *testing.T) {
	for value, want := range map[string]bool{
		"http://127.0.0.1:3000": true, "https://example.com/a?b=c#d": true, "http://[::1]:8080/": true,
		"http://localhost:<port>": false, "http://localhost:PORT": false, "https://example.com/[id]": false,
		"curl http://127.0.0.1:3000":      false,
		"https://user:secret@example.com": false, "about:blank": false, "127.0.0.1:3000": false, "https://": false,
	} {
		if got := chatInlineIsURL(value); got != want {
			t.Errorf("%q is a link: %v, want %v", value, got, want)
		}
	}
}
