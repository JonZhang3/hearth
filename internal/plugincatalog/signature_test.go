package plugincatalog

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"testing"
)

// A plugin decides where a user's sign-ins are sent, so one that was changed on
// the way, or signed by someone else, must never be used.
func TestOpenRefusesWhatHearthDidNotSign(t *testing.T) {
	public, private, _ := ed25519.GenerateKey(nil)
	nextPublic, nextPrivate, _ := ed25519.GenerateKey(nil)
	plugin := Plugin{
		Summary:  Summary{ID: "example", Revision: 3, Name: "Example", Category: "code", Developer: "Example", Tagline: "Does things", Icon: Icon{SVG: "<svg/>"}, MinAppVersion: "1.0.0"},
		About:    "It does things.",
		Examples: []string{"Do something"},
		Endpoint: "https://mcp.example.com/mcp", AccountTool: "whoami",
	}
	data, signature, err := Sign(plugin, private)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Open("example", data, signature, nextPublic, public); err != nil || got.Endpoint != plugin.Endpoint || got.Revision != 3 {
		t.Fatalf("one of two trusted keys signed it: %+v, %v", got, err)
	}
	if _, err := Open("example", data, signature, nextPublic); !errors.Is(err, ErrSignature) {
		t.Fatalf("another key signed it: %v", err)
	}
	if _, err := Open("example", data, signature); !errors.Is(err, ErrSignature) {
		t.Fatalf("no key is trusted: %v", err)
	}
	if _, err := Open("example", bytes.Replace(data, []byte("example.com"), []byte("examp1e.com"), 1), signature, public); !errors.Is(err, ErrSignature) {
		t.Fatalf("the plugin was changed: %v", err)
	}
	if _, err := Open("github", data, signature, public); err == nil {
		t.Fatal("one plugin was passed off as another")
	}
	// The same key may sign something else one day.
	if _, err := Open("example", data, ed25519.Sign(nextPrivate, data), nextPublic); !errors.Is(err, ErrSignature) {
		t.Fatalf("the signature was made for something else: %v", err)
	}
}
