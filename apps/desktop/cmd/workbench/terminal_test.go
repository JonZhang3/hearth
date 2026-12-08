package main

import (
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

func TestExternalMarkdownCannotUseTheWorktreeGrant(t *testing.T) {
	path := "/external/README.md"
	tab := &c.FileTab{WorktreeID: "worktree", RelativePath: "README.md", ExternalPath: &path}
	d := &desktop{}
	// Neither operation can reach Worktree state or its Runtime client.
	d.fileMarkdownLink(tab, &fileMarkdownState{}, "./notes.md")
	if image, err := d.fileMarkdownImage(tab, "./logo.png"); err == nil || image != nil {
		t.Fatal("external Markdown used Worktree authority to load a relative image")
	}
}

func TestTerminalBulkIncludesTargetStillInCloseInspection(t *testing.T) {
	target := c.TerminalTarget{WorktreeID: "worktree", TabID: "terminal", Title: "Shell"}
	key := worktreeTabTarget{target.WorktreeID, target.TabID}
	d := &desktop{
		worktreeInFlight: map[string]bool{target.WorktreeID: true},
		closingTerminals: map[worktreeTabTarget]bool{key: true},
		terminalClose:    terminalCloseState{queue: []terminalCloseRequest{{worktreeID: target.WorktreeID, tabID: target.TabID}}},
	}
	d.terminateTerminalInventory([]c.TerminalTarget{target})
	if len(d.worktreeWrites) != 1 || d.worktreeWrites[0].worktreeID != target.WorktreeID ||
		!d.closingTerminals[key] || !d.terminatingTerminals[key] || len(d.terminalClose.queue) != 0 {
		t.Fatal("confirmed bulk termination lost the terminal already undergoing a close check")
	}
}

func TestTerminalBulkReportsUnavailableTargets(t *testing.T) {
	tr := i18n.Translator{Locale: "en"}
	toasts := u.NewToastStore(nil)
	t.Cleanup(toasts.Close)
	d := &desktop{runtimeRecovering: true, toasts: toasts, tr: tr}
	d.terminateTerminalInventory([]c.TerminalTarget{{WorktreeID: "worktree", TabID: "terminal", Title: "Shell"}})
	result := toasts.Snapshot()
	if len(result) != 1 || result[0].Title != tr.ResourcesActionsPartial(0, "Shell") {
		t.Fatal("unavailable terminal was omitted from the termination result")
	}
}
