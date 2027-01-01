// Package nearby is how a device finds and reaches a computer in its own network,
// without a relay. The device asks around, and only the computer that is meant
// answers, so that a computer does not announce itself, and neither names nor
// pairing codes go over the network. The computer then offers the same paths as a
// relay does, see shared/relaylink, for itself alone.
package nearby

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/JonZhang3/hearth/shared/relaylink"
	"github.com/coder/websocket"
)

// Port is where a computer waits for devices, and where it hears searches.
const Port = 7483

// Pairing finds the computers that show a pairing code.
const Pairing = "pairing"

const (
	// connectLimit bounds reaching an address, and dialLimit the whole opening.
	connectLimit = 3 * time.Second
	dialLimit    = 20 * time.Second
	// maxAnswers bounds how many computers one search returns.
	maxAnswers = 32
)

// searchDelays space the questions, as a network may lose some.
var searchDelays = []time.Duration{0, 250 * time.Millisecond, 750 * time.Millisecond}

// Search is the question for a computer, and with Port the answer.
type Search struct {
	Hearth int    `json:"hearth"` // The version of this protocol.
	Find   string `json:"find"`
	Port   uint16 `json:"port,omitempty"`
}

// Name stands for the computer with an address at the relay. It does not tell
// that address.
func Name(address string) string {
	sum := sha256.Sum256([]byte("hearth-search:" + address))
	return hex.EncodeToString(sum[:16])
}

// sharedAddresses is what Tailscale and some providers use inside their networks.
var sharedAddresses = netip.MustParsePrefix("100.64.0.0/10")

// Near tells whether an address belongs to this device, its network or a VPN,
// and not to the internet.
func Near(address netip.Addr) bool {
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

// NearAddress is Near for the address of a connection.
func NearAddress(address net.Addr) bool {
	parsed, err := netip.ParseAddrPort(address.String())
	return err == nil && Near(parsed.Addr())
}

// TypedAddress reads an address that a person typed. The port may be left out.
func TypedAddress(text string) (string, error) {
	text = strings.TrimSpace(text)
	host, port, err := net.SplitHostPort(text)
	if err != nil {
		host, port = strings.Trim(text, "[]"), strconv.Itoa(Port)
	}
	if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 || host == "" || len(host) > 253 || strings.ContainsAny(host, "/?#@ \t%") {
		return "", errors.New("invalid address")
	}
	return net.JoinHostPort(host, port), nil
}

// Find asks targets for a computer until ctx ends, and sends where one answered.
// It closes the channel then. port is where they hear searches, usually Port, and
// find is Pairing or a Name. targets is called before each of the questions, as a
// network may lose some.
func Find(ctx context.Context, port int, find string, targets func() []net.IP) <-chan string {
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
			raw, _ := json.Marshal(Search{Hearth: 1, Find: find})
			for _, delay := range searchDelays {
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
				for _, target := range targets() {
					_, _ = socket.WriteTo(raw, &net.UDPAddr{IP: target, Port: port})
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
			var answer Search
			if err != nil || json.Unmarshal(buffer[:n], &answer) != nil || answer.Hearth != 1 || answer.Find != find || answer.Port == 0 || !NearAddress(from) {
				continue
			}
			address := net.JoinHostPort(from.(*net.UDPAddr).IP.String(), strconv.Itoa(int(answer.Port)))
			if seen[address] || len(seen) >= maxAnswers {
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

// Client connects to computers of this network, and never through a proxy.
var Client = &http.Client{
	Transport: &http.Transport{DisableKeepAlives: true, DialContext: (&net.Dialer{
		Timeout: connectLimit,
		Control: func(_, address string, _ syscall.RawConn) error {
			if parsed, err := netip.ParseAddrPort(address); err != nil || !Near(parsed.Addr()) {
				return errors.New("the address is not in this network")
			}
			return nil
		},
	}).DialContext},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Dial opens a WebSocket at path of the computer at address.
func Dial(ctx context.Context, address, path string) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialLimit)
	defer cancel()
	link, response, err := websocket.Dial(ctx, "http://"+address+path, &websocket.DialOptions{HTTPClient: Client, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		if response != nil && response.StatusCode == http.StatusNotFound {
			return nil, relaylink.ErrOffline
		}
		return nil, err
	}
	link.SetReadLimit(relaylink.MaxMessage)
	return link, nil
}
