package plugincatalog

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"slices"
)

// SignatureHeader carries the signature of a plugin's details, in standard
// base64. The answer's body is the bytes that were signed.
const SignatureHeader = "Hearth-Signature"

// signaturePurpose keeps a signature from being valid for anything else that is
// ever signed with the same key.
const signaturePurpose = "hearth-plugin-v1\n"

// ErrSignature tells that a plugin was not signed with a trusted key.
var ErrSignature = errors.New("the plugin has no valid signature")

// Sign encodes a plugin and signs it. A plugin decides where a user's sign-ins
// go, so the app trusts the signature, not the server it came from.
func Sign(plugin Plugin, key ed25519.PrivateKey) (data, signature []byte, err error) {
	if err := plugin.validate(); err != nil {
		return nil, nil, err
	}
	if plugin.Revision < 1 {
		return nil, nil, errors.New("the plugin has no revision")
	}
	if data, err = json.Marshal(plugin); err != nil {
		return nil, nil, err
	}
	return data, ed25519.Sign(key, signedMessage(data)), nil
}

// Open returns the plugin with this ID if one of the keys signed it. Several keys
// let the app accept the next key before it is used. Fields that this version
// does not know are ignored: MinAppVersion keeps a plugin that needs them from
// older apps.
func Open(id string, data, signature []byte, keys ...ed25519.PublicKey) (Plugin, error) {
	message := signedMessage(data)
	if !slices.ContainsFunc(keys, func(key ed25519.PublicKey) bool {
		return len(key) == ed25519.PublicKeySize && ed25519.Verify(key, message, signature)
	}) {
		return Plugin{}, ErrSignature
	}
	var plugin Plugin
	if err := json.Unmarshal(data, &plugin); err != nil {
		return Plugin{}, err
	}
	// A server could otherwise pass off one plugin as another.
	if plugin.ID != id || plugin.Revision < 1 {
		return Plugin{}, errors.New("the answer is not the plugin that was asked for")
	}
	return plugin, nil
}

func signedMessage(data []byte) []byte {
	return append([]byte(signaturePurpose), data...)
}
