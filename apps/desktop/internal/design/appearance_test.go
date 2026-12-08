package design

import (
	"reflect"
	"testing"
)

// Resetting one palette must not erase another mode's or family's saved choices.
func TestAppearanceResetPreservesOtherChoices(t *testing.T) {
	original := ReadAppearance([]byte(`{"series":"hearth","overrides":{"hearth":{"light":{"accent":"#abc"},"dark":{"foreground":"#def"}},"github":{"light":{"background":"#123"}}}}`))
	before := ReadAppearance([]byte(`{"series":"hearth","overrides":{"hearth":{"light":{"accent":"#abc"},"dark":{"foreground":"#def"}},"github":{"light":{"background":"#123"}}}}`))
	reset := UpdateAppearanceColor(original, Light, "", "")
	if len(reset.Overrides["hearth"][Light]) != 0 {
		t.Fatal("selected palette was not reset")
	}
	if !reflect.DeepEqual(original, before) {
		t.Fatal("reset mutated the previous preference snapshot")
	}
	if !reflect.DeepEqual(reset.Overrides["hearth"][Dark], original.Overrides["hearth"][Dark]) || !reflect.DeepEqual(reset.Overrides["github"], original.Overrides["github"]) {
		t.Fatal("reset discarded unrelated saved choices")
	}
}
