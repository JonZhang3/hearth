package main

import (
	"errors"
	"testing"
	"time"

	b "github.com/JonZhang3/hearth/apps/desktop-native/internal/browser"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

func TestResourceUsageRejectsAnInvalidatedResponseAndMarksFailures(t *testing.T) {
	var view resourceUsageView
	stamp := int64(123)
	memory := float64(1 << 20)
	snapshot := c.ResourceUsageSnapshot{Status: c.ResourceUsageReady, CollectedAt: &stamp, Total: c.ResourceUsage{Memory: &memory}}

	old := view.generation
	view.interrupt()
	if view.acceptSnapshot(old, snapshot, nil) || view.snapshot.CollectedAt != nil {
		t.Fatal("a canceled poll repopulated the resource summary")
	}
	failure := errors.New("runtime disconnected")
	view.acceptSnapshot(view.generation, c.ResourceUsageSnapshot{}, failure)
	if view.snapshot.Status != c.ResourceUsageUnavailable || view.snapshot.Total.Memory != nil {
		t.Fatalf("initial failure appeared as measured: %+v", view.snapshot)
	}
	view.acceptSnapshot(view.generation, snapshot, nil)
	sampleTime := time.UnixMilli(stamp)
	if view.markStale(sampleTime.Add(5*time.Second)) || !view.markStale(sampleTime.Add(20*time.Second)) {
		t.Fatal("returning to the workbench did not distinguish recent and expired values")
	}
	if view.snapshot.Total.Memory != &memory {
		t.Fatal("showing an expired status lost the last good value")
	}
	view.acceptSnapshot(view.generation, snapshot, nil)
	view.acceptSnapshot(view.generation, c.ResourceUsageSnapshot{}, failure)
	if view.snapshot.Status != c.ResourceUsageStale || view.snapshot.CollectedAt != &stamp || view.snapshot.Total.Memory != &memory {
		t.Fatalf("failed refresh did not preserve the previous measurement: %+v", view.snapshot)
	}
}

func TestResourceUsageFormatsUnknownAndMeasuredValuesDistinctly(t *testing.T) {
	if got := formatResourceCPU(nil); got != "—" {
		t.Errorf("unknown CPU = %s", got)
	}
	if got := formatResourceMemory(nil); got != "—" {
		t.Errorf("unknown memory = %s", got)
	}
	cpu := float64(250.25)
	if got := formatResourceCPU(&cpu); got != "250.3%" {
		t.Errorf("multi-core CPU = %s", got)
	}
	for _, test := range []struct {
		value float64
		want  string
	}{
		{0, "0 KiB"},
		{512, "1 KiB"},
		{1024 * 1024, "1.0 MiB"},
		{1024 * 1024 * 1024, "1.00 GiB"},
	} {
		if got := formatResourceMemory(&test.value); got != test.want {
			t.Errorf("%v bytes = %s, want %s", test.value, got, test.want)
		}
	}
}

func TestResourceUsageKeepsBrowserOwnershipAcrossBackgroundTabs(t *testing.T) {
	first := &browserPage{page: &b.Page{}}
	second := &browserPage{page: &b.Page{}}
	d := &desktop{browser: browserWorkspace{pages: map[browserKey]*browserPage{
		{workspace: "work", tab: "terminal-browser"}: first,
		{workspace: "other", tab: "another-browser"}: second,
	}}}
	first.trackRendererFrame("work", b.Event{Kind: b.RendererFrameAttached, Text: "frame-a"})
	first.trackRendererFrame("work", b.Event{Kind: b.RendererFrameIdentified, Text: "frame-a\n1234567", A: 40})
	second.page = nil
	exclusive, complete := d.browserRendererUsage()
	if !complete || len(exclusive) != 1 {
		t.Fatalf("the initial Browser should own its renderer: %+v", exclusive)
	}
	second.page = &b.Page{}
	second.trackRendererFrame("other", b.Event{Kind: b.RendererFrameAttached, Text: "frame-b"})
	if claims, complete := d.browserRendererUsage(); complete || len(claims) != 0 {
		t.Fatalf("pending frame might share another Workspace's renderer: %+v", claims)
	}
	second.trackRendererFrame("other", b.Event{Kind: b.RendererFrameIdentified, Text: "frame-b\n1234567", A: 40})
	shared, complete := d.browserRendererUsage()
	if !complete || len(shared) != 2 {
		t.Fatalf("background Browser did not participate in shared PID ownership: %+v", shared)
	}
	if err := d.validateResourceUsageOwnership(exclusive, nil); !errors.Is(err, errBrowserRendererChanged) {
		t.Fatalf("accepted an exclusive snapshot after the renderer became shared: %v", err)
	}
	second.trackRendererFrame("other", b.Event{Kind: b.RendererFrameDetached, Text: "frame-b"})
	second.trackRendererFrame("other", b.Event{Kind: b.RendererFrameIdentified, Text: "frame-b\n1234567", A: 40})
	second.page = nil
	if claims, complete := d.browserRendererUsage(); !complete || len(claims) != 1 || claims[0].WorkspaceID != "work" {
		t.Fatalf("a late renderer response survived closing its guest: %+v", claims)
	}
	if err := d.validateResourceUsageOwnership(shared, nil); !errors.Is(err, errBrowserRendererChanged) {
		t.Fatalf("accepted a shared snapshot after closing the second Browser: %v", err)
	}
	if err := d.validateResourceUsageOwnership(exclusive, nil); err != nil {
		t.Fatalf("rejected a snapshot with the current exact owners: %v", err)
	}
}

func TestResourceRestartWaitsForFileOperations(t *testing.T) {
	var d desktop
	d.explorer.files = map[string]*fileView{"editor": {saving: true}}
	if !d.resourceActionsPending(resourceRestart) || d.resourceActionsPending(resourceTerminate) {
		t.Fatal("a single-file save must prevent restart without preventing terminal termination")
	}
	d.explorer.files["editor"].saving = false
	d.explorer.autoSave.busy = true
	if !d.resourceActionsPending(resourceRestart) {
		t.Fatal("restart admitted while Save All was still running")
	}
	d.explorer.autoSave.busy = false
	release := d.reserveExplorerMutation("work", "draft.md")
	if release == nil || !d.resourceActionsPending(resourceRestart) {
		t.Fatal("restart admitted while a path mutation was still reconciling")
	}
	release()
	if d.resourceActionsPending(resourceRestart) {
		t.Fatal("settled file operations should allow restart")
	}
	d.resourceUsage.action = resourceActionView{kind: resourceRestart, busy: true}
	if d.reserveExplorerMutation("work", "draft.md") != nil {
		t.Fatal("a file mutation was admitted while restarting")
	}
	file := &c.FileTab{WorkspaceID: "work", RelativePath: "draft.md"}
	view := &fileView{result: &c.FileReadResult{Kind: "text"}}
	if d.writeFile(file, view, c.FileDiskBaseline{}) {
		t.Fatal("a new file save was admitted while restarting")
	}
	d.saveAllFiles()
	if d.explorer.autoSave.busy {
		t.Fatal("Save All was admitted while restarting")
	}
}

func TestResourceRestartWaitsForGitResultsAndFollowupWrites(t *testing.T) {
	var d desktop
	workspace := &sourceWorkspace{id: "work"}
	finishCommit := d.beginSourceWrite(workspace)
	if finishCommit == nil || !d.resourceActionsPending(resourceRestart) || d.resourceActionsPending(resourceTerminate) {
		t.Fatal("a pending commit should block the restart and leave terminal termination available")
	}
	// The commit result clears per-Workspace busy state before its push
	// follow-up, while the overall operation still owns its completion.
	workspace.busy = false
	if !d.runtimeRestartWritesPending() {
		t.Fatal("the restart preflight passed before the commit result was delivered")
	}
	finishPush := d.beginSourceWrite(workspace)
	if finishPush == nil {
		t.Fatal("a completed commit could not start its follow-up push")
	}
	finishCommit()
	if !d.resourceActionsPending(resourceRestart) {
		t.Fatal("the restart could interrupt the follow-up push")
	}
	finishPush()
	if d.resourceActionsPending(resourceRestart) {
		t.Fatal("settled Git operations should allow restart")
	}

	d.resourceUsage.action = resourceActionView{kind: resourceRestart, busy: true}
	if d.runSourceAction(&sourceWorkspace{id: "other"}, "git.change", c.SourceControlRequest{Action: "stage-all"}, false, nil) {
		t.Fatal("a new Git write was admitted while restarting")
	}
}

func TestResourceRestartWaitsForProviderMaintenance(t *testing.T) {
	var d desktop
	d.sidebarProviders.updating = true
	if !d.resourceActionsPending(resourceRestart) || !d.runtimeRestartWritesPending() {
		t.Fatal("provider maintenance must prevent restart at confirmation and before stopping")
	}
	d.sidebarProviders.updating = false
	d.resourceUsage.action = resourceActionView{kind: resourceRestart, busy: true}
	d.maintainProviders(nil, "install", "")
	if d.sidebarProviders.updating {
		t.Fatal("provider installation was admitted during restart")
	}
}

func TestPendingBrowserOwnershipKeepsIndependentResourceMetrics(t *testing.T) {
	d := &desktop{browser: browserWorkspace{pages: map[browserKey]*browserPage{
		{workspace: "work", tab: "browser"}: {page: &b.Page{}},
	}}}
	metric := 1024.0
	measured := c.ResourceUsage{Memory: &metric}
	result := c.ResourceUsageSnapshot{
		Status: c.ResourceUsageReady, Total: measured, Shared: measured,
		SharedGroups: []c.ResourceUsageGroup{{Kind: "main", ResourceUsage: measured}, {Kind: "other", ResourceUsage: measured}},
		Workspaces: []c.WorkspaceResourceSummary{
			{WorkspaceID: "work", ResourceUsage: measured, Sources: []c.ResourceUsageGroup{{Kind: "terminal", ResourceUsage: measured}}},
			{WorkspaceID: "no-browser", ResourceUsage: measured, Sources: []c.ResourceUsageGroup{{Kind: "chat", ResourceUsage: measured}}},
		},
	}
	d.markBrowserUsageUnknown(&result)
	if result.Status != c.ResourceUsageReady || result.Total != measured || result.SharedGroups[0].ResourceUsage != measured ||
		result.Workspaces[0].Sources[0].ResourceUsage != measured || result.Workspaces[1].ResourceUsage != measured ||
		result.Workspaces[1].Sources[0].ResourceUsage != measured {
		t.Fatalf("pending Browser ownership suppressed measured resource usage: %+v", result)
	}
	browser := result.Workspaces[0].Sources[1]
	if result.Shared.Memory != nil || result.SharedGroups[1].Memory != nil ||
		result.Workspaces[0].Memory != nil || browser.Kind != "browser" || browser.Memory != nil {
		t.Fatalf("unverified Browser attribution was rendered as measured: %+v", result)
	}
}

func TestResourcePollDisplayKeepsVisibleChangesWhenTotalsMatch(t *testing.T) {
	beforeTime, afterTime := int64(1), int64(2)
	before := c.ResourceUsageSnapshot{Status: c.ResourceUsageReady, MemoryMetric: "rss", CollectedAt: &beforeTime}
	after := before
	after.CollectedAt = &afterTime
	if !sameResourceDisplay(before, after, true) {
		t.Fatal("a new timestamp alone changed the displayed snapshot")
	}
	after.MemoryMetric = "physical-footprint"
	if !sameResourceDisplay(before, after, false) || sameResourceDisplay(before, after, true) {
		t.Fatal("the detail view would miss a change to the memory unit")
	}
	after = before
	after.Workspaces = []c.WorkspaceResourceSummary{{WorkspaceID: "workspace", Sources: []c.ResourceUsageGroup{{ID: "browser"}}}}
	if !sameResourceDisplay(before, after, false) || sameResourceDisplay(before, after, true) {
		t.Fatal("the detail view would miss a change in process ownership")
	}
}
