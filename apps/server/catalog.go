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

// importCatalog adds the plugins in from to the edited ones, and replaces those
// with the same ID. Nothing else changes, and the app sees it only once it is
// published.
func importCatalog(ctx context.Context, pool *pgxpool.Pool, from io.Reader) error {
	catalog, err := plugincatalog.Decode(from)
	if err != nil {
		return err
	}
	if err := catalog.Validate(); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		for _, plugin := range catalog.Plugins {
			if _, err := tx.Exec(ctx, `
				INSERT INTO hearth.plugin_drafts (id, definition) VALUES ($1, $2)
				ON CONFLICT (id) DO UPDATE SET definition = excluded.definition, updated_at = now()`,
				plugin.ID, plugin); err != nil {
				return err
			}
		}
		return nil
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

// editedCatalog reads the plugins as they are edited.
func editedCatalog(ctx context.Context, db querier) (plugincatalog.Catalog, error) {
	var catalog plugincatalog.Catalog
	rows, err := db.Query(ctx, "SELECT definition FROM hearth.plugin_drafts ORDER BY id")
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

// publishCatalog signs the edited plugins that differ from what is published and
// makes them the current ones. With dryRun it only tells what would change. The
// key stays with the person who publishes: a stranger who gets into the server or
// its database still cannot make a plugin that the app accepts.
func publishCatalog(ctx context.Context, pool *pgxpool.Pool, out io.Writer, key ed25519.PrivateKey, dryRun bool) error {
	published := 0
	// One snapshot, so an edit made meanwhile is published as a whole or not at all.
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		edited, err := editedCatalog(ctx, tx)
		if err != nil {
			return err
		}
		if err := edited.Validate(); err != nil {
			return err
		}
		current, err := publishedVersions(ctx, tx, key.Public().(ed25519.PublicKey))
		if err != nil {
			return err
		}
		for id := range current {
			// This would take the plugin from those who added it.
			if !slices.ContainsFunc(edited.Plugins, func(draft plugincatalog.Draft) bool { return draft.ID == id }) {
				return fmt.Errorf("the plugin %q is missing: keep it and set \"withdrawn\": true", id)
			}
		}
		for _, draft := range edited.Plugins {
			old := current[draft.ID]
			// Compared with the revision it has, which people do not edit.
			draft.Revision = old[plugincatalog.DefaultLanguage].Revision
			next := draft.Versions()
			if sameJSON(old, next) {
				continue
			}
			if _, err := fmt.Fprintln(out, describeChange(old[plugincatalog.DefaultLanguage], draft.Plugin)); err != nil {
				return err
			}
			if dryRun {
				continue
			}
			for language, plugin := range next {
				plugin.Revision++
				definition, signature, err := plugincatalog.Sign(plugin, key)
				if err != nil {
					return err
				}
				// The primary key refuses the second of two people who publish at once.
				if _, err := tx.Exec(ctx, `
					INSERT INTO hearth.plugin_versions (id, revision, language, summary, withdrawn, definition, signature)
					VALUES ($1, $2, $3, $4, $5, $6, $7)`,
					plugin.ID, plugin.Revision, language, plugin.Summary, plugin.Withdrawn, definition, signature); err != nil {
					return err
				}
			}
			published++
		}
		return nil
	})
	if err == nil && !dryRun {
		_, err = fmt.Fprintf(out, "Published plugins: %d\n", published)
	}
	return err
}

// publishedVersions returns the current version of every plugin, by ID and
// language.
func publishedVersions(ctx context.Context, db querier, key ed25519.PublicKey) (map[string]map[string]plugincatalog.Plugin, error) {
	rows, err := db.Query(ctx, `
		SELECT id, language, definition, signature FROM hearth.plugin_versions v
		WHERE revision = (SELECT max(revision) FROM hearth.plugin_versions WHERE id = v.id)`)
	if err != nil {
		return nil, err
	}
	versions := map[string]map[string]plugincatalog.Plugin{}
	var id, language string
	var definition, signature []byte
	_, err = pgx.ForEachRow(rows, []any{&id, &language, &definition, &signature}, func() error {
		plugin, err := plugincatalog.Open(id, definition, signature, key)
		if err != nil {
			return fmt.Errorf("the published plugin %q: %w", id, err)
		}
		if versions[id] == nil {
			versions[id] = map[string]plugincatalog.Plugin{}
		}
		versions[id][language] = plugin
		return nil
	})
	return versions, err
}

// describeChange tells in one line what publishing next changes for users.
func describeChange(old, next plugincatalog.Plugin) string {
	switch {
	case old.ID == "":
		return "add " + next.ID
	case next.Endpoint != old.Endpoint:
		return fmt.Sprintf("change %s: users have to sign in again, as its address changes from %s to %s", next.ID, old.Endpoint, next.Endpoint)
	case next.Withdrawn && !old.Withdrawn:
		return "withdraw " + next.ID
	}
	return "change " + next.ID
}

// listPlugins returns up to limit plugins of the list after the one with the ID
// after, in the order of their groups and names. It reads nothing but what the
// list shows.
func listPlugins(ctx context.Context, db querier, language, after string, limit int) (plugincatalog.Page, error) {
	page := plugincatalog.Page{Plugins: []plugincatalog.Summary{}}
	// A withdrawn plugin keeps its place, as it may be the one a page ended with.
	rows, err := db.Query(ctx, `
		WITH current AS (
			SELECT DISTINCT ON (id) id, summary, withdrawn FROM hearth.plugin_versions
			WHERE language IN ($1, $2) ORDER BY id, revision DESC, language = $1 DESC
		), placed AS (
			SELECT *, (array_position($3::text[], summary ->> 'category'), lower(summary ->> 'name') COLLATE "C", id) AS place FROM current
		)
		SELECT summary FROM placed
		WHERE NOT withdrawn AND ($4 = '' OR place > (SELECT place FROM placed WHERE id = $4))
		ORDER BY place LIMIT $5`,
		language, plugincatalog.DefaultLanguage, plugincatalog.Categories, after, limit+1)
	if err != nil {
		return page, err
	}
	if page.Plugins, err = pgx.AppendRows(page.Plugins, rows, pgx.RowTo[plugincatalog.Summary]); err != nil {
		return page, err
	}
	if len(page.Plugins) > limit { // The one too many tells that there is more.
		page.Plugins = page.Plugins[:limit]
		page.Next = page.Plugins[limit-1].ID
	}
	return page, nil
}

// publishedPlugin is the details of one plugin as they are sent. Its revision is
// 0 if there is no such plugin.
type publishedPlugin struct {
	revision              int64
	language              string
	definition, signature []byte
}

// readPlugin returns the details of one plugin, in English if it has no
// translation to language.
func readPlugin(ctx context.Context, db querier, id, language string) (publishedPlugin, error) {
	var plugin publishedPlugin
	err := db.QueryRow(ctx, `
		SELECT revision, language, definition, signature FROM hearth.plugin_versions
		WHERE id = $1 AND language IN ($2, $3) ORDER BY revision DESC, language = $2 DESC LIMIT 1`,
		id, language, plugincatalog.DefaultLanguage).
		Scan(&plugin.revision, &plugin.language, &plugin.definition, &plugin.signature)
	if errors.Is(err, pgx.ErrNoRows) {
		return plugin, nil
	}
	return plugin, err
}

// sameJSON compares what the app would get. An empty list that someone wrote by
// hand is then the same as none.
func sameJSON(a, b any) bool {
	left, errLeft := json.Marshal(a)
	right, errRight := json.Marshal(b)
	return errLeft == nil && errRight == nil && bytes.Equal(left, right)
}

// writeKeys creates the pair that signs plugins. It never replaces one:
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
