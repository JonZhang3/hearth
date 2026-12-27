package plugincatalog

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"slices"
)

// signaturePurpose keeps a signature from being valid for anything else that is
// ever signed with the same key.
const signaturePurpose = "hearth-plugin-catalog-v1\n"

// ErrSignature tells that a catalog was not signed with a trusted key.
var ErrSignature = errors.New("the plugin catalog has no valid signature")

// Signed is a catalog as it is stored and sent. A catalog decides where a user's
// sign-ins go, so the app trusts the signature, not the server it came from.
type Signed struct {
	// Catalog is the JSON of a Catalog, kept as the bytes that were signed.
	Catalog   []byte `json:"catalog"`
	Signature []byte `json:"signature"`
}

// Sign encodes and signs a catalog.
func Sign(catalog Catalog, key ed25519.PrivateKey) (Signed, error) {
	if err := catalog.Validate(); err != nil {
		return Signed{}, err
	}
	if catalog.Revision < 1 {
		return Signed{}, errors.New("the plugin catalog has no revision")
	}
	data, err := json.Marshal(catalog)
	if err != nil {
		return Signed{}, err
	}
	return Signed{Catalog: data, Signature: ed25519.Sign(key, signedMessage(data))}, nil
}

// Open returns the catalog if one of the keys signed it. Several keys let the
// app accept the next key before it is used. Fields that this version does not
// know are ignored: MinAppVersion keeps a plugin that needs them from older apps.
func (s Signed) Open(keys ...ed25519.PublicKey) (Catalog, error) {
	message := signedMessage(s.Catalog)
	if !slices.ContainsFunc(keys, func(key ed25519.PublicKey) bool {
		return len(key) == ed25519.PublicKeySize && ed25519.Verify(key, message, s.Signature)
	}) {
		return Catalog{}, ErrSignature
	}
	var catalog Catalog
	if err := json.Unmarshal(s.Catalog, &catalog); err != nil {
		return Catalog{}, err
	}
	if catalog.Revision < 1 {
		return Catalog{}, errors.New("the plugin catalog has no revision")
	}
	return catalog, nil
}

func signedMessage(catalog []byte) []byte {
	return append([]byte(signaturePurpose), catalog...)
}
