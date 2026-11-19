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

// A damaged persisted field must not discard valid neighboring customizations.
func TestAppearanceReadRecoversValidChoices(t *testing.T) {
	got := ReadAppearance([]byte(`{"series":"github","overrides":{"hearth":false,"github":{"light":{"accent":"#AbC","background":7,"foreground":"#123456"},"dark":{"accent":"url(invalid)"}},"unknown":{"light":{"accent":"#fff"}}}}`))
	if got.Series != "github" || got.Overrides["github"][Light]["accent"] != "#aabbcc" || got.Overrides["github"][Light]["foreground"] != "#123456" {
		t.Fatal("valid saved preferences lost during recovery")
	}
	if len(got.Overrides) != 1 || len(got.Overrides["github"]) != 1 || len(got.Overrides["github"][Light]) != 2 {
		t.Fatal("invalid or unknown saved fields survived recovery")
	}
}
