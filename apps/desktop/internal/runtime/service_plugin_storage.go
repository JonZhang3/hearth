package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// servicePluginRecord is a plugin the user added, with the service account it
// is connected to.
type servicePluginRecord struct {
	id         string
	connection serviceConnection
	version    servicePluginVersion
	previous   *servicePluginVersion // The version before the last update.
	disabled   []string              // Names of the Skills turned off.
	// own are the servers of the agents that go on with theirs.
	own     []c.ServiceDuplicate
	tools   servicePluginTools
	addedAt string
}

// serviceConnection is an account of an online service.
type serviceConnection struct {
	id, service, host      string
	accountID, accountName string // Empty if the service did not tell.
	access                 string // c.ServiceAccessRead or c.ServiceAccessWrite.
}

// ListServicePlugins returns the plugins the user added.
func (s *SQLiteStorage) ListServicePlugins(ctx context.Context) ([]servicePluginRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(ctx, `SELECT p.id, p.version_json, p.previous_json, p.disabled_skills_json, p.own_servers_json, p.tools_json, p.added_at,
  n.id, n.service, n.host, n.account_id, n.account_name, n.default_access
FROM service_plugins p JOIN connections n ON n.id = p.connection_id ORDER BY p.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var records []servicePluginRecord
	for rows.Next() {
		var record servicePluginRecord
		var version, disabled, own, tools string
		var previous sql.NullString
		connection := &record.connection
		if err := rows.Scan(&record.id, &version, &previous, &disabled, &own, &tools, &record.addedAt,
			&connection.id, &connection.service, &connection.host, &connection.accountID, &connection.accountName, &connection.access); err != nil {
			return nil, err
		}
		if err := errors.Join(json.Unmarshal([]byte(version), &record.version),
			json.Unmarshal([]byte(mcpFirst(previous.String, "null")), &record.previous),
			json.Unmarshal([]byte(disabled), &record.disabled), json.Unmarshal([]byte(own), &record.own), json.Unmarshal([]byte(tools), &record.tools)); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

// SaveServicePlugin writes a plugin and its connection together.
func (s *SQLiteStorage) SaveServicePlugin(ctx context.Context, record servicePluginRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var previous any
	if record.previous != nil {
		previous = mcpJSON(record.previous)
	}
	connection := record.connection
	return s.transaction(func() error {
		if _, err := s.conn.ExecContext(ctx, `INSERT INTO connections(id, service, host, account_id, account_name, default_access, created_at)
VALUES(?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET account_id=excluded.account_id, account_name=excluded.account_name, default_access=excluded.default_access`,
			connection.id, connection.service, connection.host, connection.accountID, connection.accountName, connection.access, record.addedAt); err != nil {
			return err
		}
		_, err := s.conn.ExecContext(ctx, `INSERT INTO service_plugins(id, connection_id, version_json, previous_json, disabled_skills_json, own_servers_json, tools_json, added_at)
VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET connection_id=excluded.connection_id, version_json=excluded.version_json,
  previous_json=excluded.previous_json, disabled_skills_json=excluded.disabled_skills_json, own_servers_json=excluded.own_servers_json, tools_json=excluded.tools_json`,
			record.id, connection.id, mcpJSON(record.version), previous, mcpJSON(append([]string{}, record.disabled...)),
			mcpJSON(append([]c.ServiceDuplicate{}, record.own...)), mcpJSON(record.tools), record.addedAt)
		return err
	})
}

// DeleteServicePlugin removes a plugin and its connection.
func (s *SQLiteStorage) DeleteServicePlugin(ctx context.Context, record servicePluginRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		if _, err := s.conn.ExecContext(ctx, "DELETE FROM service_plugins WHERE id=?", record.id); err != nil {
			return err
		}
		_, err := s.conn.ExecContext(ctx, "DELETE FROM connections WHERE id=?", record.connection.id)
		return err
	})
}
