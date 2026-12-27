package plugincatalog

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"testing"
)

// A catalog decides where a user's sign-ins are sent, so one that was changed on
// the way, or signed by someone else, must never be used.
func TestOpenRefusesWhatHearthDidNotSign(t *testing.T) {
	public, private, _ := ed25519.GenerateKey(nil)
	nextPublic, nextPrivate, _ := ed25519.GenerateKey(nil)
	signed, err := Sign(Catalog{Revision: 3}, private)
	if err != nil {
		t.Fatal(err)
	}
	if catalog, err := signed.Open(nextPublic, public); err != nil || catalog.Revision != 3 {
		t.Fatalf("one of two trusted keys signed it: %v, %v", catalog, err)
	}
	if _, err := signed.Open(nextPublic); !errors.Is(err, ErrSignature) {
		t.Fatalf("another key signed it: %v", err)
	}
	if _, err := signed.Open(); !errors.Is(err, ErrSignature) {
		t.Fatalf("no key is trusted: %v", err)
	}
	changed := Signed{Catalog: bytes.Replace(signed.Catalog, []byte("3"), []byte("4"), 1), Signature: signed.Signature}
	if _, err := changed.Open(public); !errors.Is(err, ErrSignature) {
		t.Fatalf("the catalog was changed: %v", err)
	}
	// The same key may sign something else one day.
	bare := Signed{Catalog: signed.Catalog, Signature: ed25519.Sign(nextPrivate, signed.Catalog)}
	if _, err := bare.Open(nextPublic); !errors.Is(err, ErrSignature) {
		t.Fatalf("the signature was made for something else: %v", err)
	}
}
