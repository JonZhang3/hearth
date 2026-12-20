package contracts

import (
	"cmp"
	"slices"
)

const (
	ResourceUsageReady       = "ready"
	ResourceUsageStale       = "stale"
	ResourceUsageUnavailable = "unavailable"
	ResourceUsageUnsupported = "unsupported"
)

// ResourceUsage reports percent of one CPU core and bytes of resident memory.
// A nil metric is unknown, including CPU before a second usable sample.
type ResourceUsage struct {
	CPU    *float64 `json:"cpu"`
	Memory *float64 `json:"memory"`
}

// BrowserRendererUsage identifies one renderer/Worktree association observed
// by the desktop's native CEF frame bridge.
type BrowserRendererUsage struct {
	PID         int   `json:"pid"`
	StartedAtUS int64 `json:"startedAtUs"`
	// RendererToken identifies a portable CEF process across sandbox PID namespaces.
	RendererToken string `json:"rendererToken,omitempty"`
	WorktreeID    string `json:"worktreeId"`
}

// CanonicalBrowserRendererUsage returns a sorted, deduplicated copy of the
// current renderer claims so changes in frame order do not change ownership.
func CanonicalBrowserRendererUsage(claims []BrowserRendererUsage) []BrowserRendererUsage {
	claims = slices.Clone(claims)
	slices.SortFunc(claims, func(a, b BrowserRendererUsage) int {
		return cmp.Or(cmp.Compare(a.PID, b.PID), cmp.Compare(a.StartedAtUS, b.StartedAtUS), cmp.Compare(a.RendererToken, b.RendererToken), cmp.Compare(a.WorktreeID, b.WorktreeID))
	})
	return slices.Compact(claims)
}

type ResourceUsageRequest struct {
	BrowserRenderers []BrowserRendererUsage `json:"browserRenderers,omitempty"`
	// Services looks for services Chats started since the last sample, so a
	// view of the sources never counts one as its Chat's.
	Services bool `json:"services,omitempty"`
}

// ResourceUsageGroup is one live Worktree source or shared application category.
type ResourceUsageGroup struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label,omitempty"`
	ResourceUsage
}

// ResourcePorts lists the ports each Worktree source's processes listen on,
// by ResourceUsageGroup ID. Sources that listen on none are absent.
type ResourcePorts map[string][]ListeningPort

type WorktreeResourceSummary struct {
	WorktreeID   string               `json:"worktreeId"`
	WorktreeName string               `json:"worktreeName"`
	ProjectID    string               `json:"projectId"`
	ProjectName  string               `json:"projectName"`
	Sources      []ResourceUsageGroup `json:"sources"`
	ResourceUsage
}

// ResourceUsageSnapshot is the local Runtime's read-only resource summary.
// CollectedAt is Unix milliseconds and remains unchanged on failed refreshes.
type ResourceUsageSnapshot struct {
	RuntimeInstanceID string                    `json:"runtimeInstanceId"`
	MemoryMetric      string                    `json:"memoryMetric"`
	Status            string                    `json:"status"`
	CollectedAt       *int64                    `json:"collectedAt"`
	SharedGroups      []ResourceUsageGroup      `json:"sharedGroups"`
	Shared            ResourceUsage             `json:"shared"`
	Worktrees         []WorktreeResourceSummary `json:"worktrees"`
	Total             ResourceUsage             `json:"total"`
}
