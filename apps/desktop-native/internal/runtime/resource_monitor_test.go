package runtime

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/processes"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

func resourceSample(pid, parent int, started string, cpu, memory float64) processes.Sample {
	return processes.Sample{PID: pid, ParentPID: parent, StartedAt: started, CPUMs: &cpu, Memory: &memory}
}

func requireResourceMetric(t *testing.T, metric string, actual *float64, expected float64) {
	t.Helper()
	if actual == nil {
		t.Fatalf("%s was unknown, want %v", metric, expected)
	}
	if *actual != expected {
		t.Fatalf("%s = %v, want %v", metric, *actual, expected)
	}
}

func TestResourceMonitorKeepsWorktreeProcessesOutOfSharedTotals(t *testing.T) {
	t.Parallel()
	remote := "remote"
	bindings := []c.ProjectHostBinding{{ID: remote, Host: c.ExecutionHost{Kind: "ssh"}}}
	projects := []c.ProjectWithWorktrees{{
		HostBindings: &bindings,
		Worktrees: []c.Worktree{
			{ID: "terminal"}, {ID: "chat"}, {ID: "remote", BindingID: &remote}, {ID: "empty"},
		},
	}}
	owners := NewWorktreeResources()
	retire := owners.observeProcess("terminal", "terminal", "Build shell", func() int { return 30 })
	defer owners.observeProcess("chat", "chat", "Analysis", func() int { return 40 })()
	// A remote PID that happens to match a locally sampled process cannot become a local Worktree root.
	defer owners.observeProcess("remote", "terminal", "", func() int { return 90 })()
	m := &ResourceMonitor{instance: "isolated", platform: "darwin", desktopPID: 10, runtimePID: 20}
	at := time.Now()
	rows := []processes.Sample{
		resourceSample(10, 1, "desktop", 0, 10),
		resourceSample(12, 10, "cef", 0, 15),
		resourceSample(20, 10, "runtime", 0, 20),
		resourceSample(30, 20, "pty", 0, 30),
		resourceSample(31, 30, "child", 0, 31),
		resourceSample(40, 30, "chat", 0, 40),
		resourceSample(41, 40, "child", 0, 41),
		resourceSample(41, 40, "duplicate", 0, 99),
		resourceSample(90, 20, "remote-transport", 0, 90),
		resourceSample(99, 1, "unrelated", 0, 99),
	}
	roots := owners.processRoots()
	first := m.summarize(at, rows, projects, roots, roots, nil, nil)
	if first.Status != c.ResourceUsageReady || first.Total.CPU != nil || first.MemoryMetric != "rss" {
		t.Fatalf("bad initial sampling state: %+v", first)
	}
	requireResourceMetric(t, "shared memory", first.Shared.Memory, 45)
	requireResourceMetric(t, "terminal memory", first.Worktrees[0].Memory, 61)
	requireResourceMetric(t, "chat memory", first.Worktrees[1].Memory, 81)
	requireResourceMetric(t, "remote memory", first.Worktrees[2].Memory, 0)
	requireResourceMetric(t, "empty worktree memory", first.Worktrees[3].Memory, 0)
	requireResourceMetric(t, "total memory", first.Total.Memory, 187)
	if len(first.Worktrees[0].Sources) != 1 || len(first.Worktrees[1].Sources) != 1 || len(first.Worktrees[2].Sources) != 0 {
		t.Fatalf("resource detail mixed local, nested, and remote owners: %+v", first.Worktrees)
	}
	if source := first.Worktrees[0].Sources[0]; source.Kind != "terminal" || source.Label != "Build shell" {
		t.Fatalf("worktree source lost its live terminal identity: %+v", source)
	}
	requireResourceMetric(t, "Worktree source memory", first.Worktrees[0].Sources[0].Memory, 61)
	requireResourceMetric(t, "desktop process memory", first.SharedGroups[0].Memory, 10)
	requireResourceMetric(t, "shared helpers and Runtime memory", first.SharedGroups[1].Memory, 35)

	rows[3] = resourceSample(30, 20, "reused", 90_000, 90)
	rows[4] = resourceSample(31, 1, "child", 12_500, 31)
	rows[6].Memory = nil
	rows = append(rows, resourceSample(32, 31, "detached-child", 0, 32))
	second := m.summarize(at.Add(5*time.Second), rows, projects, roots, roots, nil, nil)
	requireResourceMetric(t, "measured zero CPU", second.Shared.CPU, 0)
	requireResourceMetric(t, "detached child CPU", second.Worktrees[0].CPU, 250)
	requireResourceMetric(t, "total CPU", second.Total.CPU, 250)
	if second.Worktrees[0].Memory != nil || second.Total.Memory != nil {
		t.Fatalf("reused PID or unknown memory counted as measured: %+v", second)
	}

	retire()
	final := m.summarize(at.Add(10*time.Second), rows, projects, roots, owners.processRoots(), nil, nil)
	requireResourceMetric(t, "detached Worktree descendants", final.Worktrees[0].Memory, 63)
	requireResourceMetric(t, "shared memory after PTY exit", final.Shared.Memory, 45)
}

// Chats of several Worktrees share one Codex app-server. Its usage, with the
// commands and MCP servers it starts, belongs to Hearth as a whole: counting it
// in one Worktree would charge that Worktree for the others' work, and leaving
// it out would understate Hearth's total.
func TestResourceMonitorCountsASharedAppServerOnceOutsideWorktrees(t *testing.T) {
	t.Parallel()
	projects := []c.ProjectWithWorktrees{{Worktrees: []c.Worktree{{ID: "first"}, {ID: "second"}}}}
	owners := NewWorktreeResources()
	defer owners.observeProcess("", "chat", "Codex", func() int { return 50 })()
	m := &ResourceMonitor{instance: "isolated", platform: "darwin", desktopPID: 10, runtimePID: 20}
	rows := []processes.Sample{
		resourceSample(10, 1, "desktop", 0, 10),
		resourceSample(20, 10, "runtime", 0, 20),
		resourceSample(50, 20, "app-server", 0, 50),
		resourceSample(51, 50, "shell-command", 0, 51),
	}
	roots := owners.processRoots()
	at := time.Now()
	for round := range 2 {
		snapshot := m.summarize(at.Add(time.Duration(round)*5*time.Second), rows, projects, roots, roots, nil, nil)
		requireResourceMetric(t, "first Worktree memory", snapshot.Worktrees[0].Memory, 0)
		requireResourceMetric(t, "second Worktree memory", snapshot.Worktrees[1].Memory, 0)
		requireResourceMetric(t, "Hearth memory", snapshot.Shared.Memory, 131)
		requireResourceMetric(t, "total memory", snapshot.Total.Memory, 131)
		var group *c.ResourceUsageGroup
		for i := range snapshot.SharedGroups {
			if snapshot.SharedGroups[i].Label == "Codex" {
				group = &snapshot.SharedGroups[i]
			}
		}
		if group == nil {
			t.Fatalf("round %d: the shared app-server has no group: %+v", round, snapshot.SharedGroups)
		}
		requireResourceMetric(t, "app-server group memory", group.Memory, 101)
		requireResourceMetric(t, "other Hearth memory", snapshot.SharedGroups[1].Memory, 20)
	}
}

func TestResourceMonitorKeepsLastGoodValuesAndRebuildsCPUBaseline(t *testing.T) {
	t.Parallel()
	m := &ResourceMonitor{instance: "isolated", platform: "linux", runtimePID: 20, ctx: t.Context()}
	at := time.Now()
	m.now = func() time.Time { return at }
	m.roots = NewWorktreeResources().processRoots
	m.projects = func() ([]c.ProjectWithWorktrees, error) { return nil, nil }
	fail := true
	m.read = func(context.Context) ([]processes.Sample, error) {
		if fail {
			return nil, errors.New("sampling failed")
		}
		return []processes.Sample{resourceSample(20, 0, "runtime", 500, 100)}, nil
	}
	sample := func() c.ResourceUsageSnapshot {
		t.Helper()
		result, err := m.Snapshot(t.Context(), c.ResourceUsageRequest{})
		if err != nil {
			t.Fatal(err)
		}
		at = at.Add(5 * time.Second)
		return result
	}
	if snapshot := sample(); snapshot.Status != c.ResourceUsageUnavailable || snapshot.Total.Memory != nil {
		t.Fatalf("first failure appeared as measured: %+v", snapshot)
	}
	fail = false
	first := sample()
	requireResourceMetric(t, "Runtime without open worktrees", first.Total.Memory, 100)
	fail = true
	stale := sample()
	if stale.Status != c.ResourceUsageStale || stale.CollectedAt != first.CollectedAt {
		t.Fatalf("failure discarded or restamped the last snapshot: %+v", stale)
	}
	requireResourceMetric(t, "stale memory", stale.Total.Memory, 100)
	if len(stale.SharedGroups) != len(first.SharedGroups) {
		t.Fatalf("stale response discarded the detail needed by the resource tree: %+v", stale)
	}
	fail = false
	if snapshot := sample(); snapshot.Status != c.ResourceUsageReady || snapshot.Total.CPU != nil {
		t.Fatalf("recovery used an invalid CPU baseline: %+v", snapshot)
	}
	if snapshot := sample(); snapshot.Status != c.ResourceUsageReady || snapshot.Total.CPU == nil {
		t.Fatalf("recovery never established a valid CPU baseline: %+v", snapshot)
	}
}

func TestResourceMonitorSharesOneSweepAcrossWindows(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	release := make(chan struct{})
	var reads atomic.Int32
	m := &ResourceMonitor{
		ctx: t.Context(), platform: "windows", runtimePID: 20,
		now: time.Now, roots: NewWorktreeResources().processRoots,
		projects: func() ([]c.ProjectWithWorktrees, error) { return nil, nil },
		read: func(ctx context.Context) ([]processes.Sample, error) {
			if reads.Add(1) == 1 {
				close(started)
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return []processes.Sample{resourceSample(20, 0, "runtime", 0, 100)}, nil
			}
		},
	}
	waiter, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := make(chan error, 1)
	go func() {
		_, err := m.Snapshot(waiter, c.ResourceUsageRequest{})
		first <- err
	}()
	<-started
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("hidden window did not stop waiting: %v", err)
	}
	close(release)
	for range 2 {
		result, err := m.Snapshot(t.Context(), c.ResourceUsageRequest{})
		if err != nil || result.Status != c.ResourceUsageReady || result.MemoryMetric != "working-set" {
			t.Fatalf("another window lost the sample, result = %+v, err = %v", result, err)
		}
	}
	if count := reads.Load(); count != 1 {
		t.Fatalf("coalesced requests swept the host %d times", count)
	}
}

func TestResourceMonitorMovesBrowserRenderersBetweenWorktreeAndSharedTotals(t *testing.T) {
	t.Parallel()
	projects := []c.ProjectWithWorktrees{{Worktrees: []c.Worktree{{ID: "one"}, {ID: "two"}}}}
	firstRendererStart := int64(30_000)
	m := &ResourceMonitor{
		instance: "isolated", platform: "darwin", desktopPID: 10, runtimePID: 20,
		childStart: func(pid, _ int) int64 {
			if pid == 30 {
				return firstRendererStart
			}
			return int64(pid) * 1000
		},
	}
	at := time.Now()
	rows := []processes.Sample{
		resourceSample(10, 1, "desktop", 0, 10),
		resourceSample(20, 10, "runtime", 0, 20),
		resourceSample(30, 10, "renderer-1", 0, 30),
		resourceSample(31, 30, "renderer-child", 0, 31),
		resourceSample(40, 10, "renderer-2", 0, 40),
		resourceSample(50, 10, "gpu", 0, 50),
		resourceSample(99, 1, "other-app", 0, 99),
	}
	rows[2].Name, rows[4].Name, rows[5].Name, rows[6].Name = "hearth Helper", "hearth Helper (Renderer)", "hearth Helper", "hearth Helper"
	one := c.BrowserRendererUsage{PID: 30, StartedAtUS: 30_000, WorktreeID: "one"}
	two := c.BrowserRendererUsage{PID: 40, StartedAtUS: 40_000, WorktreeID: "two"}
	wrongOwner := c.BrowserRendererUsage{PID: 99, StartedAtUS: 99_000, WorktreeID: "two"}
	first := m.summarize(at, rows, projects, nil, nil, []c.BrowserRendererUsage{one, one, two, wrongOwner}, nil)
	requireResourceMetric(t, "total app memory", first.Total.Memory, 181)
	requireResourceMetric(t, "first Browser and descendants", first.Worktrees[0].Memory, 61)
	requireResourceMetric(t, "second Browser", first.Worktrees[1].Memory, 40)
	if len(first.SharedGroups) != 2 || first.SharedGroups[0].Kind != "main" || first.SharedGroups[1].Kind != "other" {
		t.Fatalf("Hearth buckets should include only the desktop and other app processes: %+v", first.SharedGroups)
	}
	requireResourceMetric(t, "Runtime and GPU remain shared", first.SharedGroups[1].Memory, 70)
	sources := first.Worktrees[0].Sources
	if len(sources) != 1 || sources[0].ID != "browser" {
		t.Fatalf("duplicates and child processes should share one Browser row: %+v", sources)
	}

	shared := one
	shared.WorktreeID = "two"
	second := m.summarize(at.Add(2*time.Second), rows, projects, nil, nil, []c.BrowserRendererUsage{one, shared, two}, nil)
	requireResourceMetric(t, "shared renderer and its descendants count once", second.SharedGroups[1].Memory, 131)
	requireResourceMetric(t, "removed exclusive ownership", second.Worktrees[0].Memory, 0)
	requireResourceMetric(t, "preserved other Worktree Browser", second.Worktrees[1].Memory, 40)
	requireResourceMetric(t, "unchanged total", second.Total.Memory, 181)

	stale := two
	stale.StartedAtUS--
	third := m.summarize(at.Add(4*time.Second), rows, projects, nil, nil, []c.BrowserRendererUsage{shared, stale}, nil)
	requireResourceMetric(t, "exclusive renderer after tab close", third.Worktrees[1].Memory, 61)
	requireResourceMetric(t, "stale PID belongs to shared instead of a former Worktree", third.SharedGroups[1].Memory, 110)
	fourth := m.summarize(at.Add(6*time.Second), rows, projects, nil, nil, nil, nil)
	requireResourceMetric(t, "renderer memory after last Browser closes", fourth.Worktrees[1].Memory, 0)
	requireResourceMetric(t, "unclaimed live CEF remains in the app total", fourth.Total.Memory, 181)

	firstRendererStart++
	cpu := 500.0
	rows[2].CPUMs = &cpu
	reused := m.summarize(at.Add(8*time.Second), rows, projects, nil, nil, []c.BrowserRendererUsage{one}, nil)
	requireResourceMetric(t, "a reused PID must not inherit its prior CPU baseline", reused.SharedGroups[1].CPU, 0)
	requireResourceMetric(t, "a reused PID must not inherit its prior Worktree", reused.Worktrees[0].Memory, 0)
}

func TestResourceMonitorSamplesChangedBrowserOwnersInsideCacheWindow(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		reads := 0
		m := &ResourceMonitor{
			ctx: t.Context(), platform: "darwin", desktopPID: 10, runtimePID: 20,
			now: time.Now, roots: NewWorktreeResources().processRoots,
			projects: func() ([]c.ProjectWithWorktrees, error) {
				return []c.ProjectWithWorktrees{{Worktrees: []c.Worktree{{ID: "one"}, {ID: "two"}}}}, nil
			},
			childStart: func(int, int) int64 { return 30_000 },
			read: func(context.Context) ([]processes.Sample, error) {
				reads++
				if reads == 1 {
					<-release
				}
				renderer := resourceSample(30, 10, "renderer", 0, 30)
				renderer.Name = "hearth Helper (Renderer)"
				return []processes.Sample{
					resourceSample(10, 1, "desktop", 0, 10),
					resourceSample(20, 10, "runtime", 0, 20),
					renderer,
				}, nil
			},
		}
		snapshot := func(claims ...c.BrowserRendererUsage) c.ResourceUsageSnapshot {
			result, err := m.Snapshot(t.Context(), c.ResourceUsageRequest{BrowserRenderers: claims})
			if err != nil {
				t.Error(err)
			}
			return result
		}
		one := c.BrowserRendererUsage{PID: 30, StartedAtUS: 30_000, WorktreeID: "one"}
		two := one
		two.WorktreeID = "two"
		first, second := make(chan c.ResourceUsageSnapshot, 1), make(chan c.ResourceUsageSnapshot, 1)
		go func() { first <- snapshot(one) }()
		synctest.Wait()
		go func() { second <- snapshot(two, one) }()
		synctest.Wait()
		close(release)

		exclusive, shared := <-first, <-second
		requireResourceMetric(t, "exclusive in-flight Worktree memory", exclusive.Worktrees[0].Memory, 30)
		requireResourceMetric(t, "shared renderer is removed from Worktree memory", shared.Worktrees[0].Memory, 0)
		requireResourceMetric(t, "shared renderer stays in the application total", shared.Shared.Memory, 60)
		reordered := snapshot(one, two, one)
		if reordered.CollectedAt != shared.CollectedAt {
			t.Fatal("the same claims should reuse the snapshot even when reordered and repeated")
		}
		closed := snapshot()
		requireResourceMetric(t, "closed Browser removed from Worktree", closed.Worktrees[0].Memory, 0)
		if closed.CollectedAt == shared.CollectedAt || reads != 3 {
			t.Fatalf("changed ownership used the one-second cache, sweeps = %d", reads)
		}
	})
}

func TestResourceMonitorRejectsPreSleepCacheWhenMonotonicTimeStalls(t *testing.T) {
	t.Parallel()
	if !resourceCacheFresh(200*time.Millisecond, 200*time.Millisecond) {
		t.Fatal("matching recent clocks should reuse a shared sample")
	}
	if resourceCacheFresh(200*time.Millisecond, 8*time.Hour) {
		t.Fatal("the first request after sleep could present pre-sleep data as ready")
	}
	if resourceCacheFresh(200*time.Millisecond, -time.Minute) {
		t.Fatal("a wall-clock rollback could present an older sample as ready")
	}
}

func TestResourceMonitorNeverMixesRSSAndFootprint(t *testing.T) {
	t.Parallel()
	m := &ResourceMonitor{platform: "darwin", desktopPID: 10, runtimePID: 20}
	rows := []processes.Sample{
		resourceSample(10, 1, "desktop", 0, 10),
		resourceSample(20, 10, "runtime", 0, 20),
		resourceSample(30, 1, "unrelated", 0, 30),
	}
	at := time.Now()
	snapshot := m.summarize(at, rows, nil, nil, nil, nil, func(row processes.Sample) *float64 {
		switch row.PID {
		case 10:
			bytes := float64(100)
			return &bytes
		case 20:
			return nil
		default:
			t.Fatalf("requested footprint for an unowned PID %d", row.PID)
			return nil
		}
	})
	if snapshot.MemoryMetric != "physical-footprint" || snapshot.Total.Memory != nil || snapshot.SharedGroups[1].Memory != nil {
		t.Fatalf("unreadable footprint was filled with a different metric: %+v", snapshot)
	}
	requireResourceMetric(t, "readable main footprint", snapshot.SharedGroups[0].Memory, 100)

	fallback := m.summarize(at.Add(2*time.Second), rows, nil, nil, nil, nil, nil)
	if fallback.MemoryMetric != "rss" {
		t.Fatalf("footprint fallback claimed a different metric: %+v", fallback)
	}
	requireResourceMetric(t, "entire RSS fallback", fallback.Total.Memory, 30)
}

func TestPortableRendererOwnershipFollowsTheDesktopCEFHost(t *testing.T) {
	m := &ResourceMonitor{platform: "windows", desktopPID: 10, runtimePID: 20}
	rows := []processes.Sample{
		resourceSample(10, 1, "desktop", 0, 10),
		resourceSample(20, 10, "runtime", 0, 20),
		resourceSample(21, 10, "host", 0, 21),
		resourceSample(22, 21, "intermediate", 0, 22),
		resourceSample(30, 22, "renderer", 0, 30),
		resourceSample(40, 1, "unrelated", 0, 40),
	}
	rows[2].Name = "hearth-cef.exe"
	rows[4].RendererToken, rows[5].RendererToken = "instance.1", "instance.1"
	projects := []c.ProjectWithWorktrees{{Worktrees: []c.Worktree{{ID: "one"}, {ID: "two"}}}}
	claims := []c.BrowserRendererUsage{{RendererToken: "instance.1", WorktreeID: "one"}}
	at := time.Now()
	usage := m.summarize(at, rows, projects, nil, nil, claims, nil)
	requireResourceMetric(t, "only the owned renderer counts", usage.Worktrees[0].Memory, 30)
	claims = append(claims, c.BrowserRendererUsage{RendererToken: "instance.1", WorktreeID: "two"})
	usage = m.summarize(at.Add(time.Second), rows, projects, nil, nil, claims, nil)
	requireResourceMetric(t, "multi-worktree renderer leaves the first worktree", usage.Worktrees[0].Memory, 0)
	requireResourceMetric(t, "multi-worktree renderer counted once in shared", usage.SharedGroups[1].Memory, 93)
	rows[4].RendererToken = "instance.2"
	usage = m.summarize(at.Add(2*time.Second), rows, projects, nil, nil, claims[:1], nil)
	requireResourceMetric(t, "reused PID cannot inherit the former renderer claim", usage.Worktrees[0].Memory, 0)
}
