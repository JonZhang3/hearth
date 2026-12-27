package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// silenceable returns another address of the database at address, and a function
// that silences the connections made through it so far: they stay open but carry
// nothing any more, as when a network forgets one that was idle.
func silenceable(t *testing.T, address string) (string, func()) {
	database, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	upstream := database.Host
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	database.Host = listener.Addr().String()

	var silenced atomic.Int64 // Counts the calls, so later connections work again.
	pass := func(to, from net.Conn, made int64) {
		defer func() { _ = to.Close() }()
		buffer := make([]byte, 4096)
		for {
			n, err := from.Read(buffer)
			if err != nil {
				return
			}
			if silenced.Load() != made {
				continue
			}
			if _, err := to.Write(buffer[:n]); err != nil {
				return
			}
		}
	}
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", upstream)
			if err != nil {
				_ = client.Close()
				continue
			}
			made := silenced.Load()
			go pass(server, client, made)
			go pass(client, server, made)
		}
	}()
	return database.String(), func() { silenced.Add(1) }
}

// A request must not wait for long when all connections in the pool went dead.
func TestServerReplacesDeadConnections(t *testing.T) {
	address, silence := silenceable(t, testDatabase(t).Config().ConnString())
	// Without a number, it depends on the CPUs, and each connection takes time here.
	database, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	query := database.Query()
	query.Set("pool_max_conns", "4")
	database.RawQuery = query.Encode()
	db, err := openDatabase(t.Context(), database.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	connections := make([]*pgxpool.Conn, db.Config().MaxConns)
	for i := range connections {
		if connections[i], err = db.Acquire(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	for _, connection := range connections {
		connection.Release()
	}
	silence()
	time.Sleep(1100 * time.Millisecond) // The pool trusts a connection that was used within a second.

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	answer := httptest.NewRecorder()
	started := time.Now()
	(&server{db: db}).handler().ServeHTTP(answer, httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/plugins", nil))
	if answer.Code != http.StatusOK {
		t.Fatalf("status %d after %s", answer.Code, time.Since(started))
	}
	t.Logf("answered after %s", time.Since(started))
}

// An address that lets nobody in must not keep the server from the next one.
func TestServerSkipsAnAddressThatNeverAnswers(t *testing.T) {
	database, err := url.Parse(testDatabase(t).Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	silent, err := net.Listen("tcp", "127.0.0.1:0") // The system accepts, but nobody answers.
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	database.Host = silent.Addr().String() + "," + database.Host
	ctx, cancel := context.WithTimeout(t.Context(), 2*connectTime)
	defer cancel()
	db, err := openDatabase(ctx, database.String())
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
}
