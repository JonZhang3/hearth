//go:build linux

package platform

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	portalName = "org.freedesktop.portal.Desktop"
	// portalResponse carries the outcome of a portal request.
	portalResponse = "org.freedesktop.portal.Request.Response"
	// sleepRequestTimeout bounds each way of asking the desktop.
	sleepRequestTimeout = 5 * time.Second
)

// SleepAssertion keeps the desktop awake through the desktop portal, or the
// screen saver service where the portal cannot.
type SleepAssertion struct {
	mu         sync.Mutex
	connection *dbus.Conn
	path       dbus.ObjectPath
	cookie     uint32
	legacy     bool
}

// NewSleepAssertion acquires nothing until an Agent actually needs the device.
func NewSleepAssertion() *SleepAssertion { return &SleepAssertion{} }

// Start asks the portal first, and the screen saver service once the portal
// has refused. It returns nil only for a request the desktop granted.
func (s *SleepAssertion) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.connection != nil && s.connection.Connected() {
		return nil
	}
	connection, err := dbus.ConnectSessionBus()
	if err != nil {
		return err
	}
	path, portalErr := inhibitThroughPortal(connection)
	if portalErr == nil {
		s.connection = connection
		s.path = path
		s.legacy = false
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), sleepRequestTimeout)
	defer cancel()
	var cookie uint32
	err = connection.Object("org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver").CallWithContext(ctx, "org.freedesktop.ScreenSaver.Inhibit", 0, "Hearth", "Agent tasks are running").Store(&cookie)
	if err != nil {
		_ = connection.Close()
		return errors.Join(portalErr, err)
	}
	s.connection = connection
	s.cookie = cookie
	s.legacy = true
	return nil
}

// inhibitThroughPortal returns the request that holds the desktop awake. The
// portal answers the call before its backend has decided, and tells the outcome
// in a signal: a desktop whose backend cannot inhibit refuses only there.
func inhibitThroughPortal(connection *dbus.Conn) (dbus.ObjectPath, error) {
	ctx, cancel := context.WithTimeout(context.Background(), sleepRequestTimeout)
	defer cancel()
	// Listen before asking, as the outcome can follow the reply at once.
	signals := make(chan *dbus.Signal, 8)
	connection.Signal(signals)
	defer connection.RemoveSignal(signals)
	match := []dbus.MatchOption{dbus.WithMatchInterface("org.freedesktop.portal.Request"), dbus.WithMatchMember("Response")}
	if err := connection.AddMatchSignalContext(ctx, match...); err != nil {
		return "", err
	}
	defer func() { _ = connection.RemoveMatchSignal(match...) }()
	const suspend = uint32(4) // the portal's flag for system sleep
	var path dbus.ObjectPath
	err := connection.Object(portalName, "/org/freedesktop/portal/desktop").CallWithContext(ctx, "org.freedesktop.portal.Inhibit.Inhibit", 0, "", suspend, map[string]dbus.Variant{"reason": dbus.MakeVariant("Hearth Agent tasks are running")}).Store(&path)
	if err != nil {
		return "", err
	}
	if !path.IsValid() || path == "/" {
		return "", errors.New("the desktop portal returned no request")
	}
	for {
		select {
		case signal, ok := <-signals:
			if !ok {
				return "", errors.New("the session bus closed")
			}
			if signal.Name != portalResponse || signal.Path != path || len(signal.Body) == 0 {
				continue
			}
			if code, ok := signal.Body[0].(uint32); !ok || code != 0 {
				return "", fmt.Errorf("the desktop portal refused to prevent sleep: %v", signal.Body[0])
			}
			return path, nil
		case <-ctx.Done():
			// An outcome that never came is not a grant. Withdraw the request,
			// so that it cannot outlive the fallback.
			connection.Object(portalName, path).Go("org.freedesktop.portal.Request.Close", dbus.FlagNoReplyExpected, nil)
			return "", errors.New("the desktop portal did not answer in time")
		}
	}
}
func (s *SleepAssertion) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connection != nil && s.connection.Connected()
}
func (s *SleepAssertion) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.connection == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), sleepRequestTimeout)
	defer cancel()
	var err error
	if s.legacy {
		err = s.connection.Object("org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver").CallWithContext(ctx, "org.freedesktop.ScreenSaver.UnInhibit", 0, s.cookie).Err
	} else {
		err = s.connection.Object(portalName, s.path).CallWithContext(ctx, "org.freedesktop.portal.Request.Close", 0).Err
	}
	closeErr := s.connection.Close()
	s.connection = nil
	s.path = ""
	s.cookie = 0
	return errors.Join(err, closeErr)
}
