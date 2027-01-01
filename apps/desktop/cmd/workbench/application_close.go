package main

import (
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	n "github.com/egoist/mygo/ui"
)

// A request is also the identity of any continuation posted to the UI thread.
type desktopQuitRequest struct {
	step              int
	stepStarted       bool
	progress          *desktopQuitStep
	waiting           bool
	scheduled         bool
	approved          bool
	simulatorsRunning bool
	// savingSince is when the quit began to wait for recordings being
	// saved; asked once the user was asked about them, and quitNow once
	// they chose not to wait.
	savingSince time.Time
	asked       bool
	quitNow     bool
	// sessionEnding is set when the system logs out or shuts down, which
	// leaves no time for questions.
	sessionEnding bool
	// decided once it is known whether the Runtime goes on, as background says.
	decided    bool
	background bool
}

type desktopQuitStep struct {
	// advance returns true when the step has settled. A pending step may be polled again.
	advance func(*desktop) bool
	label   func(i18n.Translator) string
}

var desktopQuitSteps = [...]desktopQuitStep{
	{advance: (*desktop).decideBackgroundBeforeClose},
	{advance: (*desktop).finishSimulatorRecordingsBeforeClose, label: i18n.Translator.SimulatorSavingRecording},
	{advance: (*desktop).finishTerminalsBeforeClose},
	{advance: func(d *desktop) bool { return !d.cancelDownloadsBeforeClose() }},
	{advance: (*desktop).drainBrowser},
	{advance: (*desktop).checkSimulatorsBeforeClose},
	{advance: (*desktop).finishSimulatorsBeforeClose, label: i18n.Translator.SimulatorClosing},
}

func (d *desktop) advanceQuitSteps(request *desktopQuitRequest) bool {
	request.progress = nil
	for request.step < len(desktopQuitSteps) {
		// Browser callbacks can publish metadata during later steps. Flush it
		// before starting the next resource shutdown or releasing the Runtime.
		if request.step > 0 && d.flushBrowserBeforeClose() {
			return false
		}
		step := &desktopQuitSteps[request.step]
		if !step.advance(d) {
			if step.label != nil {
				request.progress = step
			}
			return false
		}
		request.step++
		request.stepStarted = false
	}
	return true
}

// runQuitStep starts one background operation for the current step. The close
// work counter resumes the same quit request once the operation has settled.
func (d *desktop) runQuitStep(work func()) bool {
	if !d.quitRequest.stepStarted {
		d.quitRequest.stepStarted = true
		d.runCloseWork(work)
	}
	return d.closeOperations == 0
}

func (d *desktop) applicationCloseDialog(ctx *n.Context) {
	request := d.quitRequest
	closing := request != nil && request.waiting && !d.fileClose.open && len(d.chatEndings.list) == 0 && !d.terminalClose.open && !d.simulatorSaveClose.open && !d.quitChoice.open
	label := d.tr.CommonClosing()
	width := float32(192)
	t := d.theme
	if closing && request.progress != nil {
		label = request.progress.label(d.tr)
		textWidth, _ := ctx.MeasureText(0, n.Span{Text: label, Font: t.UIFont, Size: t.UIFontSize})
		width = max(width, textWidth+64)
	}
	t.DialogContent(ctx, &d.quitDialog, &closing, u.DialogOptions{
		Title: label, Width: width, HideCloseButton: true,
		AllowDismiss: func(u.DialogDismissReason) bool { return false },
	}, func(panel n.Element) {
		panel.MaxWidth(width)
		n.Row(ctx).FillWidth().Gap(8).Center().Children(func() {
			t.Spinner(ctx, "").AccessHidden(true)
			n.Text(ctx, label)
		})
	})
}
