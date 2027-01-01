package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	r "github.com/JonZhang3/hearth/apps/runtime/internal/runtime"
	"github.com/JonZhang3/hearth/internal/mcphost"
	"github.com/JonZhang3/hearth/internal/runtimesocket"
)

// newTestClients serves a socket whose requests channel answers nothing.
func newTestClients(t *testing.T) (*clients, string) {
	t.Helper()
	root := t.TempDir()
	s, err := newClients(runtimeOptions{root: root, appVersion: "1"}, new(r.DesktopProcess))
	if err != nil {
		t.Fatal(err)
	}
	s.serve = func(_ context.Context, connection io.ReadWriteCloser, _ bool) error {
		_, err := io.Copy(io.Discard, connection)
		return err
	}
	s.attached = func(map[string]string) {}
	s.live = func() int { return 0 }
	s.controlled = func() bool { return false }
	s.remote = r.NewRemoteAccess(root, nil)
	close(s.started)
	go s.accept(t.Context())
	t.Cleanup(s.close)
	return s, root
}

func dial(t *testing.T, root string, hello runtimesocket.Hello) (net.Conn, error) {
	t.Helper()
	hello.PID = os.Getpid()
	connection, _, err := runtimesocket.Dial(t.Context(), root, hello)
	if err == nil {
		t.Cleanup(func() { _ = connection.Close() })
	}
	return connection, err
}

func waitFor(t *testing.T, what string, met func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !met(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still waiting: ", what)
		}
	}
}

func TestClientsAdmitOneDesktop(t *testing.T) {
	s, root := newTestClients(t)
	requests := runtimesocket.ChannelRequests
	status, err := dial(t, root, runtimesocket.Hello{Channel: requests, Role: runtimesocket.RoleStatus})
	if err != nil {
		t.Fatal(err)
	}
	first, err := dial(t, root, runtimesocket.Hello{Channel: requests, Role: runtimesocket.RoleDesktop, Desktop: "a"})
	if err != nil {
		t.Fatal(err)
	}
	// The icon stays until the window that replaces it is there.
	_ = status.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	if _, err = status.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("the status connection ended with the desktop's start: %v", err)
	}
	s.endStatus()
	_ = status.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err = status.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("the status connection goes on: %v", err)
	}
	if _, err = dial(t, root, runtimesocket.Hello{Channel: requests, Role: runtimesocket.RoleDesktop, Desktop: "b"}); err == nil {
		t.Fatal("admitted a second desktop")
	}
	if s.desktop.PID() != os.Getpid() {
		t.Fatal("the desktop's process is unknown")
	}
	_ = first.Close()
	waitFor(t, "the desktop left", func() bool { return s.desktop.PID() == 0 })
	if _, err = dial(t, root, runtimesocket.Hello{Channel: requests, Role: runtimesocket.RoleDesktop, Desktop: "b"}); err != nil {
		t.Fatal(err)
	}
}

func TestClientsAskTheConnectedDesktop(t *testing.T) {
	s, root := newTestClients(t)
	host := runtimesocket.Hello{Channel: runtimesocket.ChannelHost, Desktop: "a"}
	if _, err := dial(t, root, host); err == nil {
		t.Fatal("a program that is not the desktop answers for it")
	}
	if _, ok, _ := s.callHost("key", ""); ok {
		t.Fatal("asked a desktop that is not connected")
	}
	desktop, err := dial(t, root, runtimesocket.Hello{Channel: runtimesocket.ChannelRequests, Role: runtimesocket.RoleDesktop, Desktop: "a"})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := dial(t, root, host)
	if err != nil {
		t.Fatal(err)
	}
	go mcphost.Serve(connection, func(operation, value string) (string, error) { return operation + value, nil })
	if result, ok, err := s.callHost("key", "1"); !ok || err != nil || result != "key1" {
		t.Fatalf("%q %v %v", result, ok, err)
	}
	_ = desktop.Close()
	waitFor(t, "the host channel is dropped", func() bool { _, ok, _ := s.callHost("key", ""); return !ok })
}

func TestClientsEndWhenNobodyNeedsThem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		listener, other := net.Pipe()
		defer func() { _ = other.Close() }()
		var live atomic.Int32
		live.Store(1)
		var controlled atomic.Bool
		s := &clients{listener: pipeListener{listener}, stopped: make(chan struct{}), live: func() int { return int(live.Load()) }, controlled: controlled.Load, remote: r.NewRemoteAccess(t.TempDir(), nil)}
		ended := make(chan struct{})
		go func() {
			s.wait(t.Context())
			close(ended)
		}()
		running := func(what string) {
			t.Helper()
			time.Sleep(10 * unattendedLimit)
			select {
			case <-ended:
				t.Fatal("ended although ", what)
			default:
			}
		}
		running("a Chat is at work")
		s.keepRunning.Store(true)
		live.Store(0)
		running("it is to keep running")
		controlled.Store(true)
		s.keepRunning.Store(false)
		running("other devices may connect")
		controlled.Store(false)
		time.Sleep(unattendedLimit / 2)
		select {
		case <-ended:
			t.Fatal("ended before a desktop could come back")
		default:
		}
		time.Sleep(unattendedLimit)
		<-ended
	})
}

// pipeListener only closes.
type pipeListener struct{ net.Conn }

func (pipeListener) Accept() (net.Conn, error) { return nil, net.ErrClosed }
func (p pipeListener) Addr() net.Addr          { return p.LocalAddr() }
