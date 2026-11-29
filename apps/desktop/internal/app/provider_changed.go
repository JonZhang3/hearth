package app

import (
	"encoding/json"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderEventState is the Store slice affected by applyProviderChanged. Account
// loading and request coalescing belong to the host loader, not this reducer.
type ProviderEventState struct {
	Entries             []c.ProviderSettingsEntry
	ApplicationSettings c.ProviderApplicationSettings
	WorktreeEntries     map[string][]c.ProviderSettingsEntry
	HostRevisions       map[string]uint64
}

// ApplyProviderChanged preserves the original local/SSH ownership boundary. The
// returned worktree requests a host reload, including accounts and configs;
// callers must perform that effect even if no cached entries matched the event.
// Inputs are validated contracts. The result owns its JSON data independently.
func ApplyProviderChanged(state ProviderEventState, projects []c.ProjectWithWorktrees, event c.ProviderChangedEvent) (ProviderEventState, *c.Worktree) {
	result := cloneProviderEventData(state)
	event = cloneProviderEventData(event)
	replace := func(entries []c.ProviderSettingsEntry) {
		for i := range entries {
			if entries[i].Config.InstanceID == event.ProviderInstanceID {
				snapshot := event.Payload.Snapshot
				entries[i].Snapshot = &snapshot
				entries[i].TerminalLaunchable = event.Payload.TerminalLaunchable
				entries[i].Maintenance = event.Payload.Maintenance
			}
		}
	}
	if event.Host == nil || event.Host.Kind != "ssh" {
		replace(result.Entries)
		result.ApplicationSettings = event.Payload.ApplicationSettings
		return result, nil
	}
	hostID := *event.Host.ConnectionProfileID
	if result.HostRevisions == nil {
		result.HostRevisions = map[string]uint64{}
	}
	result.HostRevisions[hostID]++
	var reload *c.Worktree
	for _, project := range projects {
		for _, worktree := range project.Worktrees {
			if !worktreeBelongsToProviderHost(project, worktree, hostID) {
				continue
			}
			if reload == nil {
				copy := cloneProviderEventData(worktree)
				reload = &copy
			}
			if entries, exists := result.WorktreeEntries[worktree.ID]; exists {
				replace(entries)
			}
		}
	}
	return result, reload
}

func worktreeBelongsToProviderHost(project c.ProjectWithWorktrees, worktree c.Worktree, hostID string) bool {
	if project.HostBindings == nil || worktree.BindingID == nil {
		return false
	}
	for _, binding := range *project.HostBindings {
		if binding.ID == *worktree.BindingID {
			return binding.Host.Kind == "ssh" && binding.Host.ConnectionProfileID != nil && *binding.Host.ConnectionProfileID == hostID
		}
	}
	return false
}

func cloneProviderEventData[T any](value T) T {
	raw, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	var result T
	if err := json.Unmarshal(raw, &result); err != nil {
		panic(err)
	}
	return result
}
