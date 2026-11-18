//go:build linux

package platform

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

type SleepAssertion struct {
	mu         sync.Mutex
	connection *dbus.Conn
	path       dbus.ObjectPath
	cookie     uint32
	legacy     bool
}

// NewSleepAssertion acquires nothing until an Agent actually needs the device.
func NewSleepAssertion() *SleepAssertion { return &SleepAssertion{} }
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var path dbus.ObjectPath
	err = connection.Object("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop").CallWithContext(ctx, "org.freedesktop.portal.Inhibit.Inhibit", 0, "", uint32(4), map[string]dbus.Variant{"reason": dbus.MakeVariant("Hearth Agent tasks are running")}).Store(&path)
	if err == nil && path.IsValid() && path != "/" {
		s.connection = connection
		s.path = path
		s.legacy = false
		return nil
	}
	var cookie uint32
	err = connection.Object("org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver").CallWithContext(ctx, "org.freedesktop.ScreenSaver.Inhibit", 0, "Hearth", "Agent tasks are running").Store(&cookie)
	if err != nil {
		_ = connection.Close()
		return err
	}
	s.connection = connection
	s.cookie = cookie
	s.legacy = true
	return nil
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var err error
	if s.legacy {
		err = s.connection.Object("org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver").CallWithContext(ctx, "org.freedesktop.ScreenSaver.UnInhibit", 0, s.cookie).Err
	} else {
		err = s.connection.Object("org.freedesktop.portal.Desktop", s.path).CallWithContext(ctx, "org.freedesktop.portal.Request.Close", 0).Err
	}
	closeErr := s.connection.Close()
	s.connection = nil
	s.path = ""
	s.cookie = 0
	return errors.Join(err, closeErr)
}
