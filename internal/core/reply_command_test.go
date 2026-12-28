package core

import (
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// The run button executes exactly what the reader sees, in the shell it was
// written for. A block that is an example, a script for a file, incomplete or
// deceptive must never be offered, as one click would run it.
func TestOnlyCompleteCommandsOfAReplyCanRun(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, language, code string
		windows              bool
		want                 string // empty when it cannot run
	}{
		{"command", "bash", "npm run build\n", false, "npm run build"},
		{"several lines", "sh", "cd web\nnpm ci && npm test", false, "cd web\nnpm ci && npm test"},
		{"session without its output", "console", "$ git status\nOn branch main\n$ make \\\n> all", false, "git status\nmake \\\nall"},
		{"session in a shell block", "bash", "$ ls\nREADME.md", false, "ls"},
		{"plain text", "", "rm -rf build", false, ""},
		{"other language", "python", "import os", false, ""},
		{"script file", "bash", "#!/bin/sh\necho hi", false, ""},
		{"placeholder", "bash", "git checkout <branch-name>", false, ""},
		{"elision", "bash", "docker run ... image", false, ""},
		{"redirection is no placeholder", "bash", "sort <input.txt >output.txt", false, "sort <input.txt >output.txt"},
		{"unfinished", "bash", "echo 'open", false, ""},
		{"text direction override", "bash", "echo \u202egnp.exe", false, ""},
		{"zero width", "bash", "curl example.com/\u200binstall", false, ""},
		{"escape character", "bash", "echo \x1b[8m; rm x", false, ""},
		{"no lasting effect", "bash", "cd web\nexport A=1", false, ""},
		{"only a comment", "bash", "# nothing", false, ""},
		{"too long", "bash", "echo " + strings.Repeat("a", c.MaxReplyCommandBytes), false, ""},
		{"PowerShell elsewhere", "powershell", "Get-ChildItem", false, ""},
		{"batch elsewhere", "bat", "dir", false, ""},
		{"plain words on Windows", "bash", "npm ci && npm test\ngit status", true, "npm ci && npm test & git status"},
		{"quotes on Windows", "bash", "git commit -m 'a b'", true, ""},
		{"variables on Windows", "bash", "echo $HOME", true, ""},
		{"other meaning on Windows", "bash", "mkdir -p a/b", true, ""},
	} {
		got, ok := ReplyCommand(test.language, test.code, test.windows)
		if ok != (test.want != "") || ok && got.Command != test.want {
			t.Errorf("%s: got %q, %v", test.name, got.Command, ok)
		}
	}
	if got, ok := ReplyCommand("powershell", "Get-ChildItem", true); !ok || !got.PowerShell {
		t.Error("a PowerShell command would not run in PowerShell", got, ok)
	}
}
