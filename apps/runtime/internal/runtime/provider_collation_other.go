//go:build !darwin

package runtime

import (
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// Linux and Windows hosts, including SSH Relays, have no guaranteed system ICU.
// CLDR collation from x/text orders Provider labels the same way for the
// languages Hearth ships, and canonically equivalent labels still compare equal.
func newProviderCollation(locale string) (func(string, string) int, func(), error) {
	tag, err := language.Parse(locale)
	if err != nil {
		tag = language.Und
	}
	collator := collate.New(tag)
	return collator.CompareString, func() {}, nil
}
