package runtime

import (
	"context"
	"errors"
	"slices"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func (s *NativeTerminalService) terminalInventory() ([]c.NativeTerminalTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	workspaces, err := s.sessions.ListWorkspaces()
	if err != nil {
		return nil, err
	}
	targets := []c.NativeTerminalTarget{}
	for _, workspace := range workspaces {
		if AssertLocalWorkspace(s.storage, workspace.WorkspaceID) != nil {
			continue
		}
		for _, item := range workspace.Tabs {
			tab, ok := item.(*c.TerminalTab)
			if ok && !s.retired.Contains(workspace.WorkspaceID, tab.ID) &&
				!slices.ContainsFunc(tab.Panes, func(pane c.TerminalPaneConfig) bool { return pane.Target.Kind != "local" }) {
				targets = append(targets, c.NativeTerminalTarget{WorkspaceID: workspace.WorkspaceID, TabID: tab.ID, Title: tab.Title})
			}
		}
	}
	return targets, nil
}

func (s *NativeTerminalService) terminateTerminalTargets(ctx context.Context, targets []c.NativeTerminalTarget) ([]c.NativeTerminalTermination, error) {
	if len(targets) > 1024 {
		return nil, errors.New("Too many terminals in one operation")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	results := make([]c.NativeTerminalTermination, 0, len(targets))
	for _, target := range targets {
		result := c.NativeTerminalTermination{NativeTerminalTarget: target}
		key := nativeTerminalKey{workspace: target.WorkspaceID, tab: target.TabID}
		if ctx.Err() != nil {
			result.Error = ctx.Err().Error()
		} else if err := s.retireLocalTerminal(key); err != nil {
			result.Error = err.Error()
		}
		results = append(results, result)
	}
	return results, nil
}

func (s *NativeTerminalService) retireLocalTerminal(key nativeTerminalKey) error {
	if err := AssertLocalWorkspace(s.storage, key.workspace); err != nil {
		return err
	}
	if !s.retired.Contains(key.workspace, key.tab) {
		tab, err := s.savedTab(key)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(tab.Panes, func(pane c.TerminalPaneConfig) bool { return pane.Target.Kind != "local" }) {
			return errors.New("cannot terminate a non-local terminal")
		}
		for owner, pane := range s.panes {
			if owner.workspace == key.workspace && owner.tab == key.tab {
				pane.close()
				delete(s.panes, owner)
			}
		}
		if err := s.storage.deleteTerminalRecovery(nativeTerminalKey{workspace: key.workspace, tab: key.tab}); err != nil {
			return err
		}
		s.retired.Record(key.workspace, key.tab)
	}
	return s.retired.PersistWorkspace(s.sessions, key.workspace)
}

// CloseAccountTerminals retires only tabs running with the removed account.
func (s *NativeTerminalService) CloseAccountTerminals(provider, account string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	targets := make(map[nativeTerminalKey]bool)
	var panes []*nativeTerminalPane
	for key, pane := range s.panes {
		if pane.provider == provider && pane.account != nil && *pane.account == account {
			targets[nativeTerminalKey{workspace: key.workspace, tab: key.tab}] = true
			panes = append(panes, pane)
		}
	}
	for key := range targets {
		if err := s.retireLocalTerminal(key); err != nil {
			return err
		}
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for _, pane := range panes {
		select {
		case <-pane.term.Done():
		case <-timer.C:
			return errors.New("terminal process has not stopped")
		}
	}
	return nil
}
