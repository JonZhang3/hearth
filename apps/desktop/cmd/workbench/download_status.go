package main

import (
	"fmt"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type downloadList struct {
	tasks []*downloadTask
	// The status bar lists Worktree downloads; the browser header lists the
	// downloads its pages start.
	files, browser downloadView
}

type downloadView struct {
	open    bool
	popover u.MorphPopoverState
	list    n.ListState
}

func (v *downloadList) view(browser bool) *downloadView {
	if browser {
		return &v.browser
	}
	return &v.files
}

func (v *downloadList) scoped(browser bool) []*downloadTask {
	var tasks []*downloadTask
	for _, task := range v.tasks {
		if (task.browser != nil) == browser {
			tasks = append(tasks, task)
		}
	}
	return tasks
}

type downloadMeter struct {
	active, indeterminate bool
	running, percent      int
}

func (v *downloadList) meter(browser bool) downloadMeter {
	var meter downloadMeter
	var written, total float64
	for _, task := range v.scoped(browser) {
		if task.cancel == nil {
			continue
		}
		meter.active = true
		meter.running++
		meter.indeterminate = meter.indeterminate || task.progress.phase == downloadConnecting ||
			task.progress.phase == downloadTransferring && task.progress.total <= 0
		written += float64(task.progress.written)
		total += float64(task.progress.total)
	}
	if total > 0 {
		meter.percent = int(written / total * 100)
	}
	return meter
}

// downloading reports any unfinished download, which keeps the desktop open.
func (v *downloadList) downloading() bool {
	return slices.ContainsFunc(v.tasks, func(task *downloadTask) bool { return task.cancel != nil })
}

func (d *desktop) downloadStatusButton(ctx *n.Context) {
	v, t, tr := &d.downloads, d.theme, d.tr
	if len(v.scoped(false)) == 0 {
		return
	}
	meter := v.meter(false)
	label := tr.DownloadsTransfers()
	if meter.indeterminate {
		label += ", " + tr.DownloadsConnecting()
	} else if meter.active {
		label += fmt.Sprintf(", %d%%", meter.percent)
	}
	button := t.Button(ctx.Key("trigger"), u.ButtonOptions{
		Label: label, Size: "icon-sm", Variant: u.ButtonGhost, MutedForeground: true,
		Expanded: v.files.open, Popup: n.PopupDialog,
		Children: func() { d.downloadRing(ctx, meter, 20, true, "ArrowDown01Icon", 11) },
	}).Shrink(0)
	t.TooltipWithOptions(ctx, button, tr.DownloadsTransfers(), u.TooltipOptions{Side: n.AnchorTop})
	d.downloadPopover(ctx, button, false, u.MorphPopoverOptions{Above: true})
}

// browserDownloadsButton shows the browser's downloads in its header. One
// running download shows its progress around the icon; several spin.
func (d *desktop) browserDownloadsButton(ctx *n.Context) {
	v, t, tr := &d.downloads, d.theme, d.tr
	if len(v.scoped(true)) == 0 {
		return
	}
	meter := v.meter(true)
	if meter.running > 1 {
		meter.indeterminate = true
	}
	label := tr.DownloadsTitle()
	if meter.active && !meter.indeterminate {
		label += fmt.Sprintf(", %d%%", meter.percent)
	}
	button := t.Button(ctx.Key("trigger"), u.ButtonOptions{
		Label: label, Size: "icon-sm", Variant: u.ButtonGhost, Expanded: v.browser.open, Popup: n.PopupDialog,
		Children: func() { d.downloadRing(ctx, meter, 22, false, "Download01Icon", 15) },
	}).Shrink(0)
	d.browserHeaderTooltip(ctx, button, tr.DownloadsTitle())
	d.downloadPopover(ctx, button, true, u.MorphPopoverOptions{})
}

// downloadsTitle names the list: only the one of Worktree files has uploads.
func (d *desktop) downloadsTitle(browser bool) string {
	if browser {
		return d.tr.DownloadsTitle()
	}
	return d.tr.DownloadsTransfers()
}

func (d *desktop) downloadPopover(ctx *n.Context, button n.Element, browser bool, options u.MorphPopoverOptions) {
	view := d.downloads.view(browser)
	if button.Clicked() {
		view.open = !view.open
	}
	width, height := ctx.Size()
	options.Radius, options.CollisionPadding, options.AlignEnd, options.Unpadded = u.RadiusXL, 8, true, true
	d.theme.MorphPopover(ctx.Key("popover"), &view.popover, button, &view.open, min(380, max(1, width-24)), d.downloadsTitle(browser), func() {
		d.downloadPanel(ctx.Key("panel"), min(340, max(76, height*.55)), browser)
	}, options)
}

// downloadRing draws progress around a download icon: the share written for
// a determinate meter, or a spinning arc. track keeps the ring while idle.
func (d *desktop) downloadRing(ctx *n.Context, meter downloadMeter, size float32, track bool, icon string, iconSize float32) {
	t := d.theme
	reduceMotion := ctx.Preferences().ReduceMotion
	n.Box(ctx).Size(size, size).Center().AccessHidden(true).Draw(func(p *n.Painter, r n.Rect) {
		if !track && !meter.active {
			return
		}
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		circle := new(n.Path).Circle(cx, cy, size/2-2).Cap(n.RoundCap)
		tone := "muted-foreground"
		if !track {
			// Only the running ring is drawn, over a faint groove.
			tone = "edge"
		}
		p.StrokePath(circle, 1.5, t.Tokens.Color(tone))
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
		size := iconSize
		if !track && meter.active {
			// Leave the ring room around the icon.
			size = iconSize - 4
		}
		n.Icon(ctx, icons.Get(icon, false)).Size(size, size).AccessHidden(true)
	})
}

func (d *desktop) downloadPanel(ctx *n.Context, height float32, browser bool) {
	v, t, tr := &d.downloads, d.theme, d.tr
	tasks := v.scoped(browser)
	hasFinished := slices.ContainsFunc(tasks, func(task *downloadTask) bool { return task.cancel == nil })
	n.Column(ctx).FillWidth().MinWidth(0).Children(func() {
		n.Row(ctx.Key("header")).FillWidth().MinHeight(44).PaddingX(12).Gap(8).AlignItems(n.Center).Children(func() {
			n.Text(ctx, d.downloadsTitle(browser)).FontWeight(600).Grow(1).MinWidth(0).SingleLine()
			if hasFinished && t.Button(ctx.Key("clear"), u.ButtonOptions{Label: tr.DownloadsClearFinished(), Size: "sm", Variant: u.ButtonGhost}).Clicked() {
				v.tasks = slices.DeleteFunc(v.tasks, func(task *downloadTask) bool {
					return task.cancel == nil && (task.browser != nil) == browser
				})
				d.downloadsChanged()
				return
			}
		})
		rows := make([]*downloadTask, 0, len(tasks))
		for _, task := range tasks {
			if task.cancel != nil {
				rows = append(rows, task)
			}
		}
		for _, task := range tasks {
			if task.cancel == nil {
				rows = append(rows, task)
			}
		}
		const rowHeight = float32(78)
		if len(rows) > 0 {
			const inset = float32(6)
			n.List(ctx.Key("list"), &v.view(browser).list, len(rows)).FillWidth().Height(min(height, rowHeight*float32(len(rows))+inset)).
				Padding(0, inset, inset, inset).ItemKey(func(i int) any { return rows[i].id }).Rows(func(row n.ListRow) {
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
		if task.upload != nil {
			status = tr.DownloadsUploading()
		}
		if task.progress.total <= 0 {
			// The server did not send a size.
			detail = formatTransferBytes(float64(task.progress.written))
			break
		}
		percent := float64(task.progress.written) / float64(task.progress.total) * 100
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
		if task.upload != nil {
			status = tr.DownloadsUploadFailed()
		}
	}
	if task.stopping && task.cancel != nil {
		status = tr.DownloadsCanceling()
	}
	if detail != "" {
		status += " · " + detail
	}

	row := n.Row(ctx).Height(height).FillWidth().Padding(9, 8).Gap(8).AlignItems(n.Center)
	// Hover only changes the fill, so read it as the row paints.
	hover := t.Tokens.Color("state-hover")
	row.Draw(func(p *n.Painter, r n.Rect) {
		if row.Hovered() {
			p.Fill(r, hover, u.RadiusLG)
		}
	})
	row.Children(func() {
		n.Column(ctx.Key("body")).Grow(1).MinWidth(0).Gap(3).Children(func() {
			title := task.title()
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
				t.ProgressHeight(ctx.Key("progress"), progress, title, 3)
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
			// A page starts its own downloads again.
			if task.upload != nil {
				if d.downloadRowButton(ctx.Key("retry"), tr.DownloadsUploadRetry(), "ReloadIcon", false) {
					d.startUpload(task.worktree, task.relativePath, task.upload, task)
				}
			} else if task.browser == nil && d.downloadRowButton(ctx.Key("retry"), tr.DownloadsRetry(), "ReloadIcon", false) {
				d.chooseDownloadDestination(task.worktree, task.relativePath, task.folder, task)
			}
		} else if task.upload == nil && d.downloadRowButton(ctx.Key("reveal"), tr.DownloadsShowInFolder(), "FolderViewIcon", false) {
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
