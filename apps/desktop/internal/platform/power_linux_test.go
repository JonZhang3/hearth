//go:build linux

package platform

import (
	"bufio"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const testPortalRequest = dbus.ObjectPath("/org/freedesktop/portal/desktop/request/hearth/test")

// testPortal grants every call, as the real one does, and tells the outcome in
// a signal afterwards.
type testPortal struct {
	connection *dbus.Conn
	outcome    uint32
	closed     chan struct{}
}

func (p *testPortal) Inhibit(string, uint32, map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	time.AfterFunc(50*time.Millisecond, func() {
		_ = p.connection.Emit(testPortalRequest, portalResponse, p.outcome, map[string]dbus.Variant{})
	})
	return testPortalRequest, nil
}

func (p *testPortal) Close() *dbus.Error {
	close(p.closed)
	return nil
}

// testScreenSaver counts the requests it holds.
type testScreenSaver struct{ held chan int }

func (s *testScreenSaver) Inhibit(string, string) (uint32, *dbus.Error) {
	s.held <- 1
	return 7, nil
}

func (s *testScreenSaver) UnInhibit(uint32) *dbus.Error {
	s.held <- -1
	return nil
}

// startTestBus gives the test a session bus of its own and a connection to it.
func startTestBus(t *testing.T) *dbus.Conn {
	t.Helper()
	daemon := exec.Command("dbus-daemon", "--session", "--nofork", "--print-address=1")
	output, err := daemon.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = daemon.Start(); err != nil {
		t.Skip("dbus-daemon unavailable: ", err)
	}
	t.Cleanup(func() { _ = daemon.Process.Kill(); _ = daemon.Wait() })
	address, err := bufio.NewReader(output).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))
	connection, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	return connection
}

func ownTestName(t *testing.T, connection *dbus.Conn, name string) {
	t.Helper()
	if reply, err := connection.RequestName(name, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("own %s: %v %v", name, reply, err)
	}
}

func TestSleepAssertionFollowsThePortalsOutcome(t *testing.T) {
	for _, test := range []struct {
		name        string
		outcome     uint32
		screenSaver bool
		active      bool
	}{
		{"granted", 0, true, true},
		{"refused, held by the screen saver service", 2, true, true},
		{"refused, nothing else to ask", 2, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			connection := startTestBus(t)
			portal := &testPortal{connection: connection, outcome: test.outcome, closed: make(chan struct{})}
			_ = connection.Export(portal, "/org/freedesktop/portal/desktop", "org.freedesktop.portal.Inhibit")
			_ = connection.Export(portal, testPortalRequest, "org.freedesktop.portal.Request")
			ownTestName(t, connection, portalName)
			saver := &testScreenSaver{held: make(chan int, 4)}
			if test.screenSaver {
				_ = connection.Export(saver, "/org/freedesktop/ScreenSaver", "org.freedesktop.ScreenSaver")
				ownTestName(t, connection, "org.freedesktop.ScreenSaver")
			}

			assertion := NewSleepAssertion()
			err := assertion.Start()
			if (err == nil) != test.active || assertion.Active() != test.active {
				t.Fatalf("active %v, error %v", assertion.Active(), err)
			}
			if err = assertion.Stop(); err != nil || assertion.Active() {
				t.Fatalf("still active %v, error %v", assertion.Active(), err)
			}
			// Exactly the service that granted the request releases it.
			calls := len(saver.held)
			if fallback := test.outcome != 0 && test.screenSaver; fallback != (calls == 2) || !fallback && calls != 0 {
				t.Fatalf("%d calls to the screen saver service", calls)
			}
			if test.outcome == 0 {
				select {
				case <-portal.closed:
				default:
					t.Fatal("the portal's request was not closed")
				}
			}
		})
	}
}
