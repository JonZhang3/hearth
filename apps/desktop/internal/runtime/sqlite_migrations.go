package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
)

// sqliteMigration upgrades a database from version-1 to version. It runs in
// the migration's transaction with foreign keys off; the runner checks them
// before committing.
type sqliteMigration struct {
	version int
	apply   func(ctx context.Context, s *SQLiteStorage) error
}

// sqliteMigrations upgrade the v1 schema in order. Each one is permanent:
// a database it upgraded can only be opened by a build that knows it.
var sqliteMigrations = []sqliteMigration{
	{version: 2, apply: func(ctx context.Context, s *SQLiteStorage) error {
		if err := migrateChatOwnership(ctx, s); err != nil {
			return err
		}
		if err := migrateSideAndAgentTables(ctx, s); err != nil {
			return err
		}
		return migrateProviderSettings(ctx, s)
	}},
}

// sqliteCurrentVersion is the version a fresh database is created at and
// every older database is upgraded to.
func sqliteCurrentVersion() int {
	return sqliteMigrations[len(sqliteMigrations)-1].version
}

// migrateSQLite upgrades a database at stored to the current version. An
// on-disk database is first copied beside itself, so the previous build's
// data survives a failed or unwanted upgrade. Each step commits on its own:
// a failure keeps every step before it and leaves the failed one undone.
func (s *SQLiteStorage) migrateSQLite(ctx context.Context, stored int) error {
	current := sqliteCurrentVersion()
	if stored == current {
		return nil
	}
	if stored < sqliteVersion || stored > current {
		return fmt.Errorf("%w: version %d", ErrStorageVersion, stored)
	}
	if s.path != "" && s.path != ":memory:" {
		if err := s.backupSQLite(ctx, fmt.Sprintf("%s.v%d.backup", s.path, stored)); err != nil {
			return fmt.Errorf("back up the database before upgrading it: %w", err)
		}
	}
	for _, migration := range sqliteMigrations {
		if migration.version <= stored {
			continue
		}
		if err := s.applySQLiteMigration(ctx, migration); err != nil {
			return fmt.Errorf("upgrade the database to version %d: %w", migration.version, err)
		}
	}
	return nil
}

// backupSQLite writes a consistent copy of the database. A copy left by an
// earlier attempt describes the same version, so it is replaced.
func (s *SQLiteStorage) backupSQLite(ctx context.Context, path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := s.conn.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return err
	}
	return os.Chmod(path, 0600)
}

func (s *SQLiteStorage) applySQLiteMigration(ctx context.Context, migration sqliteMigration) (err error) {
	// SQLite ignores this pragma inside a transaction.
	if _, err = s.conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return err
	}
	defer func() {
		_, restore := s.conn.ExecContext(ctx, "PRAGMA foreign_keys = ON")
		err = errors.Join(err, restore)
	}()
	return s.transaction(func() error {
		// A violation already present is not this step's to repair; one it
		// introduces fails it.
		before, err := s.sqliteForeignKeyViolations(ctx)
		if err != nil {
			return err
		}
		if err := migration.apply(ctx, s); err != nil {
			return err
		}
		after, err := s.sqliteForeignKeyViolations(ctx)
		if err != nil {
			return err
		}
		for violation := range after {
			if !before[violation] {
				return fmt.Errorf("%w: %s", ErrStorageCorrupt, violation)
			}
		}
		var integrity string
		if err := s.conn.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&integrity); err != nil {
			return err
		}
		if integrity != "ok" {
			return fmt.Errorf("%w: %s", ErrStorageCorrupt, integrity)
		}
		_, err = s.conn.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", migration.version))
		return err
	})
}

// sqliteForeignKeyViolations names each row that references a missing row.
func (s *SQLiteStorage) sqliteForeignKeyViolations(ctx context.Context) (map[string]bool, error) {
	rows, err := s.conn.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	violations := map[string]bool{}
	for rows.Next() {
		var table, parent string
		var row, key any
		if err := rows.Scan(&table, &row, &parent, &key); err != nil {
			return nil, err
		}
		violations[fmt.Sprintf("%s row %v references a missing %s row", table, row, parent)] = true
	}
	return violations, rows.Err()
}
