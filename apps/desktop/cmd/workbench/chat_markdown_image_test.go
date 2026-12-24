package main

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A reply from a remote host must not choose a file on this computer. A local
// Chat's reply may show one outside its Worktree.
func TestChatMarkdownImageReadsLocalFilesOnlyForLocalWorktrees(t *testing.T) {
	t.Parallel()
	drive, file := "", "file://"
	if runtime.GOOS == "windows" {
		drive, file = "C:", "file:///"
	}
	root, outside := drive+"/Users/test/project", drive+"/Users/test/Documents/My%20image.png"
	image := filepath.FromSlash(drive + "/Users/test/Documents/My image.png")
	for _, test := range []struct {
		href, source string
		localImages  bool
		local        bool
	}{
		{outside, image, true, true},
		{file + outside, image, true, true},
		{outside, outside, false, false},
		{file + outside, file + outside, false, false},
		{root + "/docs/image.png", "docs/image.png", false, false},
		{root + "/../secret.png", filepath.FromSlash(drive + "/Users/test/secret.png"), true, true},
		{root + "/../secret.png", root + "/../secret.png", false, false},
		{"//host/image.png", "//host/image.png", true, false},
		{"../image.png", "../image.png", true, false},
	} {
		state := &chatMarkdownState{worktree: "worktree", worktreePath: filepath.FromSlash(root), localImages: test.localImages}
		source, local := chatMarkdownImageTarget(test.href, state)
		if source != test.source || local != test.local {
			t.Errorf("%q with local images %v resolved to %q, %v", test.href, test.localImages, source, local)
		}
	}
}

// A reply's images load without a click, so none may make Windows sign in to a
// host that the reply names.
func TestChatMarkdownImageNeverReadsNetworkOrDevicePaths(t *testing.T) {
	t.Parallel()
	for _, path := range []string{`\\host\share\x.png`, `//host/share/x.png`, `\/host\share\x.png`, `\\?\UNC\host\share\x.png`, `\\.\pipe\x`, `\??\UNC\host\share\x.png`} {
		if _, err := readLocalMarkdownImage(path); err == nil || !strings.Contains(err.Error(), "network share or device") {
			t.Errorf("%q was looked up: %v", path, err)
		}
	}
	for _, path := range []string{`C:\Users\test\x.png`, "/Users/test/x.png"} {
		if networkOrDevicePath(path) {
			t.Errorf("%q on this computer is refused", path)
		}
	}
	if runtime.GOOS != "windows" {
		return
	}
	state := &chatMarkdownState{worktree: "worktree", worktreePath: `C:\project`, localImages: true}
	for _, href := range []string{`\\host\share\x.png`, `%5C%5Chost%5Cshare%5Cx.png`, `/%5Chost/share/x.png`, `file:////host/share/x.png`, `file:///%5C%5Chost/share/x.png`, `\\?\UNC\host\share\x.png`} {
		if source, local := chatMarkdownImageTarget(href, state); local {
			t.Errorf("%q would read %q", href, source)
		}
	}
}
