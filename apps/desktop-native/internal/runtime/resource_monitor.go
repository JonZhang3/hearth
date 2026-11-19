package runtime

import (
	"cmp"
	"context"
	"math"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/processes"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

type resourceSampleRequest struct {
	done      chan struct{}
	renderers []c.BrowserRendererUsage
	snapshot  c.ResourceUsageSnapshot
}

type resourceProcessIdentity struct {
	pid     int
	started string
}

type resourceBaseline struct {
	at   time.Time
	rows map[resourceProcessIdentity]processes.Sample
}

type resourceProcessOwner struct {
	workspace string
	source    *workspaceProcess
	count     bool
}

func (o resourceProcessOwner) retainsDetachedProcess() bool {
	// Browser ownership is determined from current frame associations only.
	return o.source != nil && o.source.kind != "browser"
}

// ResourceMonitor samples only on demand. The Runtime owns the sweep, so a
// canceled window request cannot cancel a sample another window is waiting for.
type ResourceMonitor struct {
	ctx                    context.Context
	cancel                 context.CancelFunc
	instance, platform     string
	desktopPID, runtimePID int
	read                   func(context.Context) ([]processes.Sample, error)
	beginFootprint         func() func(processes.Sample) *float64
	projects               func() ([]c.ProjectWithWorkspaces, error)
	roots                  func() map[int]*workspaceProcess
	childStart             func(pid, parent int) int64
	now                    func() time.Time
	mu                     sync.Mutex
	pending                *resourceSampleRequest
	latest                 c.ResourceUsageSnapshot
	latestRenderers        []c.BrowserRendererUsage
	attempted              time.Time
	baseline               resourceBaseline
	assigned               map[resourceProcessIdentity]resourceProcessOwner
	pinned                 map[*workspaceProcess]resourceProcessIdentity
}

// NewResourceMonitor binds sampling to one local Runtime instance.
func NewResourceMonitor(ctx context.Context, instance string, desktopPID int, storage *SQLiteStorage, resources *WorkspaceResources) *ResourceMonitor {
	ctx, cancel := context.WithCancel(ctx)
	return &ResourceMonitor{
		ctx: ctx, cancel: cancel, instance: instance, platform: goruntime.GOOS,
		desktopPID: desktopPID, runtimePID: os.Getpid(), read: processes.Read,
		projects: storage.ListProjects, roots: resources.processRoots, now: time.Now,
		childStart: processes.ChildStartMicros, beginFootprint: processes.BeginFootprintSweep,
	}
}

// Snapshot shares in-flight and recent samples with matching Browser ownership.
func (m *ResourceMonitor) Snapshot(ctx context.Context, input c.ResourceUsageRequest) (c.ResourceUsageSnapshot, error) {
	renderers := c.CanonicalBrowserRendererUsage(input.BrowserRenderers)
	for {
		if err := ctx.Err(); err != nil {
			return c.ResourceUsageSnapshot{}, err
		}
		m.mu.Lock()
		if err := m.ctx.Err(); err != nil {
			m.mu.Unlock()
			return c.ResourceUsageSnapshot{}, err
		}
		pending := m.pending
		if pending == nil {
			now := m.now()
			if slices.Equal(renderers, m.latestRenderers) && recentResourceAttempt(now, m.attempted) {
				snapshot := m.latest
				m.mu.Unlock()
				return snapshot, nil
			}
			m.attempted = now
			pending = &resourceSampleRequest{done: make(chan struct{}), renderers: renderers}
			m.pending = pending
			go m.sample(pending)
		}
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return c.ResourceUsageSnapshot{}, ctx.Err()
		case <-m.ctx.Done():
			return c.ResourceUsageSnapshot{}, m.ctx.Err()
		case <-pending.done:
			if slices.Equal(renderers, pending.renderers) {
				return pending.snapshot, nil
			}
			// Serialize sweeps because CPU baselines and process assignments
			// belong to the monitor. A different ownership set needs its own sweep.
		}
	}
}

func (m *ResourceMonitor) sample(pending *resourceSampleRequest) {
	snapshot := m.collect(pending.renderers)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.latest, m.latestRenderers = snapshot, pending.renderers
	pending.snapshot = snapshot
	m.pending = nil
	close(pending.done)
}

func recentResourceAttempt(now, attempted time.Time) bool {
	if attempted.IsZero() {
		return false
	}
	// macOS monotonic time may stop during sleep. Both clocks must consider
	// the previous attempt recent before returning a ready cached snapshot.
	return resourceCacheFresh(now.Sub(attempted), now.Round(0).Sub(attempted.Round(0)))
}

func resourceCacheFresh(elapsed, wallAge time.Duration) bool {
	return elapsed >= 0 && elapsed < time.Second && wallAge >= 0 && wallAge < time.Second
}

// Close waits for sampling to stop before the Runtime releases storage.
func (m *ResourceMonitor) Close() {
	m.cancel()
	m.mu.Lock()
	pending := m.pending
	m.mu.Unlock()
	if pending != nil {
		<-pending.done
	}
}

func (m *ResourceMonitor) empty(status string) c.ResourceUsageSnapshot {
	metric := "rss"
	if m.platform == "windows" {
		metric = "working-set"
	}
	return c.ResourceUsageSnapshot{
		RuntimeInstanceID: m.instance, MemoryMetric: metric, Status: status,
		Workspaces: []c.WorkspaceResourceSummary{}, SharedGroups: []c.ResourceUsageGroup{},
	}
}

func (m *ResourceMonitor) failed(renderers []c.BrowserRendererUsage) c.ResourceUsageSnapshot {
	m.baseline = resourceBaseline{}
	if m.latest.CollectedAt != nil && slices.Equal(renderers, m.latestRenderers) {
		snapshot := m.latest
		snapshot.Status = c.ResourceUsageStale
		return snapshot
	}
	return m.empty(c.ResourceUsageUnavailable)
}

func (m *ResourceMonitor) collect(renderers []c.BrowserRendererUsage) c.ResourceUsageSnapshot {
	switch m.platform {
	case "darwin", "linux", "windows":
	default:
		return m.empty(c.ResourceUsageUnsupported)
	}
	before := m.roots()
	var footprint func(processes.Sample) *float64
	if m.beginFootprint != nil {
		footprint = m.beginFootprint()
	}
	rows, err := m.read(m.ctx)
	if err != nil || m.ctx.Err() != nil || len(rows) == 0 {
		return m.failed(renderers)
	}
	at := m.now()
	projects, err := m.projects()
	if err != nil {
		return m.failed(renderers)
	}
	return m.summarize(at, rows, projects, before, m.roots(), renderers, footprint)
}

type resourceSum struct {
	cpu, memory          float64
	hasCPU, memoryAbsent bool
}

func (s *resourceSum) add(usage c.ResourceUsage) {
	if usage.CPU != nil {
		s.cpu += *usage.CPU
		s.hasCPU = true
	}
	if usage.Memory == nil {
		s.memoryAbsent = true
	} else {
		s.memory += *usage.Memory
	}
}

func (s resourceSum) usage() c.ResourceUsage {
	result := c.ResourceUsage{}
	if s.hasCPU {
		result.CPU = &s.cpu
	}
	if !s.memoryAbsent {
		result.Memory = &s.memory
	}
	return result
}

func (m *ResourceMonitor) summarize(at time.Time, rows []processes.Sample, projects []c.ProjectWithWorkspaces, before, after map[int]*workspaceProcess, renderers []c.BrowserRendererUsage, footprint func(processes.Sample) *float64) c.ResourceUsageSnapshot {
	snapshot := m.empty(c.ResourceUsageReady)
	if footprint != nil {
		snapshot.MemoryMetric = "physical-footprint"
	}
	stamp := at.UnixMilli()
	snapshot.CollectedAt = &stamp
	workspaces := make(map[string]*resourceSum)
	local := make(map[string]bool)
	for _, project := range projects {
		localBindings := map[string]bool{}
		if project.HostBindings != nil {
			for _, binding := range *project.HostBindings {
				localBindings[binding.ID] = binding.Host.Kind == "local"
			}
		}
		for _, workspace := range project.Workspaces {
			workspaces[workspace.ID] = &resourceSum{}
			local[workspace.ID] = workspace.BindingID == nil || localBindings[*workspace.BindingID]
			name := filepath.Base(workspace.Path)
			if workspace.Branch != nil && *workspace.Branch != "" {
				name = *workspace.Branch
			}
			if workspace.DisplayName != nil && *workspace.DisplayName != nil && **workspace.DisplayName != "" {
				name = **workspace.DisplayName
			}
			snapshot.Workspaces = append(snapshot.Workspaces, c.WorkspaceResourceSummary{
				WorkspaceID: workspace.ID, WorkspaceName: name, ProjectID: project.Project.ID,
				ProjectName: project.Project.Name, Sources: []c.ResourceUsageGroup{},
			})
		}
	}

	byPID := make(map[int]processes.Sample, len(rows))
	children := make(map[int][]int)
	browserStarts := make(map[int]int64)
	for _, row := range rows {
		if _, duplicate := byPID[row.PID]; duplicate {
			continue
		}
		if m.desktopPID > 0 && row.ParentPID == m.desktopPID && m.childStart != nil &&
			strings.HasPrefix(strings.ToLower(row.Name), "hearth helper") {
			if started := m.childStart(row.PID, m.desktopPID); started > 0 {
				// ps reports lstart to the second. The kernel identity also
				// keeps the CPU baseline correct when a renderer PID is reused.
				browserStarts[row.PID] = started
				row.StartedAt = strconv.FormatInt(started, 10)
			}
		}
		byPID[row.PID] = row
		children[row.ParentPID] = append(children[row.ParentPID], row.PID)
	}
	runtimeRow, found := byPID[m.runtimePID]
	if !found {
		return m.failed(renderers)
	}

	shared := resourceProcessOwner{count: true}
	explicit := map[int]resourceProcessOwner{m.runtimePID: shared}
	if m.desktopPID > 0 {
		if _, ok := byPID[m.desktopPID]; !ok || runtimeRow.ParentPID != m.desktopPID {
			return m.failed(renderers)
		}
		explicit[m.desktopPID] = shared
	}
	pinned := make(map[*workspaceProcess]resourceProcessIdentity, len(after))
	for pid, owner := range after {
		sum, active := workspaces[owner.workspace], local[owner.workspace]
		row, exists := byPID[pid]
		identity := resourceProcessIdentity{pid, row.StartedAt}
		previous, known := m.pinned[owner]
		if known {
			pinned[owner] = previous
		}
		switch {
		case !active, before[pid] != owner, known && previous != identity:
			// A removed Workspace, changing registration, or reused PID
			// cannot fall through into the shared application group.
			if exists {
				explicit[pid] = resourceProcessOwner{}
			}
			if active {
				sum.memoryAbsent = true
			}
		case !exists:
			sum.memoryAbsent = true
		default:
			pinned[owner] = identity
			explicit[pid] = resourceProcessOwner{workspace: owner.workspace, source: owner, count: true}
		}
	}
	// Avoid attributing the just-retired root from this sweep to Runtime.
	for pid := range before {
		if _, active := after[pid]; !active {
			explicit[pid] = resourceProcessOwner{}
		}
	}
	attributeBrowserRenderers(explicit, browserStarts, workspaces, renderers)

	elapsed := at.Sub(m.baseline.at).Seconds()
	wallElapsed := float64(at.UnixMilli()-m.baseline.at.UnixMilli()) / 1000
	usable := elapsed >= .25 && elapsed <= 15 && math.Abs(wallElapsed-elapsed) < 2
	baseline := resourceBaseline{at: at, rows: make(map[resourceProcessIdentity]processes.Sample, len(rows))}
	assigned := make(map[resourceProcessIdentity]resourceProcessOwner)
	claimed := make(map[int]bool)
	var sharedSum resourceSum
	var mainUsage, otherUsage resourceSum
	sources := make(map[*workspaceProcess]*resourceSum)
	type pendingProcess struct {
		pid   int
		owner resourceProcessOwner
	}
	walk := func(pid int, owner resourceProcessOwner) {
		pending := []pendingProcess{{pid, owner}}
		for len(pending) > 0 {
			current := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			row, exists := byPID[current.pid]
			if !exists || claimed[current.pid] {
				continue
			}
			if current.pid != pid {
				if _, separatelyOwned := explicit[current.pid]; separatelyOwned {
					continue
				}
			}
			claimed[current.pid] = true
			identity := resourceProcessIdentity{row.PID, row.StartedAt}
			effective := current.owner
			if _, root := explicit[row.PID]; !root && effective.count && effective.workspace == "" {
				if previous, retained := m.assigned[identity]; retained && previous.retainsDetachedProcess() {
					effective = resourceProcessOwner{}
					if local[previous.workspace] {
						effective = previous
					}
				}
			}
			if effective.count {
				usage := c.ResourceUsage{Memory: row.Memory}
				if footprint != nil {
					usage.Memory = footprint(row)
				}
				if previous, ok := m.baseline.rows[identity]; usable && ok && previous.CPUMs != nil && row.CPUMs != nil && *row.CPUMs >= *previous.CPUMs {
					cpu := (*row.CPUMs - *previous.CPUMs) / (elapsed * 1000) * 100
					usage.CPU = &cpu
				}
				if effective.workspace == "" {
					sharedSum.add(usage)
					if row.PID == m.desktopPID {
						mainUsage.add(usage)
					} else {
						otherUsage.add(usage)
					}
				} else {
					workspaces[effective.workspace].add(usage)
					if group := sources[effective.source]; group != nil {
						group.add(usage)
					} else {
						group := &resourceSum{}
						group.add(usage)
						sources[effective.source] = group
					}
				}
				baseline.rows[identity] = row
				assigned[identity] = effective
			}
			for _, child := range children[row.PID] {
				pending = append(pending, pendingProcess{child, effective})
			}
		}
	}
	for pid, owner := range explicit {
		walk(pid, owner)
	}
	// A detached child can start descendants of its own. Start at the
	// retained identities first, to keep those descendants in the same group.
	for _, row := range byPID {
		if previous, retained := m.assigned[resourceProcessIdentity{row.PID, row.StartedAt}]; retained && previous.retainsDetachedProcess() && local[previous.workspace] {
			walk(row.PID, previous)
		}
	}

	snapshot.Shared = sharedSum.usage()
	snapshot.SharedGroups = append(snapshot.SharedGroups,
		c.ResourceUsageGroup{ID: "main", Kind: "main", ResourceUsage: mainUsage.usage()},
		c.ResourceUsageGroup{ID: "other", Kind: "other", ResourceUsage: otherUsage.usage()},
	)
	orderedSources := make([]*workspaceProcess, 0, len(sources))
	for source := range sources {
		orderedSources = append(orderedSources, source)
	}
	slices.SortFunc(orderedSources, func(a, b *workspaceProcess) int { return cmp.Compare(a.sequence, b.sequence) })
	byWorkspace := make(map[string][]c.ResourceUsageGroup)
	for _, source := range orderedSources {
		id := strconv.FormatUint(source.sequence, 10)
		if source.kind == "browser" {
			id = "browser"
		}
		byWorkspace[source.workspace] = append(byWorkspace[source.workspace], c.ResourceUsageGroup{
			ID: id, Kind: source.kind, Label: source.label, ResourceUsage: sources[source].usage(),
		})
	}
	var total resourceSum
	total.add(snapshot.Shared)
	for i := range snapshot.Workspaces {
		workspace := &snapshot.Workspaces[i]
		workspace.ResourceUsage = workspaces[workspace.WorkspaceID].usage()
		if groups := byWorkspace[workspace.WorkspaceID]; len(groups) > 0 {
			workspace.Sources = groups
		}
		total.add(workspace.ResourceUsage)
	}
	snapshot.Total = total.usage()
	m.baseline, m.assigned, m.pinned = baseline, assigned, pinned
	return snapshot
}

func attributeBrowserRenderers(explicit map[int]resourceProcessOwner, starts map[int]int64, workspaces map[string]*resourceSum, renderers []c.BrowserRendererUsage) {
	if len(starts) == 0 || len(renderers) == 0 {
		return
	}
	owners := make(map[int]string)
	for _, renderer := range renderers {
		pid := renderer.PID
		if _, owned := explicit[pid]; owned {
			continue
		}
		started := starts[pid]
		if started <= 0 || started != renderer.StartedAtUS {
			continue
		}
		workspace := renderer.WorkspaceID
		previous, exists := owners[pid]
		if workspaces[workspace] == nil || exists && previous != workspace {
			workspace = ""
		}
		owners[pid] = workspace
	}
	sources := make(map[string]*workspaceProcess)
	for pid, workspace := range owners {
		if workspace == "" {
			continue
		}
		source := sources[workspace]
		if source == nil {
			source = &workspaceProcess{workspace: workspace, kind: "browser"}
			sources[workspace] = source
		}
		explicit[pid] = resourceProcessOwner{workspace: workspace, source: source, count: true}
	}
}
