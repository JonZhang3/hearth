package main

import (
	"fmt"
	"path"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type downloadList struct {
	tasks   []*downloadTask
	open    bool
	popover u.MorphPopoverState
	list    n.ListState
}

type downloadMeter struct {
	active, indeterminate bool
	percent               int
}

func (v *downloadList) meter() downloadMeter {
	var meter downloadMeter
	var written, total float64
	for _, task := range v.tasks {
		if task.cancel == nil {
			continue
		}
		meter.active = true
		meter.indeterminate = meter.indeterminate || task.progress.phase == downloadConnecting
		written += float64(task.progress.written)
		total += float64(task.progress.total)
	}
	if total > 0 {
		meter.percent = int(written / total * 100)
	}
	return meter
}

func (d *desktop) downloadStatusButton(ctx *n.Context) {
	v, t, tr := &d.downloads, d.theme, d.tr
	if len(v.tasks) == 0 {
		return
	}
	meter := v.meter()
	label := tr.DownloadsTitle()
	if meter.indeterminate {
		label += ", " + tr.DownloadsConnecting()
	} else if meter.active {
		label += fmt.Sprintf(", %d%%", meter.percent)
	}
	reduceMotion := ctx.Preferences().ReduceMotion
	button := t.Button(ctx.Key("trigger"), u.ButtonOptions{
		Label: label, Size: "icon-sm", Variant: u.ButtonGhost, MutedForeground: true,
		Expanded: v.open, Popup: n.PopupDialog,
		Children: func() {
			n.Box(ctx).Size(20, 20).Center().AccessHidden(true).Draw(func(p *n.Painter, r n.Rect) {
				cx, cy := r.X+r.W/2, r.Y+r.H/2
				circle := new(n.Path).Circle(cx, cy, 8).Cap(n.RoundCap)
				p.StrokePath(circle, 1.5, t.Tokens.Color("muted-foreground"))
				if !meter.active {
					return
				}
				angle, fraction := float32(-90), float32(meter.percent)/100
				if meter.indeterminate {
					fraction = .25
					if !reduceMotion {
						p.AnimationFrameRate(30)
						angle += float32(time.Now().UnixMilli()%1200) * .3
					}
				}
				if fraction > 0 {
					p.Transform(n.Rotation(angle), cx, cy, func() {
						p.StrokePath(circle.Trim(0, fraction), 1.5, t.Tokens.Color("primary"))
					})
				}
			}).Children(func() {
				n.Icon(ctx, icons.Get("ArrowDown01Icon", false)).Size(11, 11).AccessHidden(true)
			})
		},
	}).Shrink(0)
	t.TooltipWithOptions(ctx, button, tr.DownloadsTitle(), u.TooltipOptions{Side: n.AnchorTop})
	if button.Clicked() {
		v.open = !v.open
	}
	width, height := ctx.Size()
	t.MorphPopover(ctx.Key("popover"), &v.popover, button, &v.open, min(380, max(1, width-24)), tr.DownloadsTitle(), func() {
		d.downloadPanel(ctx.Key("panel"), min(340, max(76, height*.55)))
	}, u.MorphPopoverOptions{Radius: u.RadiusXL, CollisionPadding: 8, Above: true, AlignEnd: true, Unpadded: true})
}

func (d *desktop) downloadPanel(ctx *n.Context, height float32) {
	v, t, tr := &d.downloads, d.theme, d.tr
	hasFinished := slices.ContainsFunc(v.tasks, func(task *downloadTask) bool { return task.cancel == nil })
	n.Column(ctx).FillWidth().MinWidth(0).Children(func() {
		n.Row(ctx.Key("header")).FillWidth().MinHeight(44).PaddingX(12).Gap(8).AlignItems(n.Center).Children(func() {
			n.Text(ctx, tr.DownloadsTitle()).FontWeight(600).Grow(1).MinWidth(0).SingleLine()
			if hasFinished && t.Button(ctx.Key("clear"), u.ButtonOptions{Label: tr.DownloadsClearFinished(), Size: "sm", Variant: u.ButtonGhost}).Clicked() {
				v.tasks = slices.DeleteFunc(v.tasks, func(task *downloadTask) bool { return task.cancel == nil })
				d.downloadsChanged()
				return
			}
		})
		rows := make([]*downloadTask, 0, len(v.tasks))
		for _, task := range v.tasks {
			if task.cancel != nil {
				rows = append(rows, task)
			}
		}
		for _, task := range v.tasks {
			if task.cancel == nil {
				rows = append(rows, task)
			}
		}
		const rowHeight = float32(78)
		if len(rows) > 0 {
			n.List(ctx.Key("list"), &v.list, len(rows)).FillWidth().Height(min(height, rowHeight*float32(len(rows)))).
				PaddingX(6).ItemKey(func(i int) any { return rows[i].id }).Rows(func(row n.ListRow) {
				d.downloadRow(row.Context, rows[row.Index], rowHeight)
			})
		}
	})
}

func (d *desktop) downloadRow(ctx *n.Context, task *downloadTask, height float32) {
	t, tr := d.theme, d.tr
	status, detail := tr.DownloadsConnecting(), ""
	var progress *float64
	switch task.progress.phase {
	case downloadTransferring:
		status = tr.DownloadsInProgress()
		percent := float64(0)
		if task.progress.total > 0 {
			percent = float64(task.progress.written) / float64(task.progress.total) * 100
		}
		progress = &percent
		detail = fmt.Sprintf("%s / %s · %.0f%%", formatTransferBytes(float64(task.progress.written)), formatTransferBytes(float64(task.progress.total)), percent)
	case downloadSaving:
		status = tr.DownloadsSaving()
		percent := float64(100)
		progress = &percent
	case downloadComplete:
		status, detail = tr.DownloadsCompleted(), formatTransferBytes(float64(task.progress.total))
	case downloadFailed:
		status, detail = tr.DownloadsFailed(), task.err.Error()
	}
	if task.stopping && task.cancel != nil {
		status = tr.DownloadsCanceling()
	}
	if detail != "" {
		status += " · " + detail
	}

	n.Row(ctx).Height(height).FillWidth().Padding(9, 8).Gap(8).AlignItems(n.Center).Children(func() {
		n.Column(ctx.Key("body")).Grow(1).MinWidth(0).Gap(3).Children(func() {
			title := path.Base(task.relativePath)
			n.Text(ctx, title).FillWidth().MinWidth(0).SingleLine().FontWeight(500)
			n.Text(ctx, task.source).FillWidth().MinWidth(0).SingleLine().FontSize(t.SmallFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			tone := "muted-foreground"
			if task.progress.phase == downloadFailed {
				tone = "destructive"
			}
			statusText := n.Text(ctx.Key("status"), status).FillWidth().MinWidth(0).SingleLine().FontSize(t.SmallFontSize()).TextColor(t.Tokens.Color(tone))
			if task.progress.phase == downloadFailed {
				t.Tooltip(ctx, statusText, status)
			}
			if task.cancel != nil {
				t.Progress(ctx.Key("progress"), progress, title)
			}
		})
		if task.cancel != nil {
			if d.downloadRowButton(ctx.Key("cancel"), tr.CommonCancel(), "Cancel01Icon", task.stopping) {
				d.stopDownload(task)
				ctx.Invalidate()
			}
			return
		}
		if task.progress.phase == downloadFailed {
			if d.downloadRowButton(ctx.Key("retry"), tr.DownloadsRetry(), "ReloadIcon", false) {
				d.chooseDownloadDestination(task.worktree, task.relativePath, task)
			}
		} else if d.downloadRowButton(ctx.Key("reveal"), tr.DownloadsShowInFolder(), "FolderViewIcon", false) {
			mygo.Shell.ShowItemInFolder(task.target.path)
		}
		if d.downloadRowButton(ctx.Key("remove"), tr.DownloadsRemove(), "Cancel01Icon", false) {
			d.removeDownload(task)
			d.downloadsChanged()
		}
	})
}

func (d *desktop) downloadRowButton(ctx *n.Context, label, icon string, disabled bool) bool {
	t := d.theme
	button := t.Button(ctx, u.ButtonOptions{Label: label, Size: "icon-sm", Variant: u.ButtonGhost, Disabled: disabled, Children: func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(14, 14).AccessHidden(true)
	}})
	return t.Tooltip(ctx, button, label).Clicked()
}
