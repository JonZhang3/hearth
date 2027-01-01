package runtime

import (
	"cmp"
	"context"
	"maps"
	"math"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/processes"
)

type resourceSampleRequest struct {
	done      chan struct{}
	renderers []c.BrowserRendererUsage
	// services looks for services started since the last sweep.
	services bool
	snapshot c.ResourceUsageSnapshot
}

// answers reports whether the sample also serves a request for input.
func (r *resourceSampleRequest) answers(renderers []c.BrowserRendererUsage, services bool) bool {
	return slices.Equal(renderers, r.renderers) && (r.services || !services)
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
	worktree string
	source   *worktreeProcess
	count    bool
}

func (o resourceProcessOwner) retainsDetachedProcess() bool {
	// Browser ownership is determined from current frame associations only.
	return o.source != nil && o.source.kind != "browser"
}

// ResourceMonitor samples only on demand. The Runtime owns the sweep, so a
// canceled window request cannot cancel a sample another window is waiting for.
type ResourceMonitor struct {
	ctx                context.Context
	cancel             context.CancelFunc
	instance, platform string
	desktop            *DesktopProcess
	runtimePID         int
	read               func(context.Context) ([]processes.Sample, error)
	beginFootprint     func() func(processes.Sample) *float64
	projects           func() ([]c.ProjectWithWorktrees, error)
	roots              func() map[int]*worktreeProcess
	// services are the commands Chats' agents started that listen. It looks
	// for new ones when sweep is set.
	services func(ctx context.Context, sweep bool) map[int]*worktreeProcess
	// chatTitle reads a Chat's current title.
	chatTitle func(thread string) string
	// command names what a process runs, by its arguments.
	command         func(pid int) string
	childStart      func(pid, parent int) int64
	now             func() time.Time
	mu              sync.Mutex
	pending         *resourceSampleRequest
	latest          c.ResourceUsageSnapshot
	latestRenderers []c.BrowserRendererUsage
	latestServices  bool
	attempted       time.Time
	baseline        resourceBaseline
	assigned        map[resourceProcessIdentity]resourceProcessOwner
	pinned          map[*worktreeProcess]resourceProcessIdentity
}

// NewResourceMonitor binds sampling to one local Runtime instance.
func NewResourceMonitor(ctx context.Context, instance string, desktop *DesktopProcess, storage *SQLiteStorage, resources *WorktreeResources) *ResourceMonitor {
	ctx, cancel := context.WithCancel(ctx)
	return &ResourceMonitor{
		ctx: ctx, cancel: cancel, instance: instance, platform: goruntime.GOOS,
		desktop: desktop, runtimePID: os.Getpid(), read: processes.Read,
		projects: storage.ListProjects, roots: resources.processRoots, now: time.Now,
		childStart: processes.ChildStartMicros, beginFootprint: processes.BeginFootprintSweep,
		chatTitle: storage.chatTitle, command: commandName,
	}
}

// AttachServices shows the services Chats started apart from the Chats. Call
// it before the first sample.
func (m *ResourceMonitor) AttachServices(web *WebServerMonitor) { m.services = web.knownServices }

// commandName names the command pid runs, or nothing once it ended.
func commandName(pid int) string {
	table, _ := processTable()
	for _, row := range table {
		if row.pid == pid {
			return taskName(row)
		}
	}
	return ""
}

// detached owns what keeps running after the process that started it ended.
// What a Chat's agent left running is a source of its own, named after its
// command; it outlives the agent, so it is not the agent's usage. Anything else
// stays with the Terminal or command it came from.
func (m *ResourceMonitor) detached(row processes.Sample, previous resourceProcessOwner) resourceProcessOwner {
	if kind := previous.source.kind; kind != "chat" && kind != "service" {
		return previous
	}
	id := serviceProcess{row.PID, processStartMicros(row.PID)}.id()
	if previous.source.service == id {
		return previous
	}
	name := row.Name
	if m.command != nil {
		name = cmp.Or(m.command(row.PID), name)
	}
	previous.source = &worktreeProcess{worktree: previous.worktree, kind: "service", label: name, service: id}
	return previous
}

// sourceLabel names a source, a Chat by the title it has now.
func (m *ResourceMonitor) sourceLabel(source *worktreeProcess) string {
	if source.thread != "" && m.chatTitle != nil {
		return cmp.Or(m.chatTitle(source.thread), source.label)
	}
	return source.label
}

// compareSources orders sources as they started, services last.
func compareSources(a, b *worktreeProcess) int {
	if (a.service == "") != (b.service == "") {
		if a.service == "" {
			return -1
		}
		return 1
	}
	return cmp.Or(cmp.Compare(a.sequence, b.sequence), cmp.Compare(a.label, b.label), cmp.Compare(a.service, b.service))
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
			if slices.Equal(renderers, m.latestRenderers) && (m.latestServices || !input.Services) && recentResourceAttempt(now, m.attempted) {
				snapshot := m.latest
				m.mu.Unlock()
				return snapshot, nil
			}
			m.attempted = now
			pending = &resourceSampleRequest{done: make(chan struct{}), renderers: renderers, services: input.Services}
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
			if pending.answers(renderers, input.Services) {
				return pending.snapshot, nil
			}
			// Serialize sweeps because CPU baselines and process assignments
			// belong to the monitor. A different ownership set needs its own sweep.
		}
	}
}

func (m *ResourceMonitor) sample(pending *resourceSampleRequest) {
	snapshot := m.collect(pending.renderers, pending.services)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.latest, m.latestRenderers, m.latestServices = snapshot, pending.renderers, pending.services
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
		Worktrees: []c.WorktreeResourceSummary{}, SharedGroups: []c.ResourceUsageGroup{},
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

func (m *ResourceMonitor) collect(renderers []c.BrowserRendererUsage, sweep bool) c.ResourceUsageSnapshot {
	switch m.platform {
	case "darwin", "linux", "windows":
	default:
		return m.empty(c.ResourceUsageUnsupported)
	}
	var services map[int]*worktreeProcess
	if m.services != nil {
		services = m.services(m.ctx, sweep)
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
	return m.summarize(at, rows, projects, before, m.roots(), services, renderers, footprint)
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

func (m *ResourceMonitor) summarize(at time.Time, rows []processes.Sample, projects []c.ProjectWithWorktrees, before, after, services map[int]*worktreeProcess, renderers []c.BrowserRendererUsage, footprint func(processes.Sample) *float64) c.ResourceUsageSnapshot {
	snapshot := m.empty(c.ResourceUsageReady)
	if footprint != nil {
		snapshot.MemoryMetric = "physical-footprint"
	}
	stamp := at.UnixMilli()
	snapshot.CollectedAt = &stamp
	worktrees := make(map[string]*resourceSum)
	local := make(map[string]bool)
	for _, project := range projects {
		localBindings := map[string]bool{}
		if project.HostBindings != nil {
			for _, binding := range *project.HostBindings {
				localBindings[binding.ID] = binding.Host.Kind == "local"
			}
		}
		for _, worktree := range project.Worktrees {
			worktrees[worktree.ID] = &resourceSum{}
			local[worktree.ID] = worktree.BindingID == nil || localBindings[*worktree.BindingID]
			name := filepath.Base(worktree.Path)
			if worktree.Branch != nil && *worktree.Branch != "" {
				name = *worktree.Branch
			}
			if worktree.DisplayName != nil && *worktree.DisplayName != nil && **worktree.DisplayName != "" {
				name = **worktree.DisplayName
			}
			snapshot.Worktrees = append(snapshot.Worktrees, c.WorktreeResourceSummary{
				WorktreeID: worktree.ID, WorktreeName: name, ProjectID: project.Project.ID,
				ProjectName: project.Project.Name, Sources: []c.ResourceUsageGroup{},
			})
		}
	}

	desktopPID := m.desktop.PID()
	byPID := make(map[int]processes.Sample, len(rows))
	children := make(map[int][]int)
	browserStarts := make(map[int]int64)
	for _, row := range rows {
		if _, duplicate := byPID[row.PID]; duplicate {
			continue
		}
		if desktopPID > 0 && row.ParentPID == desktopPID && m.childStart != nil &&
			strings.HasPrefix(strings.ToLower(row.Name), "hearth helper") {
			if started := m.childStart(row.PID, desktopPID); started > 0 {
				// ps reports lstart to the second. The kernel identity also
				// keeps the CPU baseline correct when a renderer PID is reused.
				browserStarts[row.PID] = started
				row.StartedAt = strconv.FormatInt(started, 10)
			}
		}
		byPID[row.PID] = row
		children[row.ParentPID] = append(children[row.ParentPID], row.PID)
	}
	_, found := byPID[m.runtimePID]
	if !found {
		return m.failed(renderers)
	}

	shared := resourceProcessOwner{count: true}
	explicit := map[int]resourceProcessOwner{m.runtimePID: shared}
	if desktopPID > 0 {
		// A desktop that has just quit is no longer part of Hearth's usage.
		if _, ok := byPID[desktopPID]; ok {
			explicit[desktopPID] = shared
		}
	}
	pinned := make(map[*worktreeProcess]resourceProcessIdentity, len(after))
	for pid, owner := range after {
		// A shared registration counts toward Hearth's own usage.
		sharedSource := owner.worktree == ""
		sum, active := worktrees[owner.worktree], sharedSource || local[owner.worktree]
		if sum == nil {
			sum = &resourceSum{}
		}
		row, exists := byPID[pid]
		identity := resourceProcessIdentity{pid, row.StartedAt}
		previous, known := m.pinned[owner]
		if known {
			pinned[owner] = previous
		}
		switch {
		case !active, before[pid] != owner, known && previous != identity:
			// A removed Worktree, changing registration, or reused PID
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
			explicit[pid] = resourceProcessOwner{worktree: owner.worktree, source: owner, count: true}
		}
	}
	// Avoid attributing the just-retired root from this sweep to Runtime.
	for pid := range before {
		if _, active := after[pid]; !active {
			explicit[pid] = resourceProcessOwner{}
		}
	}
	for pid, service := range services {
		_, exists := byPID[pid]
		if _, owned := explicit[pid]; exists && !owned && local[service.worktree] {
			explicit[pid] = resourceProcessOwner{worktree: service.worktree, source: service, count: true}
		}
	}
	portable := m.portableRendererPIDs(byPID, children, renderers)
	attributeBrowserRenderers(explicit, browserStarts, portable, worktrees, renderers)

	elapsed := at.Sub(m.baseline.at).Seconds()
	wallElapsed := float64(at.UnixMilli()-m.baseline.at.UnixMilli()) / 1000
	usable := elapsed >= .25 && elapsed <= 15 && math.Abs(wallElapsed-elapsed) < 2
	baseline := resourceBaseline{at: at, rows: make(map[resourceProcessIdentity]processes.Sample, len(rows))}
	assigned := make(map[resourceProcessIdentity]resourceProcessOwner)
	claimed := make(map[int]bool)
	var sharedSum resourceSum
	var mainUsage, otherUsage resourceSum
	sources := make(map[*worktreeProcess]*resourceSum)
	sharedSources := make(map[*worktreeProcess]*resourceSum)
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
			if _, root := explicit[row.PID]; !root && effective.count && effective.worktree == "" && effective.source == nil {
				if previous, retained := m.assigned[identity]; retained && previous.retainsDetachedProcess() {
					effective = resourceProcessOwner{}
					if local[previous.worktree] {
						effective = m.detached(row, previous)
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
				if effective.worktree == "" {
					sharedSum.add(usage)
					switch {
					case effective.source != nil:
						group := sharedSources[effective.source]
						if group == nil {
							group = &resourceSum{}
							sharedSources[effective.source] = group
						}
						group.add(usage)
					case row.PID == desktopPID:
						mainUsage.add(usage)
					default:
						otherUsage.add(usage)
					}
				} else {
					worktrees[effective.worktree].add(usage)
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
	retained := func(pid int) (resourceProcessOwner, bool) {
		row, exists := byPID[pid]
		previous, known := m.assigned[resourceProcessIdentity{row.PID, row.StartedAt}]
		return previous, exists && known && !claimed[pid] && previous.retainsDetachedProcess() && local[previous.worktree]
	}
	// serviceUnder finds the service a left-over process leads to.
	serviceUnder := func(pid int) (found resourceProcessOwner, ok bool) {
		seen := map[int]bool{}
		for queue := []int{pid}; len(queue) > 0; queue = queue[1:] {
			next := queue[0]
			if seen[next] {
				continue
			}
			seen[next] = true
			if owner := explicit[next]; owner.source != nil && owner.source.service != "" {
				if !ok || compareSources(owner.source, found.source) < 0 {
					found, ok = owner, true
				}
				continue
			}
			queue = append(queue, children[next]...)
		}
		return found, ok
	}
	for pid := range byPID {
		previous, ok := retained(pid)
		if !ok {
			continue
		}
		// Processes of one command share the source of its first process.
		for range 64 {
			parent, ok := retained(byPID[pid].ParentPID)
			if !ok || parent.source != previous.source {
				break
			}
			pid = byPID[pid].ParentPID
		}
		// The shell an agent ran the command in, whose environment macOS
		// hides, is part of the service it started.
		if kind := previous.source.kind; kind == "chat" || kind == "service" {
			if service, ok := serviceUnder(pid); ok {
				walk(pid, service)
				continue
			}
		}
		walk(pid, m.detached(byPID[pid], previous))
	}

	snapshot.Shared = sharedSum.usage()
	snapshot.SharedGroups = append(snapshot.SharedGroups,
		c.ResourceUsageGroup{ID: "main", Kind: "main", ResourceUsage: mainUsage.usage()},
		c.ResourceUsageGroup{ID: "other", Kind: "other", ResourceUsage: otherUsage.usage()},
	)
	orderedShared := slices.SortedFunc(maps.Keys(sharedSources), compareSources)
	for _, source := range orderedShared {
		snapshot.SharedGroups = append(snapshot.SharedGroups, c.ResourceUsageGroup{
			ID: source.groupID(), Kind: source.kind, Label: source.label, ResourceUsage: sharedSources[source].usage(),
		})
	}
	orderedSources := make([]*worktreeProcess, 0, len(sources))
	for source := range sources {
		orderedSources = append(orderedSources, source)
	}
	slices.SortFunc(orderedSources, compareSources)
	byWorktree := make(map[string][]c.ResourceUsageGroup)
	for _, source := range orderedSources {
		id := source.groupID()
		if source.kind == "browser" {
			id = "browser"
		}
		byWorktree[source.worktree] = append(byWorktree[source.worktree], c.ResourceUsageGroup{
			ID: id, Kind: source.kind, Label: m.sourceLabel(source), ResourceUsage: sources[source].usage(),
		})
	}
	var total resourceSum
	total.add(snapshot.Shared)
	for i := range snapshot.Worktrees {
		worktree := &snapshot.Worktrees[i]
		worktree.ResourceUsage = worktrees[worktree.WorktreeID].usage()
		if groups := byWorktree[worktree.WorktreeID]; len(groups) > 0 {
			worktree.Sources = groups
		}
		total.add(worktree.ResourceUsage)
	}
	snapshot.Total = total.usage()
	m.baseline, m.assigned, m.pinned = baseline, assigned, pinned
	return snapshot
}

func (m *ResourceMonitor) portableRendererPIDs(byPID map[int]processes.Sample, children map[int][]int, renderers []c.BrowserRendererUsage) map[string]int {
	portable := map[string]int{}
	desktopPID := m.desktop.PID()
	if desktopPID <= 0 || (m.platform != "linux" && m.platform != "windows") || len(renderers) == 0 {
		return nil
	}

	// Start at the CEF host owned by this desktop. Linux may insert one
	// or more zygotes between the host and its renderer.
	hostName := "hearth-cef"
	if m.platform == "windows" {
		hostName += ".exe"
	}
	var pending []int
	for _, pid := range children[desktopPID] {
		if strings.EqualFold(byPID[pid].Name, hostName) {
			pending = append(pending, children[pid]...)
		}
	}
	seen := map[int]bool{}
	for len(pending) > 0 {
		pid := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[pid] {
			continue
		}
		seen[pid] = true
		row := byPID[pid]
		token := row.RendererToken
		if m.platform == "linux" {
			token = processes.LinuxRendererToken(row)
		}
		if token != "" {
			if _, duplicate := portable[token]; duplicate {
				portable[token] = 0
			} else {
				portable[token] = pid
			}
		}
		pending = append(pending, children[pid]...)
	}
	return portable
}

func attributeBrowserRenderers(explicit map[int]resourceProcessOwner, starts map[int]int64, portable map[string]int, worktrees map[string]*resourceSum, renderers []c.BrowserRendererUsage) {
	if len(renderers) == 0 {
		return
	}
	owners := make(map[int]string)
	for _, renderer := range renderers {
		pid := renderer.PID
		if renderer.RendererToken != "" {
			pid = portable[renderer.RendererToken]
			if pid == 0 {
				continue
			}
		} else if starts[pid] <= 0 || starts[pid] != renderer.StartedAtUS {
			continue
		}
		if _, owned := explicit[pid]; owned {
			continue
		}
		worktree := renderer.WorktreeID
		previous, exists := owners[pid]
		if worktrees[worktree] == nil || exists && previous != worktree {
			worktree = ""
		}
		owners[pid] = worktree
	}
	sources := make(map[string]*worktreeProcess)
	for pid, worktree := range owners {
		if worktree == "" {
			continue
		}
		source := sources[worktree]
		if source == nil {
			source = &worktreeProcess{worktree: worktree, kind: "browser"}
			sources[worktree] = source
		}
		explicit[pid] = resourceProcessOwner{worktree: worktree, source: source, count: true}
	}
}
