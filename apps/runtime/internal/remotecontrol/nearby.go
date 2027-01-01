package remotecontrol

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/shared/nearby"
)

// searchPort receives the searches, also if a computer waits at another port.
// Tests use their own.
var searchPort = nearby.Port

// maxAddresses bounds what is remembered of one computer.
const maxAddresses = 8

// ownAddresses lists where others in the network find port of this computer. The
// one that leads out of the network comes first.
func ownAddresses(port uint16) []string {
	if port == 0 {
		return nil
	}
	var found []netip.Addr
	networks, _ := net.InterfaceAddrs()
	for _, network := range networks {
		if prefix, err := netip.ParsePrefix(network.String()); err == nil && prefix.Addr().Is4() && !prefix.Addr().IsLoopback() && nearby.Near(prefix.Addr()) {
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
	return strings.TrimSuffix(address, ":"+strconv.Itoa(nearby.Port))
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
		var question nearby.Search
		if json.Unmarshal(buffer[:n], &question) != nil || question.Hearth != 1 || question.Port != 0 || !nearby.NearAddress(from) || !matches(question.Find) {
			continue
		}
		question.Port = port
		raw, _ := json.Marshal(question)
		_, _ = socket.WriteTo(raw, from)
	}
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
