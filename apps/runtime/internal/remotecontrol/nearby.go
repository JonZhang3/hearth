package remotecontrol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A computer finds another one in the same network by asking everybody there.
// Only the one that is meant answers, so that a computer does not announce
// itself, and neither names nor pairing codes go over the network.

// DirectPort is where a computer waits for devices in its own network.
const DirectPort = 7483

// searchPort receives the searches, also if a computer waits at another port.
// Tests use their own.
var searchPort = DirectPort

const (
	// searchPairing finds the computers that show a pairing code.
	searchPairing = "pairing"
	// maxAddresses bounds what is remembered of one computer.
	maxAddresses = 8
)

// searchDelays space the questions, as a network may lose some.
var searchDelays = []time.Duration{0, 250 * time.Millisecond, 750 * time.Millisecond}

// search is the question for a computer, and with Port the answer.
type search struct {
	Hearth int    `json:"hearth"` // The version of this protocol.
	Find   string `json:"find"`
	Port   uint16 `json:"port,omitempty"`
}

// searchName stands for the computer with an address at the relay. It does not
// tell that address.
func searchName(address string) string {
	sum := sha256.Sum256([]byte("hearth-search:" + address))
	return hex.EncodeToString(sum[:16])
}

// sharedAddresses is what Tailscale and some providers use inside their networks.
var sharedAddresses = netip.MustParsePrefix("100.64.0.0/10")

// near tells whether an address belongs to this computer, its network or a VPN,
// and not to the internet.
func near(address netip.Addr) bool {
	address = address.Unmap().WithZone("")
	if address.IsLoopback() || address.IsPrivate() || address.IsLinkLocalUnicast() || sharedAddresses.Contains(address) {
		return true
	}
	if address.Is4() {
		return false
	}
	// IPv6 has public addresses in a home too, where they share a prefix.
	networks, _ := net.InterfaceAddrs()
	return slices.ContainsFunc(networks, func(network net.Addr) bool {
		prefix, err := netip.ParsePrefix(network.String())
		return err == nil && prefix.Bits() >= 64 && prefix.Contains(address)
	})
}

func nearAddress(address net.Addr) bool {
	parsed, err := netip.ParseAddrPort(address.String())
	return err == nil && near(parsed.Addr())
}

// ownAddresses lists where others in the network find port of this computer. The
// one that leads out of the network comes first.
func ownAddresses(port uint16) []string {
	if port == 0 {
		return nil
	}
	var found []netip.Addr
	networks, _ := net.InterfaceAddrs()
	for _, network := range networks {
		if prefix, err := netip.ParsePrefix(network.String()); err == nil && prefix.Addr().Is4() && !prefix.Addr().IsLoopback() && near(prefix.Addr()) {
			found = append(found, prefix.Addr())
		}
	}
	// This sends nothing, but the system chooses the address it would use.
	if route, err := net.Dial("udp4", "192.0.2.1:9"); err == nil {
		own, _ := netip.ParseAddrPort(route.LocalAddr().String())
		_ = route.Close()
		if i := slices.Index(found, own.Addr()); i > 0 {
			found = slices.Insert(slices.Delete(found, i, i+1), 0, own.Addr())
		}
	}
	result := []string{}
	for _, address := range found[:min(len(found), maxAddresses)] {
		result = append(result, netip.AddrPortFrom(address, port).String())
	}
	return result
}

// shownAddress is an address as a person types it.
func shownAddress(address string) string {
	return strings.TrimSuffix(address, ":"+strconv.Itoa(DirectPort))
}

// typedAddress reads an address that a person typed. The port may be left out.
func typedAddress(text string) (string, error) {
	text = strings.TrimSpace(text)
	host, port, err := net.SplitHostPort(text)
	if err != nil {
		host, port = strings.Trim(text, "[]"), strconv.Itoa(DirectPort)
	}
	if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 || host == "" || len(host) > 253 || strings.ContainsAny(host, "/?#@ \t%") {
		return "", errors.New("invalid address")
	}
	return net.JoinHostPort(host, port), nil
}

// answerSearches answers those who look for this computer until ctx ends.
// It hears them at the port searches. matches tells whether one means this
// computer, and port is where it waits for devices.
func answerSearches(ctx context.Context, searches int, port uint16, matches func(find string) bool) {
	config := net.ListenConfig{Control: shareSearchPort}
	socket, err := config.ListenPacket(ctx, "udp4", ":"+strconv.Itoa(searches))
	if err != nil {
		log.Printf("Remote control: others in this network need the address of this computer: %v", err)
		return
	}
	defer context.AfterFunc(ctx, func() { _ = socket.Close() })()
	defer func() { _ = socket.Close() }()
	buffer := make([]byte, 512)
	for ctx.Err() == nil {
		n, from, err := socket.ReadFrom(buffer)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			// Windows reports here that an earlier answer did not arrive.
			select {
			case <-ctx.Done():
			case <-time.After(50 * time.Millisecond):
			}
			continue
		}
		var question search
		if json.Unmarshal(buffer[:n], &question) != nil || question.Hearth != 1 || question.Port != 0 || !nearAddress(from) || !matches(question.Find) {
			continue
		}
		question.Port = port
		raw, _ := json.Marshal(question)
		_, _ = socket.WriteTo(raw, from)
	}
}

// findNearby asks the network for a computer until ctx ends, and sends where
// one answered. It closes the channel then.
func findNearby(ctx context.Context, searches int, find string) <-chan string {
	found := make(chan string)
	go func() {
		defer close(found)
		socket, err := net.ListenPacket("udp4", ":0")
		if err != nil {
			return
		}
		defer context.AfterFunc(ctx, func() { _ = socket.Close() })()
		defer func() { _ = socket.Close() }()
		go func() {
			raw, _ := json.Marshal(search{Hearth: 1, Find: find})
			for _, delay := range searchDelays {
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
				for _, target := range searchTargets() {
					_, _ = socket.WriteTo(raw, &net.UDPAddr{IP: target, Port: searches})
				}
			}
		}()
		seen := map[string]bool{}
		buffer := make([]byte, 512)
		for {
			n, from, err := socket.ReadFrom(buffer)
			if errors.Is(err, net.ErrClosed) {
				return
			}
			var answer search
			if err != nil || json.Unmarshal(buffer[:n], &answer) != nil || answer.Hearth != 1 || answer.Find != find || answer.Port == 0 || !nearAddress(from) {
				continue
			}
			address := net.JoinHostPort(from.(*net.UDPAddr).IP.String(), strconv.Itoa(int(answer.Port)))
			if seen[address] || len(seen) >= 4*maxAddresses {
				continue
			}
			seen[address] = true
			select {
			case found <- address:
			case <-ctx.Done():
				return
			}
		}
	}()
	return found
}

// searchTargets are the addresses that reach everybody in each network of this
// computer, and this computer itself.
func searchTargets() []net.IP {
	targets := []net.IP{net.IPv4bcast, net.IPv4(127, 0, 0, 1)}
	networks, _ := net.InterfaceAddrs()
	for _, network := range networks {
		ip, ok := network.(*net.IPNet)
		if !ok || ip.IP.To4() == nil {
			continue
		}
		address, mask := ip.IP.To4(), net.IP(ip.Mask).To4()
		if mask == nil {
			continue
		}
		everybody := make(net.IP, len(address))
		for i := range everybody {
			everybody[i] = address[i] | ^mask[i]
		}
		targets = append(targets, everybody)
	}
	return targets
}
