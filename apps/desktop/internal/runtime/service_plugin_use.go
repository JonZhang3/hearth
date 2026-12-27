package runtime

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// chatPluginLimit is how many of the plugins a Chat used are shown.
const chatPluginLimit = 5

// migrateChatPluginUses adds which accounts of the plugins a Chat used. An
// account the user removed leaves its rows, which nothing shows; they go with
// the Chat.
func migrateChatPluginUses(ctx context.Context, s *SQLiteStorage) error {
	_, err := s.conn.ExecContext(ctx, `CREATE TABLE chat_plugin_uses (
  thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
  connection_id TEXT NOT NULL,
  used_at INTEGER NOT NULL,
  PRIMARY KEY(thread_id, connection_id)
);`)
	return err
}

// saveChatPluginUse notes that a Chat used an account of a plugin just now.
func (s *SQLiteStorage) saveChatPluginUse(ctx context.Context, thread, connection string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(ctx, `INSERT INTO chat_plugin_uses(thread_id, connection_id, used_at) VALUES(?,?,?)
ON CONFLICT(thread_id, connection_id) DO UPDATE SET used_at=excluded.used_at`, thread, connection, time.Now().UnixNano())
	return err
}

// chatPluginUses lists the accounts a Chat used, the last one first.
func (s *SQLiteStorage) chatPluginUses(ctx context.Context, thread string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(ctx, "SELECT connection_id FROM chat_plugin_uses WHERE thread_id=? ORDER BY used_at DESC", thread)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// noteUse remembers which Chat a call came from. A call whose Chat is not known,
// such as one from a Terminal, is left out.
func (p *ServicePlugins) noteUse(call mcpToolCall) {
	if p.skills.chats == nil {
		return
	}
	if thread, _ := p.skills.chats.toolExecution(call); thread != "" {
		// The call goes on either way: this is only for display.
		_ = p.storage.saveChatPluginUse(context.Background(), thread, call.record.ID)
	}
}

// used lists the accounts of the plugins that a Chat used, the last one first,
// with their present state.
func (p *ServicePlugins) used(ctx context.Context, params json.RawMessage) ([]c.ChatPlugin, error) {
	var in c.ChatPluginsRequest
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, servicePluginError("INVALID_REQUEST", "Invalid plugin request.")
	}
	ids, err := p.storage.chatPluginUses(ctx, in.ThreadID)
	if err != nil {
		return nil, err
	}
	result := []c.ChatPlugin{}
	for _, id := range ids {
		if plugin, ok := p.usedAccount(ctx, id); ok && len(result) < chatPluginLimit {
			result = append(result, plugin)
		}
	}
	return result, nil
}

// usable lists the accounts that an agent can use now, in the order of the
// plugins: those that are signed in, unless the agent goes on with a server of
// its own for the service.
func (p *ServicePlugins) usable(ctx context.Context, params json.RawMessage) ([]c.ChatPlugin, error) {
	var in c.ChatPluginsRequest
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, servicePluginError("INVALID_REQUEST", "Invalid plugin request.")
	}
	result := []c.ChatPlugin{}
	for _, service := range p.services {
		p.mu.Lock()
		record := p.added[service.ID]
		p.mu.Unlock()
		if slices.ContainsFunc(record.own, func(own c.ServiceDuplicate) bool { return own.ProviderInstanceID == in.ProviderInstanceID }) {
			continue
		}
		for _, connection := range record.connections {
			plugin, ok := p.usedAccount(ctx, connection.id)
			if ok && slices.Contains([]string{c.ServicePluginConnected, c.ServicePluginLimited, c.ServicePluginNoRepositories}, plugin.Account.State) {
				result = append(result, plugin)
			}
		}
	}
	return result, nil
}

// usedAccount finds an account by its ID. ok is false once it was removed.
func (p *ServicePlugins) usedAccount(ctx context.Context, id string) (plugin c.ChatPlugin, ok bool) {
	for _, service := range p.services {
		p.mu.Lock()
		record, resources := p.added[service.ID], p.resources[id]
		job := p.jobs[service.ID]
		signingIn := job != nil && job.account == id
		p.mu.Unlock()
		for i, connection := range record.connections {
			if connection.id != id {
				continue
			}
			plugin = c.ChatPlugin{ID: service.ID, Name: service.Name}
			plugin.Account, _ = p.account(ctx, connection, signingIn, resources)
			if len(record.connections) > 1 {
				plugin.Number = i + 1
			}
			return plugin, true
		}
	}
	return plugin, false
}
