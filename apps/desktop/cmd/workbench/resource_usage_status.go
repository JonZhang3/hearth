package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"os"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

const (
	resourcePollInterval         = 5 * time.Second
	resourceExpandedPollInterval = 2 * time.Second
)

var traceResourceFrames = os.Getenv("MYGO_FRAME_STATS") == "all"

var errBrowserRendererPending = errors.New("Browser renderer ownership is pending")
var errBrowserRendererChanged = errors.New("Browser renderer ownership changed during sampling")

type resourceUsageView struct {
	snapshot                    c.ResourceUsageSnapshot
	timer                       *time.Timer
	cancel                      context.CancelFunc
	dispose                     []func()
	generation                  uint64
	mounted, visible, suspended bool
	open                        bool
	popover                     u.MorphPopoverState
	projects, worktrees         map[string]*resourceDisclosure
	application                 resourceDisclosure
	worktree                    string
	action                      resourceActionView
	browserFallback             bool
	// ports are read only while the panel is open, apart from usage so that
	// finding them never delays a sample. portsCancel is set during a read.
	ports           c.ResourcePorts
	portsCancel     context.CancelFunc
	portsGeneration uint64
}

// clearPorts drops the ports and any read in flight: source IDs belong to one
// Runtime, and ports read before the panel closed may be gone.
func (v *resourceUsageView) clearPorts() {
	v.portsGeneration++
	v.ports = nil
	if v.portsCancel != nil {
		v.portsCancel()
		v.portsCancel = nil
	}
}

func (d *desktop) refreshResourcePorts() {
	v := &d.resourceUsage
	if !v.open || v.portsCancel != nil || d.client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	v.portsCancel = cancel
	generation := v.portsGeneration
	go func() {
		var ports c.ResourcePorts
		err := d.client.Request(ctx, "resources.ports", struct{}{}, &ports)
		cancel()
		mygo.RunOnMain(func() {
			if generation != v.portsGeneration {
				return
			}
			v.portsCancel = nil
			if err != nil || maps.EqualFunc(v.ports, ports, slices.Equal) {
				return
			}
			v.ports = ports
			if v.open {
				d.window.Invalidate()
			}
		})
	}()
}

func (v *resourceUsageView) pollInterval() time.Duration {
	if v.open {
		return resourceExpandedPollInterval
	}
	return resourcePollInterval
}

func (d *desktop) refreshResourceUsage() {
	d.resourceUsage.interrupt()
	d.pollResourceUsage()
}

func (d *desktop) mountResourceUsage() {
	v := &d.resourceUsage
	v.mounted = true
	changePower := func(suspended bool) func() {
		return func() {
			mygo.RunOnMain(func() {
				if v.mounted {
					wasVisible := v.visible
					v.suspended = suspended
					d.updateResourceUsageVisibility()
					if !suspended && wasVisible && v.visible {
						v.interrupt()
						d.markResourceUsageStale()
						d.pollResourceUsage()
					}
				}
			})
		}
	}
	v.dispose = []func(){
		d.window.OnShow(d.updateResourceUsageVisibility),
		d.window.OnHide(d.updateResourceUsageVisibility),
		d.window.OnMinimize(d.updateResourceUsageVisibility),
		d.window.OnRestore(d.updateResourceUsageVisibility),
		mygo.Power.OnSuspend(changePower(true)),
		mygo.Power.OnResume(changePower(false)),
	}
	d.updateResourceUsageVisibility()
}

func (d *desktop) stopResourceUsage() {
	v := &d.resourceUsage
	v.mounted, v.visible = false, false
	v.interrupt()
	for _, dispose := range v.dispose {
		dispose()
	}
	v.dispose = nil
}

func (v *resourceUsageView) interrupt() {
	v.generation++
	v.browserFallback = false
	if v.timer != nil {
		v.timer.Stop()
		v.timer = nil
	}
	if v.cancel != nil {
		v.cancel()
	}
}

func (d *desktop) updateResourceUsageVisibility() {
	v := &d.resourceUsage
	if !v.mounted || d.window == nil {
		return
	}
	visible := !v.suspended && !d.settings.open && d.window.IsVisible() && !d.window.IsMinimized()
	if visible == v.visible {
		return
	}
	v.visible = visible
	if !visible {
		v.interrupt()
		return
	}
	d.markResourceUsageStale()
	d.pollResourceUsage()
}

func (d *desktop) markResourceUsageStale() {
	if d.resourceUsage.markStale(time.Now()) {
		d.window.Invalidate()
	}
}

func (v *resourceUsageView) markStale(now time.Time) bool {
	if v.snapshot.Status != c.ResourceUsageReady || v.snapshot.CollectedAt == nil ||
		now.Sub(time.UnixMilli(*v.snapshot.CollectedAt)) <= 15*time.Second {
		return false
	}
	v.snapshot.Status = c.ResourceUsageStale
	return true
}

func (d *desktop) resetResourceUsage() {
	v := &d.resourceUsage
	v.snapshot = c.ResourceUsageSnapshot{}
	v.clearPorts()
	v.interrupt()
	d.pollResourceUsage()
}

func (d *desktop) pollResourceUsage() {
	v := &d.resourceUsage
	if !v.visible || v.cancel != nil {
		return
	}
	d.refreshResourcePorts()
	started := time.Now()
	generation := v.generation
	completePoll := func(snapshot c.ResourceUsageSnapshot, err error, resample bool) {
		v.cancel = nil
		if !v.visible {
			return
		}
		previous := v.snapshot
		if !v.acceptSnapshot(generation, snapshot, err) {
			d.pollResourceUsage()
			return
		}
		if !sameResourceDisplay(previous, v.snapshot, v.open) {
			if traceResourceFrames {
				log.Print("hearth: resource display changed")
			}
			d.window.Invalidate()
		}
		delay := max(250*time.Millisecond, v.pollInterval()-time.Since(started))
		if resample {
			delay = 250 * time.Millisecond
		}
		v.timer = time.AfterFunc(delay, func() {
			mygo.RunOnMain(func() {
				if generation == v.generation && v.visible {
					v.timer = nil
					d.pollResourceUsage()
				}
			})
		})
	}
	renderers, complete := d.browserRendererUsage()
	if !complete {
		d.refreshBrowserRendererUsage()
	}
	withOwnership := complete && !v.browserFallback
	v.browserFallback = false
	if !withOwnership {
		renderers = nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	v.cancel = cancel
	input := c.ResourceUsageRequest{BrowserRenderers: renderers, Services: v.open}
	go func() {
		var snapshot c.ResourceUsageSnapshot
		err := d.client.Request(ctx, "resources.getSnapshot", input, &snapshot)
		cancel()
		mygo.RunOnMain(func() {
			if !withOwnership {
				if err == nil {
					d.markBrowserUsageUnknown(&snapshot)
				}
				_, ready := d.browserRendererUsage()
				completePoll(snapshot, err, ready)
				return
			}
			err = d.validateResourceUsageOwnership(renderers, err)
			changed := errors.Is(err, errBrowserRendererChanged) || errors.Is(err, errBrowserRendererPending)
			if changed && generation == v.generation {
				// When frames keep changing during requests, the next poll
				// still publishes an ownership-independent sweep.
				v.browserFallback = true
			}
			completePoll(snapshot, err, changed)
		})
	}()
}

func (d *desktop) markBrowserUsageUnknown(snapshot *c.ResourceUsageSnapshot) {
	// A sweep without Browser claims still measures the total and other
	// sources. Shared subtotals overlap the unidentified renderer processes.
	snapshot.Shared = c.ResourceUsage{}
	for i := range snapshot.SharedGroups {
		if snapshot.SharedGroups[i].Kind == "other" {
			snapshot.SharedGroups[i].ResourceUsage = c.ResourceUsage{}
		}
	}
	browserWorktrees := make(map[string]bool)
	for key, page := range d.browser.pages {
		if page.page != nil {
			browserWorktrees[key.worktree] = true
		}
	}
	for i := range snapshot.Worktrees {
		worktree := &snapshot.Worktrees[i]
		if browserWorktrees[worktree.WorktreeID] {
			worktree.ResourceUsage = c.ResourceUsage{}
			worktree.Sources = append(worktree.Sources, c.ResourceUsageGroup{ID: "browser", Kind: "browser"})
		}
	}
}

func (d *desktop) validateResourceUsageOwnership(sampled []c.BrowserRendererUsage, err error) error {
	if err != nil {
		return err
	}
	current, complete := d.browserRendererUsage()
	if !complete {
		return errBrowserRendererPending
	}
	if !slices.Equal(sampled, current) {
		return errBrowserRendererChanged
	}
	return nil
}

func (v *resourceUsageView) acceptSnapshot(generation uint64, snapshot c.ResourceUsageSnapshot, err error) bool {
	if generation != v.generation {
		return false
	}
	if err == nil && snapshot.Status == c.ResourceUsageUnavailable &&
		snapshot.RuntimeInstanceID == v.snapshot.RuntimeInstanceID && v.snapshot.CollectedAt != nil {
		v.snapshot.Status = c.ResourceUsageStale
		return true
	}
	if err == nil {
		v.snapshot = snapshot
	} else if v.snapshot.CollectedAt != nil {
		v.snapshot.Status = c.ResourceUsageStale
	} else {
		v.snapshot.Status = c.ResourceUsageUnavailable
	}
	return true
}

// sameResourceDisplay compares what the current surface draws. The most
// recent timestamp and full snapshot are still retained for expansion and expiry.
func sameResourceDisplay(a, b c.ResourceUsageSnapshot, expanded bool) bool {
	if a.Status != b.Status || !sameResourceMetrics(a.Total, b.Total) {
		return false
	}
	if !expanded {
		return true
	}
	if a.MemoryMetric != b.MemoryMetric || (a.CollectedAt == nil) != (b.CollectedAt == nil) ||
		!sameResourceMetrics(a.Shared, b.Shared) || !slices.EqualFunc(a.SharedGroups, b.SharedGroups, sameResourceGroup) {
		return false
	}
	return slices.EqualFunc(a.Worktrees, b.Worktrees, func(a, b c.WorktreeResourceSummary) bool {
		return a.WorktreeID == b.WorktreeID && a.WorktreeName == b.WorktreeName &&
			a.ProjectID == b.ProjectID && a.ProjectName == b.ProjectName &&
			sameResourceMetrics(a.ResourceUsage, b.ResourceUsage) &&
			slices.EqualFunc(a.Sources, b.Sources, sameResourceGroup)
	})
}

func sameResourceGroup(a, b c.ResourceUsageGroup) bool {
	return a.ID == b.ID && a.Kind == b.Kind && a.Label == b.Label &&
		sameResourceMetrics(a.ResourceUsage, b.ResourceUsage)
}

func sameResourceMetrics(a, b c.ResourceUsage) bool {
	return formatResourceCPU(a.CPU) == formatResourceCPU(b.CPU) &&
		formatResourceMemory(a.Memory) == formatResourceMemory(b.Memory)
}

func formatResourceCPU(cpu *float64) string {
	if cpu == nil {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", math.Round(*cpu*10)/10)
}

func formatResourceMemory(bytes *float64) string {
	const kiB = 1024
	const miB = kiB * 1024
	const giB = miB * 1024
	switch {
	case bytes == nil:
		return "—"
	case *bytes < miB:
		return fmt.Sprintf("%.0f KiB", math.Round(*bytes/kiB))
	case *bytes < giB:
		return fmt.Sprintf("%.1f MiB", math.Round(*bytes*10/miB)/10)
	default:
		return fmt.Sprintf("%.2f GiB", math.Round(*bytes*100/giB)/100)
	}
}

// resourceMetricPending reports whether a missing value is still expected.
// Unavailable and unsupported sampling explain the gap in their status text,
// so their missing values stay as a dash instead of a perpetual skeleton.
func (d *desktop) resourceMetricPending(value *float64) bool {
	status := d.resourceUsage.snapshot.Status
	return value == nil && status != c.ResourceUsageUnavailable && status != c.ResourceUsageUnsupported
}

// resourceMetricText is the accessible text for a value, including pending ones.
func (d *desktop) resourceMetricText(value *float64, format func(*float64) string) string {
	if d.resourceMetricPending(value) {
		return d.tr.ResourcesLoading()
	}
	return format(value)
}

// resourceMetricValue shows a visual value or a text-sized skeleton.
func (d *desktop) resourceMetricValue(ctx *n.Context, value *float64, format func(*float64) string, width float32) n.Element {
	t := d.theme
	if d.resourceMetricPending(value) {
		return t.SkeletonRadius(ctx, u.RadiusXS).Width(width).Height(t.UIFontSize).Shrink(0)
	}
	return n.Text(ctx, format(value)).SingleLine()
}

func (d *desktop) resourceUsageSummary(ctx *n.Context) {
	v := &d.resourceUsage
	snapshot := v.snapshot
	t, tr := d.theme, d.tr
	cpu := d.resourceMetricText(snapshot.Total.CPU, formatResourceCPU)
	memory := d.resourceMetricText(snapshot.Total.Memory, formatResourceMemory)
	status := d.resourceUsageStatus()
	label := tr.ResourcesTitle() + ", CPU " + cpu + ", " + tr.ResourcesMemory() + " " + memory
	summary := t.Button(ctx.Key("summary"), u.ButtonOptions{
		Label: label, Size: "sm", Variant: u.ButtonGhost, MutedForeground: true, Expanded: v.open, Popup: n.PopupDialog,
		Children: func() {
			n.Icon(ctx, icons.Get("CpuIcon", false)).Size(14, 14).Shrink(0).AccessHidden(true)
			d.resourceMetricValue(ctx.Key("cpu"), snapshot.Total.CPU, formatResourceCPU, t.UIFontSize*2.5).AccessHidden(true)
			n.Text(ctx, "·").AccessHidden(true)
			d.resourceMetricValue(ctx.Key("memory"), snapshot.Total.Memory, formatResourceMemory, t.UIFontSize*4).AccessHidden(true)
			if status != "" && snapshot.Status != "" {
				n.Text(ctx, tr.ResourcesAttention()).TextColor(t.Tokens.Color("warning-foreground")).AccessHidden(true)
			}
		},
	}).Shrink(0).PaddingX(8).Gap(6).Description(status).FontFeatures("tnum").FontWeight(400)
	wasOpen := v.open
	if summary.Clicked() {
		if !v.open {
			v.projects, v.worktrees = nil, nil
			v.application = resourceDisclosure{open: true}
		}
		v.open = !v.open
	}
	width, height := ctx.Size()
	t.MorphPopover(ctx.Key("popover"), &v.popover, summary, &v.open, min(480, width-24), tr.ResourcesTitle(), func() {
		d.resourceUsagePanel(ctx.Key("panel"), min(560, height*.6))
	}, u.MorphPopoverOptions{Radius: u.RadiusXL, CollisionPadding: 8, Above: true, AlignEnd: true, Unpadded: true})
	if wasOpen != v.open {
		v.clearPorts()
		d.refreshResourceUsage()
	}
	d.resourceActionDialog(ctx.Key("resource-action"))
}

func (d *desktop) resourceUsageStatus() string {
	switch d.resourceUsage.snapshot.Status {
	case "":
		return d.tr.ResourcesLoading()
	case c.ResourceUsageStale:
		return d.tr.ResourcesStale()
	case c.ResourceUsageUnavailable:
		return d.tr.ResourcesUnavailable()
	case c.ResourceUsageUnsupported:
		return d.tr.ResourcesUnsupported()
	}
	return ""
}
