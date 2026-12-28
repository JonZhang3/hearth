package main

import (
	"context"
	"embed"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

// migrationLock is the advisory lock that lets one server at a time change the
// schema. The number only has to differ from other locks in the database.
const migrationLock = 7480

// openDatabase connects and brings the schema up to date.
func openDatabase(ctx context.Context, address string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(address)
	if err != nil {
		return nil, err
	}
	// Without prepared statements: a transaction pooler, such as Supabase's on port
	// 6543, may run each transaction on another connection, which does not know them.
	config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheDescribe
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return migrate(ctx, tx) }); err != nil {
		pool.Close()
		return nil, fmt.Errorf("prepare the database: %w", err)
	}
	return pool, nil
}

// migrate runs the files in migrations that this database has not seen, in the
// order of their names. Its transaction applies all of them or none.
//
// Everything is in a schema of its own: a hosted database such as Supabase
// offers the tables in "public" to anyone through its own web API.
func migrate(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", migrationLock); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		CREATE SCHEMA IF NOT EXISTS hearth;
		CREATE TABLE IF NOT EXISTS hearth.schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	files, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	for _, file := range files {
		added, err := tx.Exec(ctx, "INSERT INTO hearth.schema_migrations (name) VALUES ($1) ON CONFLICT DO NOTHING", file.Name())
		if err != nil {
			return err
		}
		if added.RowsAffected() == 0 {
			continue
		}
		script, err := migrations.ReadFile("migrations/" + file.Name())
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(script)); err != nil {
			return fmt.Errorf("%s: %w", file.Name(), err)
		}
	}
	return nil
}
