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

// ReadSidebar reads local ordering without changing the domain Project/Worktree
// lists used by other features. Foreign keys and original schema triggers own cleanup.
func (s *SQLiteStorage) ReadSidebar() (*c.SidebarState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readSidebarLocked()
}
func (s *SQLiteStorage) readSidebarLocked() (*c.SidebarState, error) {
	state := &c.SidebarState{ProjectOrder: []string{}, Pins: []c.SidebarPin{}}
	rows, err := s.conn.QueryContext(context.Background(), `SELECT p.id FROM projects p LEFT JOIN sidebar_project_order s ON s.id = p.id WHERE p.removed_at IS NULL AND p.id != ? ORDER BY s.position IS NULL, s.position, p.created_at, p.rowid`, c.StandaloneProjectID)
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
		if target.ID == "" || target.Kind != "project" {
			_ = rows.Close()
			return nil, fmt.Errorf("invalid Sidebar pin identity")
		}
		state.Pins = append(state.Pins, c.SidebarPin{Target: target})
	}
	err = rows.Err()
	_ = rows.Close()
	return state, err
}
func (s *SQLiteStorage) validateSidebarTarget(target c.SidebarTarget) error {
	var exists int
	err := s.conn.QueryRowContext(context.Background(), "SELECT 1 FROM projects WHERE id = ? AND id != ? AND removed_at IS NULL", target.ID, c.StandaloneProjectID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("Project no longer exists.")
	}
	return err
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
		if err := s.validateSidebarTarget(target); err != nil {
			return err
		}
		_, err := s.conn.ExecContext(context.Background(), `INSERT OR IGNORE INTO sidebar_pins(kind, target_id, project_id, position) VALUES (?, ?, ?, (SELECT COALESCE(MIN(position), 0) - 1 FROM sidebar_pins))`, target.Kind, target.ID, target.ID)
		return err
	})
}

// MoveSidebar resolves the latest sibling list and commits its complete order in
// one transaction. Pins keep their own order, independent of the Project list.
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
		if err := s.validateSidebarTarget(input.Target); err != nil {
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
		} else {
			for _, id := range state.ProjectOrder {
				siblings = append(siblings, c.SidebarTarget{Kind: "project", ID: id})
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
				_, err = s.conn.ExecContext(context.Background(), "INSERT INTO sidebar_project_order(id, position) VALUES (?, ?) ON CONFLICT(id) DO UPDATE SET position = excluded.position", target.ID, position)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}
