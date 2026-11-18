package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ReadSidebar reads local ordering without changing the domain Project/Workspace
// lists used by other features. Foreign keys and original schema triggers own cleanup.
func (s *SQLiteStorage) ReadSidebar() (*c.SidebarState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readSidebarLocked()
}
func (s *SQLiteStorage) readSidebarLocked() (*c.SidebarState, error) {
	state := &c.SidebarState{ProjectOrder: []string{}, WorkspaceOrders: map[string][]string{}, Pins: []c.SidebarPin{}}
	rows, err := s.conn.QueryContext(context.Background(), `SELECT p.id FROM projects p LEFT JOIN sidebar_project_order s ON s.id = p.id ORDER BY s.position IS NULL, s.position, p.created_at, p.rowid`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if id == "" {
			_ = rows.Close()
			return nil, fmt.Errorf("invalid Sidebar project identity")
		}
		state.ProjectOrder = append(state.ProjectOrder, id)
		state.WorkspaceOrders[id] = []string{}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	rows, err = s.conn.QueryContext(context.Background(), `SELECT w.id, w.project_id FROM workspaces w LEFT JOIN sidebar_workspace_order s ON s.id = w.id ORDER BY s.position IS NULL, s.position, w.is_main_worktree DESC, w.path`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, parent string
		if err = rows.Scan(&id, &parent); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if _, exists := state.WorkspaceOrders[parent]; exists {
			state.WorkspaceOrders[parent] = append(state.WorkspaceOrders[parent], id)
		}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	rows, err = s.conn.QueryContext(context.Background(), `SELECT kind, target_id FROM sidebar_pins ORDER BY position, rowid`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var target c.SidebarTarget
		if err = rows.Scan(&target.Kind, &target.ID); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if target.ID == "" || !slices.Contains([]string{"project", "workspace"}, target.Kind) {
			_ = rows.Close()
			return nil, fmt.Errorf("invalid Sidebar pin identity")
		}
		state.Pins = append(state.Pins, c.SidebarPin{Target: target})
	}
	err = rows.Err()
	_ = rows.Close()
	return state, err
}
func (s *SQLiteStorage) validateSidebarTarget(target c.SidebarTarget) (string, error) {
	if target.Kind == "project" {
		var exists int
		err := s.conn.QueryRowContext(context.Background(), "SELECT 1 FROM projects WHERE id = ?", target.ID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("Project no longer exists.")
		}
		return "", err
	}
	var parent string
	err := s.conn.QueryRowContext(context.Background(), "SELECT project_id FROM workspaces WHERE id = ?", target.ID).Scan(&parent)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("Workspace no longer exists.")
	}
	return parent, err
}

// PinSidebar puts a new shortcut first; repeated pin requests preserve its order.
// Unpin remains idempotent even when the underlying resource has already gone.
func (s *SQLiteStorage) PinSidebar(input c.SidebarPinInput) error {
	raw, err := json.Marshal(input)
	if err != nil {
		return err
	}
	input, err = c.ParseSidebarPinInput(raw)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		target := input.Target
		if !input.Pinned {
			_, err := s.conn.ExecContext(context.Background(), "DELETE FROM sidebar_pins WHERE kind = ? AND target_id = ?", target.Kind, target.ID)
			return err
		}
		if _, err := s.validateSidebarTarget(target); err != nil {
			return err
		}
		var project, workspace any
		if target.Kind == "project" {
			project = target.ID
		} else {
			workspace = target.ID
		}
		_, err := s.conn.ExecContext(context.Background(), `INSERT OR IGNORE INTO sidebar_pins(kind, target_id, project_id, workspace_id, position) VALUES (?, ?, ?, ?, (SELECT COALESCE(MIN(position), 0) - 1 FROM sidebar_pins))`, target.Kind, target.ID, project, workspace)
		return err
	})
}

// MoveSidebar resolves the latest sibling list and commits its complete order in
// one transaction. Tree moves cannot cross project ownership; pins are independent.
func (s *SQLiteStorage) MoveSidebar(input c.SidebarMoveInput) error {
	raw, err := json.Marshal(input)
	if err != nil {
		return err
	}
	input, err = c.ParseSidebarMoveInput(raw)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		parent, err := s.validateSidebarTarget(input.Target)
		if err != nil {
			return err
		}
		state, err := s.readSidebarLocked()
		if err != nil {
			return err
		}
		siblings := []c.SidebarTarget{}
		if input.Region == "pins" {
			for _, pin := range state.Pins {
				siblings = append(siblings, pin.Target)
			}
		} else if input.Target.Kind == "project" {
			for _, id := range state.ProjectOrder {
				siblings = append(siblings, c.SidebarTarget{Kind: "project", ID: id})
			}
		} else {
			for _, id := range state.WorkspaceOrders[parent] {
				siblings = append(siblings, c.SidebarTarget{Kind: "workspace", ID: id})
			}
		}
		if !slices.Contains(siblings, input.Target) {
			return fmt.Errorf("Source is outside this list.")
		}
		if input.Before != nil && !slices.Contains(siblings, *input.Before) {
			return fmt.Errorf("Destination is outside this list.")
		}
		if input.Before != nil && *input.Before == input.Target {
			return nil
		}
		siblings = slices.DeleteFunc(siblings, func(target c.SidebarTarget) bool { return target == input.Target })
		index := len(siblings)
		if input.Before != nil {
			index = slices.Index(siblings, *input.Before)
		}
		siblings = slices.Insert(siblings, index, input.Target)
		for position, target := range siblings {
			if input.Region == "pins" {
				_, err = s.conn.ExecContext(context.Background(), "UPDATE sidebar_pins SET position = ? WHERE kind = ? AND target_id = ?", position, target.Kind, target.ID)
			} else {
				// The table name is selected from constants, never caller-controlled SQL.
				table := "sidebar_workspace_order"
				if input.Target.Kind == "project" {
					table = "sidebar_project_order"
				}
				_, err = s.conn.ExecContext(context.Background(), "INSERT INTO "+table+"(id, position) VALUES (?, ?) ON CONFLICT(id) DO UPDATE SET position = excluded.position", target.ID, position)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}
