package remotecontrol

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/JonZhang3/hearth/shared/devicelink"
)

// saved is the file with the identity of this computer and the devices that may
// control it. Like an SSH key it is readable by its user alone.
type saved struct {
	// PrivateKey proves this computer to others, and them that it is the one
	// they were paired with.
	PrivateKey string `json:"privateKey"`
	// RelayToken keeps the address at the relay for this computer.
	RelayToken string        `json:"relayToken"`
	Enabled    bool          `json:"enabled"`
	Name       string        `json:"name"`
	Devices    []savedDevice `json:"devices"`
	// Computers holds when this computer was last connected to those it controls,
	// by their keys.
	Computers map[string]string `json:"computers,omitempty"`
	// Addresses holds where those computers were in the network, by their keys.
	Addresses map[string][]string `json:"addresses,omitempty"`
}

type savedDevice struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	Kind       string `json:"kind,omitempty"` // See devicelink.Greeting.
	PairedAt   string `json:"pairedAt"`
	LastSeenAt string `json:"lastSeenAt,omitempty"`
}

// load reads the file, or makes a new identity if there is none. A damaged file
// is an error: with a new identity all paired devices would lose this computer.
func load(path, name string) (saved, *devicelink.Identity, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		identity, err := devicelink.NewIdentity()
		if err != nil {
			return saved{}, nil, err
		}
		token := make([]byte, 32)
		_, _ = rand.Read(token) // It never fails.
		// Nothing is written before remote control is used.
		return saved{PrivateKey: identity.Private(), RelayToken: hex.EncodeToString(token), Name: name}, identity, nil
	}
	if err != nil {
		return saved{}, nil, err
	}
	var value saved
	if err := json.Unmarshal(raw, &value); err != nil {
		return saved{}, nil, err
	}
	identity, err := devicelink.ParseIdentity(value.PrivateKey)
	return value, identity, err
}

// store replaces the file as a whole, so a crash cannot damage it.
func store(path string, value saved) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+"-*") // Its mode is 0600.
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	_, err = file.Write(append(raw, '\n'))
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
