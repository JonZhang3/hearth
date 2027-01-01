package nearby

import (
	"net/netip"
	"testing"
)

func TestNear(t *testing.T) {
	for text, want := range map[string]bool{
		"127.0.0.1": true, "192.168.1.8": true, "10.1.2.3": true, "172.16.0.1": true, "169.254.1.1": true, "100.100.1.1": true,
		"::1": true, "fe80::1%eth0": true, "fd00::1": true, "::ffff:192.168.1.8": true,
		"8.8.8.8": false, "172.32.0.1": false, "100.128.0.1": false, "2001:4860:4860::8888": false, "::ffff:8.8.8.8": false, "0.0.0.0": false,
	} {
		if got := Near(netip.MustParseAddr(text)); got != want {
			t.Errorf("Near(%s) = %v", text, got)
		}
	}
}

func TestTypedAddressForms(t *testing.T) {
	for text, want := range map[string]string{
		" 192.168.1.8 ": "192.168.1.8:7483", "192.168.1.8:9000": "192.168.1.8:9000", "studio.local": "studio.local:7483", "fd00::1": "[fd00::1]:7483",
		"": "", "http://192.168.1.8": "", "192.168.1.8/x": "", "a@b": "", "host:0": "", "host:99999": "",
	} {
		if got, err := TypedAddress(text); got != want || (err != nil) != (want == "") {
			t.Errorf("TypedAddress(%q) = %q, %v", text, got, err)
		}
	}
}
