package main

import (
	"context"
	"slices"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

// worktreeWrite owns one operation that may change a Worktree session.
type worktreeWrite struct {
	worktreeID string
	transform  func(*c.WorktreeSession) (*c.WorktreeSession, error)
	finished   func()
	run        func(context.Context) (*c.WorktreeSession, error)
	settled    func(error)
	// browserSave marks Browser autosave, which quit flushes on its own.
	browserSave bool
}

type worktreePublication struct {
	version uint64
	session *c.WorktreeSession
}

func (d *desktop) recordWorktreePublication(worktree string, session *c.WorktreeSession) {
	if d.worktreePublications == nil {
		d.worktreePublications = make(map[string]worktreePublication)
	}
	d.worktreePublicationVersion++
	d.worktreePublications[worktree] = worktreePublication{d.worktreePublicationVersion, session}
}

func (d *desktop) worktreeSessionAfterRead(session *c.WorktreeSession, readVersion uint64) *c.WorktreeSession {
	if session != nil {
		if latest := d.worktreePublications[session.WorktreeID]; latest.version > readVersion {
			return latest.session
		}
	}
	return session
}

// Queue file metadata reconciliation against the owning Worktree's latest
// session, even when the user switched Worktrees during the disk operation.
func (d *desktop) reconcileWorktreeSession(id string, transform func(*c.WorktreeSession) *c.WorktreeSession, finished func()) {
	d.worktreeWrites = append(d.worktreeWrites, worktreeWrite{worktreeID: id, transform: func(current *c.WorktreeSession) (*c.WorktreeSession, error) { return transform(current), nil }, finished: finished})
	d.flushWorktreeWrites()
}

// enqueueWorktreeOperation shares the session write boundary with RPCs that
// update worktree state themselves, such as Chat creation and archive.
func (d *desktop) enqueueWorktreeOperation(worktree string, run func(context.Context) (*c.WorktreeSession, error), settled func(error)) {
	d.worktreeWrites = append(d.worktreeWrites, worktreeWrite{worktreeID: worktree, run: run, settled: settled})
	d.flushWorktreeWrites()
}

// A queued view change can already have reached Runtime while the old view is
// still on screen. Later Chat selections must account for that pending change.
func (d *desktop) enqueueWorktreeViewNavigation(worktree string, run func(context.Context) (*c.WorktreeSession, error), settled func(error)) {
	if d.worktreeViewNavigations == nil {
		d.worktreeViewNavigations = make(map[string]int)
	}
	d.worktreeViewNavigations[worktree]++
	d.enqueueWorktreeOperation(worktree, run, func(err error) {
		d.worktreeViewNavigations[worktree]--
		if d.worktreeViewNavigations[worktree] == 0 {
			delete(d.worktreeViewNavigations, worktree)
		}
		settled(err)
	})
}

func (d *desktop) worktreeWritePending(worktree string) bool {
	return d.worktreeInFlight[worktree] || slices.ContainsFunc(d.worktreeWrites, func(write worktreeWrite) bool {
		return write.worktreeID == worktree
	})
}

func (d *desktop) flushWorktreeWrites() {
	for {
		write, ok := d.takeWorktreeWrite()
		if !ok {
			return
		}
		d.runWorktreeWrite(write)
	}
}

func (d *desktop) takeWorktreeWrite() (worktreeWrite, bool) {
	for i, write := range d.worktreeWrites {
		if d.worktreeInFlight[write.worktreeID] {
			continue
		}
		d.worktreeWrites = slices.Delete(d.worktreeWrites, i, i+1)
		if d.worktreeInFlight == nil {
			d.worktreeInFlight = make(map[string]bool)
		}
		d.worktreeInFlight[write.worktreeID] = true
		d.worktreeWriting = true
		if !write.browserSave {
			d.otherWorktreeWritesInFlight++
		}
		return write, true
	}
	return worktreeWrite{}, false
}

func (d *desktop) runWorktreeWrite(write worktreeWrite) {
	go func() {
		ctx := context.Background()
		var previous, next, saved *c.WorktreeSession
		var err error
		if write.run != nil {
			saved, err = write.run(ctx)
		} else if write.transform != nil {
			previous, err = d.client.GetWorktreeSession(ctx, write.worktreeID)
			if err == nil {
				next, err = write.transform(previous)
			}
			if err == nil && next != nil && next != previous {
				saved, err = d.client.UpdateWorktreeSession(ctx, next)
			}
		}
		mygo.RunOnMain(func() {
			if d.finishWorktreeWrite(write, previous, saved, err) {
				d.resumeApplicationClose()
			}
		})
	}()
}

func (d *desktop) finishWorktreeWrite(write worktreeWrite, previous, saved *c.WorktreeSession, err error) (resumeClose bool) {
	// A failed write can leave a draft owned by the window.
	if err != nil && d.quitRequest != nil && !d.terminalShutdownDone && !d.terminalShutdownStarted {
		d.cancelApplicationClose(err)
	}
	if err == nil && saved != nil {
		d.publishWorktreeSession(previous, saved)
	}
	if write.settled != nil {
		write.settled(err)
	} else if err != nil {
		d.reportWorktreeError(err, "worktree.errors.generic")
		if d.fileClose.finishing {
			d.fileClose.finishing, d.fileClose.approved = false, false
		}
	}
	if write.finished != nil {
		write.finished()
	}
	delete(d.worktreeInFlight, write.worktreeID)
	if !write.browserSave {
		d.otherWorktreeWritesInFlight--
	}
	d.worktreeWriting = len(d.worktreeInFlight) != 0
	d.flushWorktreeWrites()
	d.advanceFileClose()
	if d.window != nil {
		d.window.Invalidate()
	}
	return d.quitRequest != nil && !d.worktreeWriting && len(d.worktreeWrites) == 0
}

// publishWorktreeSession records committed resources independently of navigation.
func (d *desktop) publishWorktreeSession(previous, saved *c.WorktreeSession) {
	if latest := d.worktreePublications[saved.WorktreeID]; latest.version > 0 && latest.session == nil {
		return
	}
	saved = d.withoutRetiredTerminals(saved)
	// The view read just before this write knows which of its Tabs other
	// Chats still show; the presented copy may be older.
	var shared []string
	if previous != nil {
		shared = previous.SharedTabIDs
	}
	d.recordWorktreePublication(saved.WorktreeID, saved)
	if fallback := d.navigationFallback; fallback != nil && fallback.Session != nil && fallback.Session.WorktreeID == saved.WorktreeID {
		fallback.Session = saved
	}
	d.updateTerminalTabMetadata(saved)
	if d.data.Session != nil && d.data.Session.WorktreeID == saved.WorktreeID {
		previous = d.data.Session
		d.mergeCurrentFileDrafts(saved)
		d.data.Session = saved
		shared = append(shared, previous.SharedTabIDs...)
	}
	// Switching to another Chat's view closes nothing: its Tabs, Terminals
	// included, stay open in the view that left, and a file may be shared by
	// both.
	if previous != nil && previous.ViewID != saved.ViewID {
		d.onPresentedViewChanged(saved)
		previous = nil
	}
	if previous != nil {
		d.releaseClosedFileViews(previous, saved, shared)
		d.releaseClosedBrowsers(previous, saved)
		d.releaseClosedDiffs(previous, saved)
	}
	d.redirectUnavailableLanding()
}

// onPresentedViewChanged follows the Worktree switching to another Chat's
// view: that view's own right Sidebar width and new-chat state apply.
func (d *desktop) onPresentedViewChanged(saved *c.WorktreeSession) {
	delete(d.rightSidebar.widthIntents, saved.WorktreeID)
	delete(d.chat.landingShown, saved.WorktreeID)
}

// changeWorktreeSession replays a user action against the committed session
// when it reaches the front of its worktree's queue.
func (d *desktop) changeWorktreeSession(id string, change func(*c.WorktreeSession) (*c.WorktreeSession, error)) {
	d.worktreeWrites = append(d.worktreeWrites, worktreeWrite{worktreeID: id, transform: change})
	d.flushWorktreeWrites()
}

func (d *desktop) persistWorktreeChange(ctx context.Context, id string, change func(*c.WorktreeSession) (*c.WorktreeSession, error)) (*c.WorktreeSession, error) {
	current, err := d.client.GetWorktreeSession(ctx, id)
	if err != nil {
		return nil, err
	}
	next, err := change(current)
	if err != nil || next == nil || next == current {
		return nil, err
	}
	return d.client.UpdateWorktreeSession(ctx, next)
}

func (d *desktop) reportWorktreeError(err error, fallback string) {
	if d.toasts != nil {
		d.toasts.Show(u.ToastError, d.tr.UserError(err, fallback), u.ToastOptions{})
	}
}
