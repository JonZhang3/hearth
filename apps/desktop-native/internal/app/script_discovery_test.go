package app

import (
	c "github.com/JonZhang3/hearth/internal/contracts"
	"testing"
)

// A late scan must never replace another Workspace's choices or save stale command edits.
func TestScriptDiscoveryWorkspaceOwnership(t *testing.T) {
	s := &ScriptDiscovery{}
	a := s.Begin("workspace-a")
	b := s.Begin("workspace-b")
	candidate := c.ScriptDiscoveryCandidate{ID: "one", Name: "test", Command: "go test ./...", WorkingDirectory: ".", Ecosystem: "go"}
	if s.Complete(a, &c.ScriptDiscoverResult{Candidates: []c.ScriptDiscoveryCandidate{candidate}}, nil) {
		t.Fatal("old Workspace scan accepted")
	}
	if !s.Complete(b, &c.ScriptDiscoverResult{Candidates: []c.ScriptDiscoveryCandidate{candidate}}, nil) {
		t.Fatal("current scan rejected")
	}
	s.Drafts["one"].Candidate.Command = "go test -race ./..."
	s.Select("one", true)
	refresh := s.Begin("workspace-b")
	s.Complete(refresh, &c.ScriptDiscoverResult{Candidates: []c.ScriptDiscoveryCandidate{candidate}}, nil)
	chosen := s.Chosen("project-b")
	if len(chosen) != 1 || chosen[0].Command != "go test -race ./..." {
		t.Fatalf("unchanged refresh lost reviewed edit: %#v", chosen)
	}
	candidate.Command = "go test ./new-path/..."
	refresh = s.Begin("workspace-b")
	s.Complete(refresh, &c.ScriptDiscoverResult{Candidates: []c.ScriptDiscoveryCandidate{candidate}}, nil)
	if len(s.Chosen("project-b")) != 0 {
		t.Fatal("changed source command remained selected")
	}
	s.Select("one", true)
	s.Begin("workspace-c")
	if len(s.Chosen("project-c")) != 0 {
		t.Fatal("selection crossed Workspace ownership")
	}
}

// Persisted command order must follow explicit selection, and parameterized suggestions need review.
func TestScriptDiscoverySelectionIntent(t *testing.T) {
	s := &ScriptDiscovery{}
	gen := s.Begin("workspace")
	s.Complete(gen, &c.ScriptDiscoverResult{Candidates: []c.ScriptDiscoveryCandidate{
		{ID: "one", Name: "one", Command: "go test ./...", WorkingDirectory: "."},
		{ID: "two", Name: "two", Command: "go build ./...", WorkingDirectory: "."},
		{ID: "three", Name: "three", Command: "run <device>", WorkingDirectory: ".", NeedsInput: true},
	}}, nil)
	s.Select("two", true)
	s.Select("one", true)
	s.Select("three", true)
	got := s.Chosen("project")
	if len(got) != 2 || got[0].Name != "two" || got[1].Name != "one" {
		t.Fatalf("selection intent changed: %#v", got)
	}
	s.Select("two", false)
	s.Select("two", true)
	got = s.Chosen("project")
	if len(got) != 2 || got[0].Name != "one" || got[1].Name != "two" {
		t.Fatalf("reselection order changed: %#v", got)
	}
	s.Drafts["three"].Candidate.Command = "run simulator"
	if len(s.Chosen("project")) != 2 {
		t.Fatal("unreviewed suggestion became eligible")
	}
	s.Drafts["three"].Reviewed = true
	if len(s.Chosen("project")) != 3 {
		t.Fatal("explicitly reviewed command not eligible")
	}
	s.Saved = []c.ScriptDefinition{{Name: "already saved", Command: "go build ./...", WorkingDirectory: "."}}
	if len(s.Chosen("project")) != 2 {
		t.Fatal("saved command still eligible for duplicate discovery insertion")
	}
}
