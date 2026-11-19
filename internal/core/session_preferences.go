package core

import c "github.com/JonZhang3/hearth/internal/contracts"

// CreateApplicationSession creates navigation only, without inventing resources.
func CreateApplicationSession() *c.ApplicationSession {
	return &c.ApplicationSession{SchemaVersion: 1, CurrentView: "workspace", StandaloneChatStatus: "placeholder", UpdatedAt: workspaceTime()}
}

// RemapGitRemotePreferences preserves comparison/history through remote renames.
// Aliases are applied once, with the last change for a source ref taking priority.
func RemapGitRemotePreferences(p c.WorkspaceSourceControlState, changes []c.GitRefChange) c.WorkspaceSourceControlState {
	aliases := map[string]*string{}
	for _, change := range changes {
		aliases[change.From] = change.To
	}
	mapRef := func(ref string) *string {
		if next, exists := aliases[ref]; exists {
			return next
		}
		return &ref
	}
	if p.TargetBranch != nil && *p.TargetBranch != "" {
		p.TargetBranch = mapRef(*p.TargetBranch)
	} else {
		p.TargetBranch = nil
	}
	if p.HistoryRefFilter.Mode == "custom" {
		refs := []string{}
		for _, ref := range p.HistoryRefFilter.Refs {
			if next := mapRef(ref); next != nil {
				refs = append(refs, *next)
			}
		}
		p.HistoryRefFilter = c.SourceControlHistoryRefFilter{Mode: "auto"}
		if len(refs) > 0 {
			p.HistoryRefFilter = c.SourceControlHistoryRefFilter{Mode: "custom", Refs: refs}
		}
	}
	return p
}
