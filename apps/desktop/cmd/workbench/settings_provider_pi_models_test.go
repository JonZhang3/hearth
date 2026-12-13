package main

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// The editor opens on one Provider. If models.json is read again before the
// save, as after an outside edit, saving or deleting must still act on that
// Provider, not on whichever entry now sits at its old position.
func TestPiModelsSaveListActsOnTheEditedProvider(t *testing.T) {
	// "a" was deleted elsewhere: "b", opened at position 1, is now first.
	current := []c.PiModelsProvider{{ID: "b"}, {ID: "c"}}
	edited := c.PiModelsProvider{ID: "b", Name: "Edited"}
	saved := piModelsSaveList(current, "b", &edited)
	if len(saved) != 2 || saved[0].Name != "Edited" || saved[1].ID != "c" || saved[1].Name != "" {
		t.Fatalf("Saving changed the wrong Provider: %+v", saved)
	}
	if removed := piModelsSaveList(current, "b", nil); !slices.EqualFunc(removed, []c.PiModelsProvider{{ID: "c"}}, func(a, b c.PiModelsProvider) bool { return a.ID == b.ID }) {
		t.Fatalf("Deleting removed the wrong Provider: %+v", removed)
	}
	if current[0].Name != "" {
		t.Fatal("The read document was changed in place")
	}
}

// An entry that only sets a key for a Provider Pi includes can also carry a
// name and api. The form hides those fields, so saving a new key must keep
// them in models.json.
func TestPiModelsBuiltinEntryKeepsHiddenFields(t *testing.T) {
	d := &desktop{tr: i18n.Translator{Locale: "en"}}
	document := &c.PiModelsDocument{Revision: "r", Providers: []c.PiModelsProvider{{ID: "openai", Name: "Work OpenAI", API: "openai-responses", APIKey: "old", Models: []c.PiModelsModel{}, Raw: json.RawMessage(`{"name":"Work OpenAI","api":"openai-responses","apiKey":"old"}`)}}}
	card := &providerSettingsCard{piModels: piModelsSettings{document: document}}
	d.openPiModelsEditor(card, 0)
	e := &card.piModels.editor
	if e.preset != "builtin" {
		t.Fatalf("A key-only entry opened as %q", e.preset)
	}
	e.apiKey.value = "new"
	provider, problems := d.piModelsEditorProvider(e)
	if len(problems) > 0 {
		t.Fatalf("Saving a new key was refused: %v", problems)
	}
	if provider.Name != "Work OpenAI" || provider.API != "openai-responses" || provider.APIKey != "new" {
		t.Fatalf("The saved entry lost its fields: %+v", provider)
	}
}
