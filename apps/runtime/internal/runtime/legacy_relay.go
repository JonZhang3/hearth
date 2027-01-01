package runtime

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Until Hearth 0.12, SSH hosts ran a program of their own, hearth-relay, with
// its data in "remote" below the data folder of Hearth.

// LegacyRelayRoot returns where hearth-relay kept its data.
func LegacyRelayRoot(root string) string { return filepath.Join(root, "remote") }

// AttachLegacyRelay connects to a hearth-relay that still runs, for as long as it
// has work. agent is the socket of an SSH agent it may use until the connection
// ends.
func AttachLegacyRelay(ctx context.Context, root, agent string) (net.Conn, error) {
	if err := checkRemotePrivatePath(root, true); err != nil {
		return nil, err
	}
	path := filepath.Join(root, "endpoint.json")
	if err := checkRemotePrivatePath(path, false); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) > 4096 {
		return nil, errors.New("invalid remote endpoint")
	}
	var endpoint struct {
		Address string `json:"address"`
		Token   string `json:"token"`
	}
	if err := json.Unmarshal(raw, &endpoint); err != nil {
		return nil, err
	}
	host, _, err := net.SplitHostPort(endpoint.Address)
	if err != nil || host != "127.0.0.1" || len(endpoint.Token) != 64 {
		return nil, errors.New("invalid remote endpoint")
	}
	if _, err := hex.DecodeString(endpoint.Token); err != nil {
		return nil, errors.New("invalid remote endpoint token")
	}
	connection, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp4", endpoint.Address)
	if err != nil {
		return nil, err
	}
	frame, err := EncodeRemoteFrame(map[string]string{"kind": "relay.attach", "token": endpoint.Token, "agent": agent})
	if err != nil {
		_ = connection.Close()
		return nil, err
	}
	_ = connection.SetWriteDeadline(time.Now().Add(10 * time.Second))
	for len(frame) > 0 {
		written, err := connection.Write(frame)
		if err != nil || written == 0 {
			_ = connection.Close()
			if err == nil {
				err = io.ErrShortWrite
			}
			return nil, err
		}
		frame = frame[written:]
	}
	_ = connection.SetWriteDeadline(time.Time{})
	return connection, nil
}

const legacyRelayDatabase = "hearth.sqlite"

// legacyRelayMoved is the database version of the file left in place of the
// moved data. A desktop that still installs hearth-relay refuses it as newer
// than itself and asks for an update, instead of starting without any Chats.
const legacyRelayMoved = 1 << 20

// ErrLegacyRelayRunning says that hearth-relay still works with its data.
var ErrLegacyRelayRunning = errors.New("the earlier SSH service of Hearth is still running")

// legacyRelayTables hold what a host kept. References are checked at the end,
// so their order does not matter. What a table already has is left as it is.
var legacyRelayTables = []string{
	"projects", "project_host_bindings", "worktrees", "project_scripts", "chats", "chat_threads", "chat_messages", "chat_activities",
	"chat_agent_commands", "chat_command_receipts", "chat_composer_submissions", "chat_past_sessions", "chat_provider_agents",
	"chat_provider_agent_messages", "chat_provider_agent_activities", "chat_replaced_items", "chat_side_versions", "chat_side_references",
	"chat_turn_evidence_blobs", "chat_turn_evidence", "chat_views", "chat_view_threads", "provider_sessions", "provider_history_imports",
	"provider_history_items", "provider_accounts", "provider_account_rotation", "project_provider_accounts", "provider_codex_reset_attempts",
	"terminal_agent_recovery", "worktree_file_tabs", "sidebar_project_order", "sidebar_pins",
}

// AdoptLegacyRelay moves the Projects, Chats and accounts of a hearth-relay into
// the data of this Runtime. Its Worktrees and account folders stay where they
// are: Git, the agents and the Keychain know them by their path. A move that was
// interrupted starts over, which changes nothing that has already arrived.
func (s *SQLiteStorage) AdoptLegacyRelay(ctx context.Context) error {
	root := filepath.Dir(s.path)
	legacy := LegacyRelayRoot(root)
	database := filepath.Join(legacy, legacyRelayDatabase)
	if _, err := os.Lstat(database); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if _, err := validateExistingSchema(sqliteFileURL(database, "ro")); errors.Is(err, ErrStorageVersion) {
		return nil // Moved before, or written by a newer version.
	}
	unlock, err := lockLegacyRelay(ctx, legacy)
	if err != nil {
		return err
	}
	defer unlock()
	// Opening brings the data to the version of this Runtime.
	previous, err := OpenSQLiteStorage(database)
	if err != nil {
		return err
	}
	instances := previous.providers.Instances()
	if err := previous.Close(); err != nil {
		return err
	}
	if err := s.adoptLegacySettings(legacy, instances); err != nil {
		return err
	}
	if err := moveFolderEntries(filepath.Join(legacy, "chat-attachments"), filepath.Join(root, "chat-attachments")); err != nil {
		return err
	}
	if err := s.copyLegacyRows(ctx, database); err != nil {
		return err
	}
	if err := markLegacyRelayMoved(ctx, database); err != nil {
		return err
	}
	for _, name := range []string{"bin", "endpoint.json", "agent.sock", "service.log", "service.stdout.log", "operations.sqlite", "operations.sqlite-wal", "operations.sqlite-shm"} {
		_ = os.RemoveAll(filepath.Join(legacy, name))
	}
	return nil
}

// lockLegacyRelay keeps hearth-relay from starting. It waits for one that is
// just ending, which no longer accepts connections.
func lockLegacyRelay(ctx context.Context, legacy string) (func(), error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		unlock, err := lockRemoteService(filepath.Join(legacy, "service.lock"))
		if err == nil {
			return unlock, nil
		}
		if _, serving := os.Lstat(filepath.Join(legacy, "endpoint.json")); serving == nil || time.Now().After(deadline) {
			return nil, ErrLegacyRelayRunning
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// adoptLegacySettings takes over the agents configured for the host. Settings
// the user made on this computer win.
func (s *SQLiteStorage) adoptLegacySettings(legacy string, instances []c.ProviderInstanceConfig) error {
	settings := filepath.Join(filepath.Dir(s.path), "config.toml")
	if _, err := os.Lstat(settings); errors.Is(err, os.ErrNotExist) {
		data, err := os.ReadFile(filepath.Join(legacy, "config.toml"))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err == nil {
			err = writeFileAtomically(settings, data)
		}
		if err == nil {
			_, err = s.providers.Refresh()
		}
		return err
	}
	for _, instance := range instances {
		if _, exists := s.providers.Instance(instance.InstanceID); !exists {
			if err := s.providers.UpsertInstance(instance); err != nil {
				return err
			}
		}
	}
	return nil
}

// moveFolderEntries moves what is in from to the folder to. It keeps an entry
// that is already there.
func moveFolderEntries(from, to string) error {
	entries, err := os.ReadDir(from)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(to, 0700); err != nil {
		return err
	}
	for _, entry := range entries {
		target := filepath.Join(to, entry.Name())
		if _, err := os.Lstat(target); err == nil {
			continue
		}
		if err := os.Rename(filepath.Join(from, entry.Name()), target); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLiteStorage) copyLegacyRows(ctx context.Context, database string) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.conn.ExecContext(ctx, "ATTACH DATABASE ? AS legacy", sqliteFileURL(database, "ro")); err != nil {
		return err
	}
	defer func() {
		_, detachErr := s.conn.ExecContext(context.Background(), "DETACH DATABASE legacy")
		err = errors.Join(err, detachErr)
	}()
	return s.transaction(func() error {
		// The rows arrive complete. Triggers would only change them.
		statements := []string{"PRAGMA defer_foreign_keys = ON"}
		triggers, err := s.triggerStatements(ctx)
		if err != nil {
			return err
		}
		for name := range triggers {
			statements = append(statements, `DROP TRIGGER "`+name+`"`)
		}
		for _, table := range legacyRelayTables {
			columns, err := s.tableColumns(ctx, table)
			if err != nil {
				return err
			}
			values := slices.Clone(columns)
			if table == "provider_accounts" {
				// An instance has one selected account. This computer's stays.
				values[slices.Index(values, `"selected"`)] = `"selected" AND NOT EXISTS (SELECT 1 FROM main.provider_accounts AS own
					WHERE own.selected = 1 AND own.provider_instance_id = old.provider_instance_id)`
			}
			statements = append(statements, "INSERT OR IGNORE INTO main."+table+"("+strings.Join(columns, ",")+") SELECT "+strings.Join(values, ",")+" FROM legacy."+table+" AS old")
		}
		// Changes are numbered across all Chats.
		statements = append(statements, "UPDATE main.chat_revision SET value = MAX(value, (SELECT value FROM legacy.chat_revision))")
		for _, statement := range triggers {
			statements = append(statements, statement)
		}
		for _, statement := range statements {
			if _, err := s.conn.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("move the data of the earlier SSH service: %w", err)
			}
		}
		return nil
	})
}

// triggerStatements returns the statements that create the triggers, by name.
func (s *SQLiteStorage) triggerStatements(ctx context.Context) (map[string]string, error) {
	rows, err := s.conn.QueryContext(ctx, "SELECT name, sql FROM main.sqlite_schema WHERE type = 'trigger'")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := map[string]string{}
	for rows.Next() {
		var name, statement string
		if err := rows.Scan(&name, &statement); err != nil {
			return nil, err
		}
		result[name] = statement
	}
	return result, rows.Err()
}

func (s *SQLiteStorage) tableColumns(ctx context.Context, table string) ([]string, error) {
	rows, err := s.conn.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var result []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		result = append(result, `"`+name+`"`)
	}
	return result, rows.Err()
}

// markLegacyRelayMoved keeps the old database as a copy and puts one in its
// place that no hearth-relay opens.
func markLegacyRelayMoved(ctx context.Context, database string) error {
	marker := database + ".marker"
	_ = os.Remove(marker)
	db, err := sql.Open("sqlite", marker)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, fmt.Sprintf("PRAGMA application_id = %d; PRAGMA user_version = %d; CREATE TABLE moved(note TEXT)", sqliteApplicationID, legacyRelayMoved))
	if err = errors.Join(err, db.Close()); err != nil {
		return err
	}
	if err := os.Rename(database, database+".moved"); err != nil {
		return err
	}
	return os.Rename(marker, database)
}
