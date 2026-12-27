// Command hearth-server is Hearth's backend service. It hands out the plugin
// catalog, and is where team collaboration will keep its shared data.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const usage = `Usage:
  hearth-server serve                            Run the service
  hearth-server catalog keygen -o <dir>          Create the key pair that signs the plugin catalog
  hearth-server catalog import < catalog.json    Add or replace categories and plugins in the database
  hearth-server catalog export > catalog.json    Write those in the database
  hearth-server catalog publish -key <file> [-dry-run]
                                                 Sign what is in the database and offer it to the app

Environment:
  HEARTH_DATABASE_URL  PostgreSQL address, required except for keygen
  HEARTH_LISTEN        Address that serve listens on, 127.0.0.1:7480 by default`

// shutdownTime is how long requests may take to finish once the server stops.
const shutdownTime = 10 * time.Second

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "hearth-server:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	command := ""
	if len(args) > 0 {
		command, args = args[0], args[1:]
	}
	if command == "catalog" && len(args) > 0 {
		command, args = "catalog "+args[0], args[1:]
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	dir := flags.String("o", "", "folder for the two key files")
	keyPath := flags.String("key", "", "file with the private key")
	dryRun := flags.Bool("dry-run", false, "only tell what would change")
	if err := flags.Parse(args); err != nil {
		return err
	}
	switch command {
	case "catalog keygen":
		if *dir == "" {
			return errors.New("-o is required")
		}
		return writeKeys(*dir)
	case "serve", "catalog import", "catalog export", "catalog publish":
	default:
		return errors.New(usage)
	}

	address := os.Getenv("HEARTH_DATABASE_URL")
	if address == "" {
		return errors.New("HEARTH_DATABASE_URL is not set")
	}
	db, err := openDatabase(ctx, address)
	if err != nil {
		return err
	}
	defer db.Close()
	switch command {
	case "catalog import":
		return importCatalog(ctx, db, os.Stdin)
	case "catalog export":
		return exportCatalog(ctx, db, os.Stdout)
	case "catalog publish":
		key, err := readKey(*keyPath)
		if err != nil {
			return err
		}
		return publishCatalog(ctx, db, os.Stdout, key, *dryRun)
	}
	return serve(ctx, db)
}

// serve answers requests until ctx ends, then lets the running ones finish.
func serve(ctx context.Context, db *pgxpool.Pool) error {
	listen := os.Getenv("HEARTH_LISTEN")
	if listen == "" {
		listen = "127.0.0.1:7480"
	}
	service := &http.Server{
		Addr:              listen,
		Handler:           (&server{db: db}).handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	failed := make(chan error, 1)
	go func() { failed <- service.ListenAndServe() }()
	slog.Info("hearth-server listens", "address", listen)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	// ctx has ended, so the running requests get a time limit of their own.
	last, cancel := context.WithTimeout(context.Background(), shutdownTime)
	defer cancel()
	return service.Shutdown(last)
}
