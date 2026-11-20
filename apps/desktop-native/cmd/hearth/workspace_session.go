package main

import (
	"context"
	"slices"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

// workspaceWrite owns one operation that may change a Workspace session.
type workspaceWrite struct {
	workspaceID string
	transform   func(*c.WorkspaceSession) (*c.WorkspaceSession, error)
	finished    func()
	run         func(context.Context) (*c.WorkspaceSession, error)
	settled     func(error)
	// browserSave marks Browser autosave, which quit flushes on its own.
	browserSave bool
}

type workspacePublication struct {
	version uint64
	session *c.WorkspaceSession
}

func (d *desktop) recordWorkspacePublication(workspace string, session *c.WorkspaceSession) {
	if d.workspacePublications == nil {
		d.workspacePublications = make(map[string]workspacePublication)
	}
	d.workspacePublicationVersion++
	d.workspacePublications[workspace] = workspacePublication{d.workspacePublicationVersion, session}
}

func (d *desktop) workspaceSessionAfterRead(session *c.WorkspaceSession, readVersion uint64) *c.WorkspaceSession {
	if session != nil {
		if latest := d.workspacePublications[session.WorkspaceID]; latest.version > readVersion {
			return latest.session
		}
	}
	return session
}

// Queue file metadata reconciliation against the owning Workspace's latest
// session, even when the user switched Workspaces during the disk operation.
func (d *desktop) reconcileWorkspaceSession(id string, transform func(*c.WorkspaceSession) *c.WorkspaceSession, finished func()) {
	d.workspaceWrites = append(d.workspaceWrites, workspaceWrite{workspaceID: id, transform: func(current *c.WorkspaceSession) (*c.WorkspaceSession, error) { return transform(current), nil }, finished: finished})
	d.flushWorkspaceWrites()
}

// enqueueWorkspaceOperation shares the session write boundary with RPCs that
// update workspace state themselves, such as Chat creation and archive.
func (d *desktop) enqueueWorkspaceOperation(workspace string, run func(context.Context) (*c.WorkspaceSession, error), settled func(error)) {
	d.workspaceWrites = append(d.workspaceWrites, workspaceWrite{workspaceID: workspace, run: run, settled: settled})
	d.flushWorkspaceWrites()
}

func (d *desktop) workspaceWritePending(workspace string) bool {
	return d.workspaceInFlight[workspace] || slices.ContainsFunc(d.workspaceWrites, func(write workspaceWrite) bool {
		return write.workspaceID == workspace
	})
}

func (d *desktop) flushWorkspaceWrites() {
	for {
		write, ok := d.takeWorkspaceWrite()
		if !ok {
			return
		}
		d.runWorkspaceWrite(write)
	}
}

func (d *desktop) takeWorkspaceWrite() (workspaceWrite, bool) {
	for i, write := range d.workspaceWrites {
		if d.workspaceInFlight[write.workspaceID] {
			continue
		}
		d.workspaceWrites = slices.Delete(d.workspaceWrites, i, i+1)
		if d.workspaceInFlight == nil {
			d.workspaceInFlight = make(map[string]bool)
		}
		d.workspaceInFlight[write.workspaceID] = true
		d.workspaceWriting = true
		if !write.browserSave {
			d.otherWorkspaceWritesInFlight++
		}
		return write, true
	}
	return workspaceWrite{}, false
}

func (d *desktop) runWorkspaceWrite(write workspaceWrite) {
	go func() {
		ctx := context.Background()
		var previous, next, saved *c.WorkspaceSession
		var err error
		if write.run != nil {
			saved, err = write.run(ctx)
		} else if write.transform != nil {
			previous, err = d.client.GetWorkspaceSession(ctx, write.workspaceID)
			if err == nil {
				next, err = write.transform(previous)
			}
			if err == nil && next != nil && next != previous {
				saved, err = d.client.UpdateWorkspaceSession(ctx, next)
			}
		}
		mygo.RunOnMain(func() {
			if d.finishWorkspaceWrite(write, previous, saved, err) {
				d.resumeApplicationClose()
			}
		})
	}()
}

func (d *desktop) finishWorkspaceWrite(write workspaceWrite, previous, saved *c.WorkspaceSession, err error) (resumeClose bool) {
	// A failed write can leave a draft owned by the window.
	if err != nil && d.quitRequest != nil && !d.terminalShutdownDone && !d.terminalShutdownStarted {
		d.cancelApplicationClose(err)
	}
	if err == nil && saved != nil {
		d.publishWorkspaceSession(previous, saved)
	}
	if write.settled != nil {
		write.settled(err)
	} else if err != nil {
		d.reportWorkspaceError(err, "workspace.errors.generic")
		if d.fileClose.finishing {
			d.fileClose.finishing, d.fileClose.approved = false, false
		}
	}
	if write.finished != nil {
		write.finished()
	}
	delete(d.workspaceInFlight, write.workspaceID)
	if !write.browserSave {
		d.otherWorkspaceWritesInFlight--
	}
	d.workspaceWriting = len(d.workspaceInFlight) != 0
	d.flushWorkspaceWrites()
	d.advanceFileClose()
	if d.window != nil {
		d.window.Invalidate()
	}
	return d.quitRequest != nil && !d.workspaceWriting && len(d.workspaceWrites) == 0
}

// publishWorkspaceSession records committed resources independently of navigation.
func (d *desktop) publishWorkspaceSession(previous, saved *c.WorkspaceSession) {
	if latest := d.workspacePublications[saved.WorkspaceID]; latest.version > 0 && latest.session == nil {
		return
	}
	saved = d.withoutRetiredTerminals(saved)
	d.recordWorkspacePublication(saved.WorkspaceID, saved)
	if fallback := d.navigationFallback; fallback != nil && fallback.Session != nil && fallback.Session.WorkspaceID == saved.WorkspaceID {
		fallback.Session = saved
	}
	d.updateTerminalTabMetadata(saved)
	if d.data.Session != nil && d.data.Session.WorkspaceID == saved.WorkspaceID {
		previous = d.data.Session
		d.mergeCurrentFileDrafts(saved)
		d.data.Session = saved
	}
	if previous != nil {
		d.releaseClosedFileViews(previous, saved)
		d.releaseClosedBrowsers(previous, saved)
		d.releaseClosedDiffs(previous, saved)
	}
}

// changeWorkspaceSession replays a user action against the committed session
// when it reaches the front of its workspace's queue.
func (d *desktop) changeWorkspaceSession(id string, change func(*c.WorkspaceSession) (*c.WorkspaceSession, error)) {
	d.workspaceWrites = append(d.workspaceWrites, workspaceWrite{workspaceID: id, transform: change})
	d.flushWorkspaceWrites()
}

func (d *desktop) persistWorkspaceChange(ctx context.Context, id string, change func(*c.WorkspaceSession) (*c.WorkspaceSession, error)) (*c.WorkspaceSession, error) {
	current, err := d.client.GetWorkspaceSession(ctx, id)
	if err != nil {
		return nil, err
	}
	next, err := change(current)
	if err != nil || next == nil || next == current {
		return nil, err
	}
	return d.client.UpdateWorkspaceSession(ctx, next)
}

func (d *desktop) reportWorkspaceError(err error, fallback string) {
	if d.toasts != nil {
		d.toasts.Show(u.ToastError, d.tr.UserError(err, fallback), u.ToastOptions{})
	}
}
