package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/internal/plugincatalog"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Names of the files that writeKeys creates.
const (
	privateKeyFile = "plugin-catalog.key"
	publicKeyFile  = "plugin-catalog.pub"
)

// querier is the pool or a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// importCatalog adds the categories and plugins in from to the edited ones, and
// replaces those with the same ID. Nothing else changes, and the app sees it
// only once it is published.
func importCatalog(ctx context.Context, pool *pgxpool.Pool, from io.Reader) error {
	catalog, err := plugincatalog.Decode(from)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		for _, category := range catalog.Categories {
			if _, err := tx.Exec(ctx, `
				INSERT INTO hearth.plugin_categories (id, position, names) VALUES ($1, $2, $3)
				ON CONFLICT (id) DO UPDATE SET position = excluded.position, names = excluded.names`,
				category.ID, category.Position, category.Names); err != nil {
				return err
			}
		}
		for _, plugin := range catalog.Plugins {
			if _, err := tx.Exec(ctx, `
				INSERT INTO hearth.plugins (id, definition) VALUES ($1, $2)
				ON CONFLICT (id) DO UPDATE SET definition = excluded.definition, updated_at = now()`,
				plugin.ID, plugin); err != nil {
				return err
			}
		}
		// Checked together with what is there, as a plugin needs its category.
		edited, err := editedCatalog(ctx, tx)
		if err != nil {
			return err
		}
		return edited.Validate()
	})
}

// exportCatalog writes the edited catalog in the form that importCatalog reads.
func exportCatalog(ctx context.Context, pool *pgxpool.Pool, to io.Writer) error {
	catalog, err := editedCatalog(ctx, pool)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(to)
	encoder.SetEscapeHTML(false) // Keeps the icons readable.
	encoder.SetIndent("", "  ")
	return encoder.Encode(catalog)
}

// editedCatalog reads the categories and plugins as they are edited.
func editedCatalog(ctx context.Context, db querier) (plugincatalog.Catalog, error) {
	var catalog plugincatalog.Catalog
	rows, err := db.Query(ctx, "SELECT id, position, names FROM hearth.plugin_categories ORDER BY position, id")
	if err != nil {
		return catalog, err
	}
	if catalog.Categories, err = pgx.CollectRows(rows, pgx.RowToStructByPos[plugincatalog.Category]); err != nil {
		return catalog, err
	}
	rows, err = db.Query(ctx, "SELECT definition FROM hearth.plugins ORDER BY id")
	if err != nil {
		return catalog, err
	}
	definitions, err := pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
	if err != nil {
		return catalog, err
	}
	for _, definition := range definitions {
		// Someone may have edited the row by hand, so read it as strictly as a file.
		one, err := plugincatalog.Decode(io.MultiReader(strings.NewReader(`{"plugins":[`), bytes.NewReader(definition), strings.NewReader(`]}`)))
		if err != nil {
			return catalog, fmt.Errorf("a plugin in the database: %w", err)
		}
		catalog.Plugins = append(catalog.Plugins, one.Plugins...)
	}
	return catalog, nil
}

// publishedCatalog returns the current catalog and its revision, which is 0 as
// long as none is published.
func publishedCatalog(ctx context.Context, db querier) (signed plugincatalog.Signed, revision int64, err error) {
	err = db.QueryRow(ctx, "SELECT revision, catalog, signature FROM hearth.plugin_catalogs ORDER BY revision DESC LIMIT 1").
		Scan(&revision, &signed.Catalog, &signed.Signature)
	if errors.Is(err, pgx.ErrNoRows) {
		return signed, 0, nil
	}
	return signed, revision, err
}

// publishCatalog signs the edited catalog and makes it the current one. With
// dryRun it only tells what would change. The key stays with the person who
// publishes: a stranger who gets into the server or its database still cannot
// make a catalog that the app accepts.
func publishCatalog(ctx context.Context, pool *pgxpool.Pool, out io.Writer, key ed25519.PrivateKey, dryRun bool) error {
	published := int64(0)
	// One snapshot, so an edit made meanwhile is published as a whole or not at all.
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		next, err := editedCatalog(ctx, tx)
		if err != nil {
			return err
		}
		if err := next.Validate(); err != nil {
			return err
		}
		signed, revision, err := publishedCatalog(ctx, tx)
		if err != nil {
			return err
		}
		var current plugincatalog.Catalog
		if revision > 0 {
			if current, err = signed.Open(key.Public().(ed25519.PublicKey)); err != nil {
				return fmt.Errorf("the published catalog: %w", err)
			}
		}
		changes, err := compareCatalogs(current, next)
		if err != nil {
			return err
		}
		if len(changes) == 0 {
			_, err = fmt.Fprintf(out, "Revision %d is up to date.\n", revision)
			return err
		}
		if _, err := fmt.Fprintln(out, strings.Join(changes, "\n")); err != nil || dryRun {
			return err
		}

		next.Revision = revision + 1
		if signed, err = plugincatalog.Sign(next, key); err != nil {
			return err
		}
		// The primary key refuses the second of two people who publish at once.
		if _, err := tx.Exec(ctx, "INSERT INTO hearth.plugin_catalogs (revision, catalog, signature) VALUES ($1, $2, $3)", next.Revision, signed.Catalog, signed.Signature); err != nil {
			return err
		}
		published = next.Revision
		return nil
	})
	if err == nil && published > 0 {
		_, err = fmt.Fprintf(out, "Published revision %d.\n", published)
	}
	return err
}

// compareCatalogs lists what publishing next changes for users, one line each.
// It refuses to drop a plugin, which would take it from those who added it.
func compareCatalogs(current, next plugincatalog.Catalog) ([]string, error) {
	var changes []string
	for _, plugin := range next.Plugins {
		i := slices.IndexFunc(current.Plugins, func(old plugincatalog.Plugin) bool { return old.ID == plugin.ID })
		if i < 0 {
			changes = append(changes, "add "+plugin.ID)
			continue
		}
		old := current.Plugins[i]
		switch {
		case sameJSON(old, plugin):
		case plugin.Endpoint != old.Endpoint:
			changes = append(changes, fmt.Sprintf("change %s: users have to sign in again, as its address changes from %s to %s", plugin.ID, old.Endpoint, plugin.Endpoint))
		case plugin.Withdrawn && !old.Withdrawn:
			changes = append(changes, "withdraw "+plugin.ID)
		default:
			changes = append(changes, "change "+plugin.ID)
		}
	}
	for _, old := range current.Plugins {
		if !slices.ContainsFunc(next.Plugins, func(plugin plugincatalog.Plugin) bool { return plugin.ID == old.ID }) {
			return nil, fmt.Errorf("the plugin %q is missing: keep it and set \"withdrawn\": true", old.ID)
		}
	}
	if !sameJSON(current.Categories, next.Categories) {
		changes = append(changes, "change the categories")
	}
	return changes, nil
}

// sameJSON compares what the app would get. An empty list that someone wrote by
// hand is then the same as none.
func sameJSON(a, b any) bool {
	left, errLeft := json.Marshal(a)
	right, errRight := json.Marshal(b)
	return errLeft == nil && errRight == nil && bytes.Equal(left, right)
}

// writeKeys creates the pair that signs plugin catalogs. It never replaces one:
// apps in use trust the public half they were built with.
func writeKeys(dir string) error {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	write := func(name string, key []byte, mode os.FileMode) error {
		file, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(file, base64.StdEncoding.EncodeToString(key))
		return errors.Join(err, file.Close())
	}
	if err := write(privateKeyFile, private.Seed(), 0o600); err != nil {
		return err
	}
	return write(publicKeyFile, public, 0o644)
}

// readKey reads the private key that writeKeys wrote.
func readKey(path string) (ed25519.PrivateKey, error) {
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(text)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("%s is not a private key", path)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}
