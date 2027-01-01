// Command hearth-relay joins computers and phones that cannot reach each other
// directly. What they say is encrypted between them: the relay cannot read it,
// stores nothing and needs no database.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

const usage = `Usage: hearth-relay

Environment:
  HEARTH_RELAY_LISTEN       Address to listen on, 127.0.0.1:7482 by default
  HEARTH_RELAY_MAX_FILE_MB  Largest transfer of files in MB, 50 by default, 0 for no limit
  HEARTH_RELAY_MAX_RATE_MB  MB per second in each direction of a connection, 4 by default, 0 for no limit
  HEARTH_RELAY_IP_HEADER    Header in which a proxy in front of the relay gives the address of
                            the sender, such as CF-Connecting-IP. Set it only behind such a proxy`

func main() {
	if len(os.Args) > 1 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "hearth-relay:", err)
		os.Exit(1)
	}
}

// megabytes reads a number of MB from the environment.
func megabytes(name string, fallback int64) (int64, error) {
	text := os.Getenv(name)
	if text == "" {
		return fallback << 20, nil
	}
	value, err := strconv.ParseInt(text, 10, 32)
	if err != nil || value < 0 {
		return 0, fmt.Errorf("%s is a number of MB, not %q", name, text)
	}
	return value << 20, nil
}

func run(ctx context.Context) error {
	maxFile, err := megabytes("HEARTH_RELAY_MAX_FILE_MB", 50)
	if err != nil {
		return err
	}
	maxRate, err := megabytes("HEARTH_RELAY_MAX_RATE_MB", 4)
	if err != nil {
		return err
	}
	listen := os.Getenv("HEARTH_RELAY_LISTEN")
	if listen == "" {
		listen = "127.0.0.1:7482"
	}
	relay := newRelay(options{maxFileBytes: maxFile, bytesPerSecond: maxRate, addressHeader: os.Getenv("HEARTH_RELAY_IP_HEADER")})
	service := &http.Server{
		Handler: relay.handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute,
		// The end of ctx also ends the connections that the relay has joined.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	failed := make(chan error, 1)
	go func() { failed <- service.Serve(listener) }()
	slog.Info("hearth-relay listens", "address", listener.Addr().String())
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	last, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := service.Shutdown(last); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}
