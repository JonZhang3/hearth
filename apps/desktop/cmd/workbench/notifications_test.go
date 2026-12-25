package main

import "testing"

func TestNotificationMarkdownIsPlainText(t *testing.T) {
	for source, want := range map[string]string{
		"## Done\n\nI **fixed** the _bug_ in `main.go`.":     "Done I fixed the bug in main.go.",
		"1. Build\n2. Test [it](https://example.com)":        "1. Build 2. Test it",
		"- [x] one\n- two\n\n> quoted ~~gone~~":              "one two quoted gone",
		"Run:\n\n```go\nx := a[1] * b_c_d\n```":              "Run: x := a[1] * b_c_d",
		"| Name | Size |\n| --- | --- |\n| **a** | 1 |":      "Name Size a 1",
		"keep snake_case_names and 2 * 3 * 4":                "keep snake_case_names and 2 * 3 * 4",
		"\x1b[32mgreen\x1b[0m ![shot](a.png) <b>bold</b> ok": "green shot bold ok",
	} {
		if got := notificationText(notificationMarkdown(source), 180); got != want {
			t.Errorf("%q reads %q, want %q", source, got, want)
		}
	}
}

func TestCodeBlockLanguageLabel(t *testing.T) {
	for language, want := range map[string]string{
		"": "Plain Text", "text": "Plain Text", "go": "Go", "Python": "Python", "c++": "C++", "js": "JavaScript", "bash": "Shell", "gleam": "gleam",
	} {
		if got := markdownLanguageLabel(language); got != want {
			t.Errorf("%q is labeled %q, want %q", language, got, want)
		}
	}
}
