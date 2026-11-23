package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Global search must never present or open files from a superseded query,
// must report a failed search instead of an empty result, and must not search
// without an available owning Workspace.
func TestQuickOpenFileSearchKeepsOnlyTheCurrentQuery(t *testing.T) {
	d := &desktop{}
	s := &d.quickOpen
	s.open = true
	calls := make(chan string, 4)
	deliveries := make(chan func(), 4)
	failing := false
	s.search = func(_ context.Context, workspace, query string) (c.FileSearchResult, error) {
		calls <- workspace + "/" + query
		if failing {
			return c.FileSearchResult{}, errors.New("search failed")
		}
		return c.FileSearchResult{Matches: []string{query + ".go"}, Incomplete: query == "ab"}, nil
	}
	s.deliver = func(f func()) { deliveries <- f }
	next := func() func() {
		select {
		case f := <-deliveries:
			return f
		case <-time.After(2 * time.Second):
			t.Fatal("search response was not delivered")
			return nil
		}
	}

	d.requestQuickOpenFiles("ws", "a")
	stale := next()
	d.requestQuickOpenFiles("ws", "ab")
	stale()
	if len(s.files.Matches) != 0 || !s.loading {
		t.Fatalf("superseded response was applied: %+v loading=%v", s.files, s.loading)
	}
	next()()
	if s.loading || s.failed || len(s.files.Matches) != 1 || s.files.Matches[0] != "ab.go" || !s.files.Incomplete {
		t.Fatalf("current response not applied: %+v", s)
	}

	failing = true
	d.requestQuickOpenFiles("ws", "abc")
	next()()
	if !s.failed || s.loading || len(s.files.Matches) != 0 {
		t.Fatalf("failed search was not reported: %+v", s)
	}

	failing = false
	d.requestQuickOpenFiles("ws", "late")
	late := next()
	s.open = false
	late()
	if len(s.files.Matches) != 0 {
		t.Fatal("response for a closed panel was applied")
	}
	s.open = true

	for len(calls) > 0 {
		<-calls
	}
	d.requestQuickOpenFiles("", "readme")
	if s.loading || s.failed {
		t.Fatal("searched without an available Workspace")
	}
	d.requestQuickOpenFiles("ws", strings.Repeat("x", 257))
	if !s.failed || s.loading {
		t.Fatal("overlong query was sent instead of failing")
	}
	select {
	case call := <-calls:
		t.Fatalf("unexpected search %q", call)
	case <-time.After(200 * time.Millisecond):
	}
}
