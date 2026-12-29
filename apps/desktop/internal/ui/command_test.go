package ui

import (
	"testing"

	n "github.com/egoist/mygo/ui"
)

// A list that opens before its items arrive must still start on the initial
// option: Enter would otherwise act on whatever row happens to be first.
func TestCommandKeepsItsInitialOptionWhileItemsLoad(t *testing.T) {
	theme := NewTheme(false, nil)
	var state CommandState
	var items []CommandItem
	query, chosen := "", ""
	window := n.NewTester(func(ctx *n.Context) {
		if id := theme.Command(ctx, &state, &query, items, CommandOptions{Label: "Branches", MaxHeight: 200, Loop: true, Initial: "current"}); id != "" {
			chosen = id
		}
	}, 400, 300)
	press := func(key n.Key) string {
		chosen = ""
		window.Key(0, key)
		window.Frame()
		return chosen
	}
	window.Frame()
	press(n.KeyDown)
	if got := press(n.KeyEnter); got != "" {
		t.Fatalf("Enter chose %q from an empty list", got)
	}
	// A list from before a switch does not name the current option yet.
	items = []CommandItem{{ID: "first", Value: "first", Label: "first"}}
	window.Frame()
	if got := press(n.KeyEnter); got != "" {
		t.Fatalf("Enter chose %q before the initial option arrived", got)
	}
	items = append(items, CommandItem{ID: "current", Value: "current", Label: "current"}, CommandItem{ID: "last", Value: "last", Label: "last"})
	window.Frame()
	if got := press(n.KeyEnter); got != "current" {
		t.Fatalf("Enter chose %q, want the initial option", got)
	}
	press(n.KeyDown)
	if got := press(n.KeyEnter); got != "last" {
		t.Fatalf("Enter chose %q after moving down, want the next option", got)
	}
	query = "fir"
	window.Frame()
	if got := press(n.KeyEnter); got != "first" {
		t.Fatalf("Enter chose %q for a search, want its first result", got)
	}
}

// Enter must open the marked first result: a pointer that rests where the
// results appear, on opening or after another category, has chosen nothing.
func TestCommandIgnoresARestingPointer(t *testing.T) {
	theme := NewTheme(false, nil)
	var state CommandState
	query, category, chosen := "", "chats", ""
	open := false
	window := n.NewTester(func(ctx *n.Context) {
		if !open {
			return
		}
		items := []CommandItem{}
		for _, name := range []string{"first", "second", "third"} {
			items = append(items, CommandItem{ID: category + ":" + name, Label: name})
		}
		if id := theme.Command(ctx, &state, &query, items, CommandOptions{Label: "Search", MaxHeight: 200, NoFilter: true, PreferFirstResult: true, ListKey: category}); id != "" {
			chosen = id
		}
	}, 400, 300)
	enter := func(want string) {
		t.Helper()
		for range 4 {
			window.Frame()
		}
		chosen = ""
		window.Key(0, n.KeyEnter)
		window.Frame()
		if chosen != want {
			t.Fatalf("Enter chose %q, want %q", chosen, want)
		}
	}
	window.Frame()
	window.Move(200, 120)
	window.Frame()
	open = true
	enter("chats:first")
	category = "projects"
	enter("projects:first")
	window.Move(203, 122)
	enter("projects:second")
	category = "chats"
	enter("chats:first")
}
