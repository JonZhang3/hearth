package devicelink

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/netip"
	"strings"
)

// Invitation is what a computer shows as a QR code for a phone to scan. It takes
// the place of a typed code: NewSecret is given to Pair and Room instead. Nobody
// can guess the secret, and the phone compares the key of the computer with
// Fingerprint, so that no person has to compare numbers. Whoever sees the QR code
// can use it, though: the user still has to allow the device.
type Invitation struct {
	// Secret is what NewSecret made. It works once.
	Secret string
	// Fingerprint is that of the key of the computer.
	Fingerprint string
	// Addresses are where the computer is in its own network, with the port. Only
	// IPv4 ones get into the QR code, and no more than maxInvitationAddresses.
	Addresses []string
	// Relay is empty for a computer that has none.
	Relay string
}

const (
	// invitationPrefix tells the QR codes of Hearth from others. All letters of an
	// invitation are among the 45 that take the least space in a QR code.
	invitationPrefix = "HEARTH:"
	// invitationVersion is the first byte. A change that older phones misread needs
	// another one.
	invitationVersion = 1
	// secretSize and fingerprintSize are in bytes, and rule out guessing.
	secretSize, fingerprintSize = 16, 16
	// maxInvitationAddresses keeps the QR code coarse enough to be read easily.
	maxInvitationAddresses = 3
	// addressSize is an IPv4 address with its port.
	addressSize = 6
	// maxInvitation bounds the text of a QR code that is worth reading.
	maxInvitation = 1024
)

// ErrNotInvitation means that a QR code is not one of Hearth, and
// ErrNewerInvitation that only a newer Hearth can read it.
var (
	ErrNotInvitation   = errors.New("this is not a pairing code of Hearth")
	ErrNewerInvitation = errors.New("the pairing code is of a newer Hearth")
)

// NewSecret makes what an Invitation has in the place of a typed code.
func NewSecret() string {
	random := make([]byte, secretSize)
	_, _ = rand.Read(random) // It never fails.
	return hex.EncodeToString(random)
}

// Fingerprint stands for a key where the whole one takes too much space.
func (k PublicKey) Fingerprint() string {
	sum := sha256.Sum256(append([]byte("hearth-fingerprint:"), k[:]...))
	return hex.EncodeToString(sum[:fingerprintSize])
}

// Text is what the QR code holds.
func (i Invitation) Text() (string, error) {
	secret, err := hex.DecodeString(i.Secret)
	if err != nil || len(secret) != secretSize {
		return "", errors.New("invalid secret")
	}
	fingerprint, err := hex.DecodeString(i.Fingerprint)
	if err != nil || len(fingerprint) != fingerprintSize {
		return "", errors.New("invalid fingerprint")
	}
	var addresses []byte
	for _, text := range i.Addresses {
		address, err := netip.ParseAddrPort(text)
		if err != nil || !address.Addr().Is4() || len(addresses) == maxInvitationAddresses*addressSize {
			continue
		}
		raw, _ := address.MarshalBinary() // It cannot fail. The port comes last, low byte first.
		addresses = append(addresses, raw...)
	}
	raw := append([]byte{invitationVersion}, secret...)
	raw = append(raw, fingerprint...)
	raw = append(raw, byte(len(addresses)/addressSize))
	raw = append(raw, addresses...)
	raw = append(raw, i.Relay...)
	return invitationPrefix + base45(raw), nil
}

// ParseInvitation reads the text of a scanned QR code. Anybody can make one, so
// check what it leads to.
func ParseInvitation(text string) (Invitation, error) {
	encoded, found := strings.CutPrefix(text, invitationPrefix)
	if !found || len(text) > maxInvitation {
		return Invitation{}, ErrNotInvitation
	}
	raw, err := parseBase45(encoded)
	if err != nil || len(raw) == 0 || raw[0] == 0 {
		return Invitation{}, ErrNotInvitation
	}
	if raw[0] > invitationVersion {
		return Invitation{}, ErrNewerInvitation
	}
	const head = 1 + secretSize + fingerprintSize + 1
	if len(raw) < head || len(raw) < head+int(raw[head-1])*addressSize {
		return Invitation{}, ErrNotInvitation
	}
	result := Invitation{Secret: hex.EncodeToString(raw[1 : 1+secretSize]), Fingerprint: hex.EncodeToString(raw[1+secretSize : head-1])}
	rest := raw[head:]
	for range raw[head-1] {
		var address netip.AddrPort
		if err := address.UnmarshalBinary(rest[:addressSize]); err != nil {
			return Invitation{}, ErrNotInvitation
		}
		result.Addresses = append(result.Addresses, address.String())
		rest = rest[addressSize:]
	}
	result.Relay = string(rest)
	return result, nil
}

// base45Letters are those of RFC 9285.
const base45Letters = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ $%*+-./:"

// base45 writes two bytes as three letters, and a last single one as two.
func base45(raw []byte) string {
	var text strings.Builder
	for len(raw) > 0 {
		value, letters := int(raw[0]), 2
		if len(raw) > 1 {
			value, letters = value<<8|int(raw[1]), 3
		}
		raw = raw[letters-1:]
		for range letters {
			text.WriteByte(base45Letters[value%45])
			value /= 45
		}
	}
	return text.String()
}

func parseBase45(text string) ([]byte, error) {
	var raw []byte
	for len(text) > 0 {
		group := text[:min(3, len(text))]
		text = text[len(group):]
		value := 0
		for i := len(group) - 1; i >= 0; i-- {
			digit := strings.IndexByte(base45Letters, group[i])
			if digit < 0 {
				return nil, errors.New("invalid letter")
			}
			value = value*45 + digit
		}
		switch {
		case len(group) == 3 && value <= 0xffff:
			raw = append(raw, byte(value>>8), byte(value))
		case len(group) == 2 && value <= 0xff:
			raw = append(raw, byte(value))
		default:
			return nil, errors.New("invalid length")
		}
	}
	return raw, nil
}
