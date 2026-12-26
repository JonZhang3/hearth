package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// servicePluginRecord is a plugin the user added, with the accounts of its
// service. Its lists are replaced, never changed, as others read them.
type servicePluginRecord struct {
	id          string
	connections []serviceConnection // At least one, oldest first.
	version     servicePluginVersion
	previous    *servicePluginVersion // The version before the last update.
	disabled    []string              // Names of the Skills turned off.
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
	// tools are those the service offered this account when it was last asked.
	tools   []servicePluginTool
	addedAt string
}

// otherAccount reports whether id, as the service told it, is for certain not
// this account. An account ID lists organizations, and the user can join or
// leave some of them.
func (n serviceConnection) otherAccount(id string) bool {
	if id == "" || n.accountID == "" {
		return false
	}
	known := strings.Split(n.accountID, ",")
	return !slices.ContainsFunc(strings.Split(id, ","), func(part string) bool { return slices.Contains(known, part) })
}

// connection returns one of the plugin's accounts.
func (r servicePluginRecord) connection(id string) (serviceConnection, bool) {
	i := slices.IndexFunc(r.connections, func(n serviceConnection) bool { return n.id == id })
	if i < 0 {
		return serviceConnection{}, false
	}
	return r.connections[i], true
}

// withConnection adds an account, or replaces the one with the same ID.
func (r servicePluginRecord) withConnection(connection serviceConnection) servicePluginRecord {
	connections := slices.Clone(r.connections)
	if i := slices.IndexFunc(connections, func(n serviceConnection) bool { return n.id == connection.id }); i >= 0 {
		connections[i] = connection
	} else {
		connections = append(connections, connection)
	}
	return r.withConnections(connections)
}

func (r servicePluginRecord) withoutConnection(id string) servicePluginRecord {
	return r.withConnections(slices.DeleteFunc(slices.Clone(r.connections), func(n serviceConnection) bool { return n.id == id }))
}

func (r servicePluginRecord) withConnections(connections []serviceConnection) servicePluginRecord {
	r.connections = connections
	r.tools = r.tools.withList(mergeServiceTools(connections))
	return r
}

// ListServicePlugins returns the plugins the user added.
func (s *SQLiteStorage) ListServicePlugins(ctx context.Context) ([]servicePluginRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	connections, err := s.listServiceConnections(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.conn.QueryContext(ctx, `SELECT id, version_json, previous_json, disabled_skills_json, own_servers_json, tools_json, added_at
FROM service_plugins ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var records []servicePluginRecord
	for rows.Next() {
		var record servicePluginRecord
		var version, disabled, own, tools string
		var previous sql.NullString
		if err := rows.Scan(&record.id, &version, &previous, &disabled, &own, &tools, &record.addedAt); err != nil {
			return nil, err
		}
		if err := errors.Join(json.Unmarshal([]byte(version), &record.version),
			json.Unmarshal([]byte(mcpFirst(previous.String, "null")), &record.previous),
			json.Unmarshal([]byte(disabled), &record.disabled), json.Unmarshal([]byte(own), &record.own), json.Unmarshal([]byte(tools), &record.tools)); err != nil {
			return nil, err
		}
		record.connections = connections[record.id]
		record.tools.List = mergeServiceTools(record.connections)
		records = append(records, record)
	}
	return records, rows.Err()
}

// listServiceConnections returns the accounts by service. It runs with mu held.
func (s *SQLiteStorage) listServiceConnections(ctx context.Context) (map[string][]serviceConnection, error) {
	rows, err := s.conn.QueryContext(ctx, `SELECT id, service, host, account_id, account_name, default_access, tools_json, created_at
FROM connections ORDER BY created_at, rowid`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	connections := map[string][]serviceConnection{}
	for rows.Next() {
		var n serviceConnection
		var tools string
		if err := rows.Scan(&n.id, &n.service, &n.host, &n.accountID, &n.accountName, &n.access, &tools, &n.addedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(tools), &n.tools); err != nil {
			return nil, err
		}
		connections[n.service] = append(connections[n.service], n)
	}
	return connections, rows.Err()
}

// SaveServicePlugin writes a plugin together with its accounts, and deletes the
// accounts it no longer has.
func (s *SQLiteStorage) SaveServicePlugin(ctx context.Context, record servicePluginRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var previous any
	if record.previous != nil {
		previous = mcpJSON(record.previous)
	}
	return s.transaction(func() error {
		ids := []string{}
		for _, n := range record.connections {
			ids = append(ids, n.id)
			if _, err := s.conn.ExecContext(ctx, `INSERT INTO connections(id, service, host, account_id, account_name, default_access, tools_json, created_at)
VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET account_id=excluded.account_id, account_name=excluded.account_name,
  default_access=excluded.default_access, tools_json=excluded.tools_json`,
				n.id, n.service, n.host, n.accountID, n.accountName, n.access, mcpJSON(append([]servicePluginTool{}, n.tools...)), n.addedAt); err != nil {
				return err
			}
		}
		if _, err := s.conn.ExecContext(ctx, "DELETE FROM connections WHERE service=? AND id NOT IN (SELECT value FROM json_each(?))", record.id, mcpJSON(ids)); err != nil {
			return err
		}
		_, err := s.conn.ExecContext(ctx, `INSERT INTO service_plugins(id, version_json, previous_json, disabled_skills_json, own_servers_json, tools_json, added_at)
VALUES(?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET version_json=excluded.version_json, previous_json=excluded.previous_json,
  disabled_skills_json=excluded.disabled_skills_json, own_servers_json=excluded.own_servers_json, tools_json=excluded.tools_json`,
			record.id, mcpJSON(record.version), previous, mcpJSON(append([]string{}, record.disabled...)),
			mcpJSON(append([]c.ServiceDuplicate{}, record.own...)), mcpJSON(record.tools), record.addedAt)
		return err
	})
}

// DeleteServicePlugin removes a plugin and its accounts.
func (s *SQLiteStorage) DeleteServicePlugin(ctx context.Context, record servicePluginRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		if _, err := s.conn.ExecContext(ctx, "DELETE FROM service_plugins WHERE id=?", record.id); err != nil {
			return err
		}
		_, err := s.conn.ExecContext(ctx, "DELETE FROM connections WHERE service=?", record.id)
		return err
	})
}
