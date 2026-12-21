package main

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// chatEnding takes one Chat through what closing, archiving or removing it
// ends: its unsaved files, then its running response, Terminals and services.
// finish runs once, with whether the action may go on.
type chatEnding struct {
	input c.ChatResourcesRequest
	found *c.ChatEnding
	// responding and unavailable apply to closing, which stops the Chat.
	responding, unavailable bool
	// asking is the dialog shown, once this Chat is the first that waits.
	asking string
	// confirmed records that the person agreed to end what runs, discard that
	// they gave up its unsaved files.
	confirmed, discard bool
	// failed tells an ending that could not go on from one the person
	// cancelled.
	failed bool
	finish func(*chatEnding, bool)
}

func (e *chatEnding) key() string { return e.input.ThreadID + e.input.TabID }

type chatEndings struct {
	list []*chatEnding
	// tabs holds the Tabs an agreed ending takes with it until its action
	// settles.
	tabs                   map[string]*chatEnding
	filesOpen, runningOpen bool
	files, running         u.DialogState
}

func (s *chatEndings) pending(key string) bool {
	return slices.ContainsFunc(s.list, func(e *chatEnding) bool { return e.key() == key })
}

// endingChat runs proceed once the person agrees to what an archive, removal
// or move of the Chat ends, or at once when nothing needs asking.
func (d *desktop) endingChat(worktree, thread string, archive bool, proceed func()) {
	d.checkChatEnding(worktree, thread, archive, func(_ *chatEnding, confirmed bool) {
		if confirmed {
			proceed()
		}
	})
}

func (d *desktop) checkChatEnding(worktree, thread string, archive bool, finish func(*chatEnding, bool)) {
	e := &chatEnding{
		input:  c.ChatResourcesRequest{WorktreeID: worktree, ThreadID: thread, Versions: true, Archive: archive},
		finish: finish,
	}
	d.endChat(e, func(ctx context.Context) error {
		// A Chat that cannot be read, as a draft without a thread or one whose
		// Worktree is gone, has no response to stop; Runtime decides the rest.
		_ = d.readChatResponding(ctx, e)
		return nil
	})
}

// readChatResponding notes whether the Chat still responds, which the user is
// asked about and which is stopped before the Chat ends.
func (d *desktop) readChatResponding(ctx context.Context, e *chatEnding) error {
	snapshot, err := d.client.ReadWorktreeChat(ctx, e.input.WorktreeID, e.input.ThreadID)
	e.responding = err == nil && snapshot.Thread.Status == "running" && !snapshot.Execution.TranscriptOnly()
	return err
}

// endChat inspects the Chat and asks what must be asked. prepare, when set,
// runs off the UI thread before the inspection.
func (d *desktop) endChat(e *chatEnding, prepare func(context.Context) error) {
	s := &d.chatEndings
	if s.pending(e.key()) {
		return
	}
	s.list = append(s.list, e)
	d.inspectChatEnding(e, prepare)
}

func (d *desktop) inspectChatEnding(e *chatEnding, prepare func(context.Context) error) {
	worktree := e.input.WorktreeID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		// Runtime lists a file as unsaved only once it has its latest text.
		unsaved, err := d.settleFileDrafts(ctx, worktree)
		if err == nil && prepare != nil {
			err = prepare(ctx)
		}
		var found *c.ChatEnding
		if err == nil {
			found, err = d.client.InspectChatEnding(ctx, e.input)
		}
		mygo.RunOnMain(func() {
			if err != nil {
				d.failChatEnding(e, err)
				return
			}
			if slices.ContainsFunc(found.TabIDs, func(id string) bool { return unsaved[id] }) {
				// Runtime does not know this text, and the failed write has
				// already said why. Ending the Chat would lose it unasked.
				d.failChatEnding(e, nil)
				return
			}
			e.found = found
			if len(found.DirtyFiles) > 0 {
				e.asking = "files"
				d.window.Invalidate()
				return
			}
			d.askChatEndingRunning(e)
		})
	}()
}

// failChatEnding gives up an ending that could not go on.
func (d *desktop) failChatEnding(e *chatEnding, err error) {
	e.failed = true
	d.settleChatEnding(e, false)
	if err != nil {
		d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.chat"), u.ToastOptions{})
	}
}

// settleFileDrafts waits until Runtime has the latest text of the Worktree's
// files, and names the Tabs whose text it could not take. It tries a write
// that failed before once more.
func (d *desktop) settleFileDrafts(ctx context.Context, worktree string) (map[string]bool, error) {
	for retry := true; ; retry = false {
		pending := false
		failed := map[string]bool{}
		mygo.RunOnMain(func() {
			for _, view := range d.explorer.files {
				if view.tab == nil || view.tab.WorktreeID != worktree {
					continue
				}
				d.awaitNotebookDraft(view, nil)
				behind := view.draftRevision > view.savedDraftRevision
				failed[view.tab.ID] = behind && view.draftFailure != ""
				pending = pending || view.notebook.dirty || view.persisting || view.saving || behind && (retry || view.draftFailure == "")
			}
			if pending {
				d.flushFileDrafts(worktree)
			}
		})
		if !pending {
			return failed, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(30 * time.Millisecond):
		}
	}
}

func (e *chatEnding) runs() bool {
	return e.responding || e.unavailable || len(e.found.Terminals) > 0 || len(e.found.Services) > 0
}

func (d *desktop) askChatEndingRunning(e *chatEnding) {
	if e.runs() {
		e.asking = "running"
		d.window.Invalidate()
		return
	}
	// The list names the annotations with what runs; alone they ask here.
	if count := d.unsentTerminalAnnotations(append(slices.Clone(e.found.TabIDs), e.input.TabID)...); count > 0 {
		if d.annotationDiscard.open {
			d.settleChatEnding(e, false)
			return
		}
		d.confirmAnnotationDiscard(count, func(discard bool) { d.settleChatEnding(e, discard) })
		return
	}
	d.settleChatEnding(e, true)
}

func (d *desktop) settleChatEnding(e *chatEnding, confirmed bool) {
	s := &d.chatEndings
	s.list = slices.DeleteFunc(s.list, func(item *chatEnding) bool { return item == e })
	if confirmed {
		if s.tabs == nil {
			s.tabs = map[string]*chatEnding{}
		}
		s.tabs[e.key()] = e
	}
	e.finish(e, confirmed)
	d.window.Invalidate()
}

// stopChatEnding ends what Runtime does not end with the Chat's view: shells
// on an SSH host and the services it started.
func (d *desktop) stopChatEnding(e *chatEnding) {
	e.asking, e.confirmed = "", true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		services := e.found.Services
		var err error
		if e.responding || e.unavailable {
			// A response that still runs could start again what is stopped
			// here, or start something new.
			if err = d.client.InterruptChat(ctx, e.input.ThreadID); err == nil {
				var found *c.ChatEnding
				if found, err = d.client.InspectChatEnding(ctx, e.input); err == nil {
					services = found.Services
				}
			}
			if err != nil {
				mygo.RunOnMain(func() { d.failChatEnding(e, err) })
				return
			}
		}
		for _, tab := range e.found.Terminals {
			if tab.ConnectionProfileID == "" || tab.TabID == e.input.TabID {
				continue
			}
			var result c.TerminalCloseResult
			err = errors.Join(err, d.client.Request(ctx, "terminal.close", c.TerminalRequest{
				ConnectionProfileID: tab.ConnectionProfileID, WorktreeID: tab.WorktreeID, TabID: tab.TabID, ConfirmedRunningProcess: true,
			}, &result))
		}
		if err == nil && len(services) > 0 {
			input := e.input
			for _, service := range services {
				input.ServiceIDs = append(input.ServiceIDs, service.ID)
			}
			err = d.client.StopChatServices(ctx, input)
		}
		mygo.RunOnMain(func() {
			if err != nil {
				d.failChatEnding(e, err)
				return
			}
			d.settleChatEnding(e, true)
		})
	}()
}

// saveChatEndingFiles writes the Chat's unsaved files before it ends. A file
// that changed on disk keeps the Chat open.
func (d *desktop) saveChatEndingFiles(e *chatEnding) {
	e.asking = ""
	files := make([]*c.FileTab, len(e.found.DirtyFiles))
	for i, file := range e.found.DirtyFiles {
		files[i] = file
		if latest := d.fileDraftAtClose(file); latest != nil {
			files[i] = latest
		}
	}
	d.runCloseWork(func() {
		for _, file := range files {
			result, baseline, conflict, err := d.saveFileForClose(file)
			mygo.RunOnMain(func() {
				view := d.explorer.files[file.ID]
				if err == nil {
					if view == nil {
						// Only Runtime holds the draft; clear it there too.
						view = d.fileView(file)
						view.content = result.Content
					}
					view.result, view.diskMissing, view.unbasedDraft = result, false, false
					if view.code != nil {
						view.code.Buffer.MarkSaved()
					}
					d.persistFileDraft(d.latestFileTab(file), view, true)
					return
				}
				text := d.tr.UserError(err, "userErrors.files")
				if conflict {
					text = d.tr.EditorSaveConflict()
					if view != nil {
						d.setFileConflict(view, baseline)
					}
				}
				d.toasts.Show(u.ToastError, text, u.ToastOptions{})
				d.settleChatEnding(e, false)
			})
			if err != nil {
				return
			}
		}
		// Text typed while the files were written is unsaved again.
		mygo.RunOnMain(func() { d.inspectChatEnding(e, nil) })
	})
}

// releaseEndedChat frees what the desktop holds for the Tabs that went away
// with a Chat's view. Switching to another Chat keeps them.
func (d *desktop) releaseEndedChat(key string) {
	e := d.chatEndings.tabs[key]
	if e == nil {
		return
	}
	delete(d.chatEndings.tabs, key)
	worktree := e.input.WorktreeID
	d.releaseViewTabs(worktree, key)
	d.releaseViewTabs(worktree, c.TerminalViewID(key))
	files := &c.ChatView{WorktreeID: worktree}
	for _, id := range e.found.TabIDs {
		if view := d.explorer.files[id]; view != nil && view.tab != nil {
			files.Tabs = append(files.Tabs, view.tab)
		}
		if d.terminals[id] != nil {
			d.releaseTerminalView(id)
		}
		delete(d.terminalAnnotations, id)
		if d.sourceControl.diffs[id] != nil {
			d.removeSourceDiff(id)
		}
		if state := d.simulators[id]; state != nil {
			d.releaseSimulatorView(id, state)
		}
		browser := browserKey{worktree, id}
		if page := d.browser.pages[browser]; page != nil {
			d.beginClosingBrowserTab(browser)
			d.releaseBrowserPage(browser, page)
			delete(d.browser.closingTabs, browser)
		} else {
			d.releasePrivateProfile(browser)
		}
	}
	d.releaseClosedFileViews(files, &c.ChatView{WorktreeID: worktree}, nil)
}

func (d *desktop) chatEndingDialogs(ctx *n.Context) {
	s := &d.chatEndings
	var e *chatEnding
	if i := slices.IndexFunc(s.list, func(e *chatEnding) bool { return e.asking != "" }); i >= 0 && !d.settings.open {
		e = s.list[i]
	}
	d.chatEndingFilesDialog(ctx, e)
	d.chatEndingRunningDialog(ctx, e)
}

func (d *desktop) chatEndingFilesDialog(ctx *n.Context, e *chatEnding) {
	s, t, tr := &d.chatEndings, d.theme, d.tr
	shown := e != nil && e.asking == "files"
	s.filesOpen = shown
	description := ""
	if shown {
		names := make([]string, len(e.found.DirtyFiles))
		for i, file := range e.found.DirtyFiles {
			names[i] = file.Title
		}
		description = tr.ChatEndFilesDescription(len(names), strings.Join(names, ", "))
	}
	t.DialogContent(ctx, &s.files, &s.filesOpen, u.DialogOptions{Title: tr.ViewUnsavedTitle(), Description: description, CloseLabel: tr.CommonClose()}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() { t.DialogTitle(ctx, tr.ViewUnsavedTitle()); t.DialogDescription(ctx, description) })
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline}).Clicked() {
				s.filesOpen = false
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ViewDiscard(), Variant: u.ButtonDestructive}).Clicked() && shown {
				e.asking, e.discard = "", true
				d.askChatEndingRunning(e)
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ViewSave()}).Clicked() && shown {
				d.saveChatEndingFiles(e)
			}
		})
	})
	if shown && !s.filesOpen && e.asking == "files" {
		d.settleChatEnding(e, false)
	}
}

func (d *desktop) chatEndingRunningDialog(ctx *n.Context, e *chatEnding) {
	s, t, tr := &d.chatEndings, d.theme, d.tr
	shown := e != nil && e.asking == "running"
	s.runningOpen = shown
	title, description, confirm := tr.ChatEndTitle(), tr.ChatEndDescription(), tr.ChatTerminalsEndConfirm()
	if shown {
		if e.unavailable {
			title, description, confirm = tr.ChatCloseUnavailableTitle(), tr.ChatCloseUnavailableDescription(), tr.ChatCloseUnavailableAction()
		}
		description = d.withUnsentAnnotations(description, append(slices.Clone(e.found.TabIDs), e.input.TabID)...)
	}
	options := u.AlertDialogOptions{Title: title, Description: description}
	t.AlertDialogContent(ctx, &s.running, &s.runningOpen, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() { t.AlertDialogTitle(ctx, title); t.AlertDialogDescription(ctx, description) })
		if shown {
			d.runningList(ctx, e.rows(d))
		}
		t.AlertDialogFooter(ctx, options).Children(func() {
			t.AlertDialogCancel(ctx, &s.runningOpen, options, u.ButtonOptions{Label: tr.CommonCancel()})
			if t.AlertDialogAction(ctx, &s.runningOpen, options, u.ButtonOptions{Label: confirm, Variant: u.ButtonDestructive}, true).Clicked() && shown {
				d.stopChatEnding(e)
			}
		})
	})
	if shown && !s.runningOpen && e.asking == "running" {
		d.settleChatEnding(e, false)
	}
}

// runningRow is one thing a confirmation is about to stop.
type runningRow struct{ icon, name, detail string }

func (e *chatEnding) rows(d *desktop) []runningRow {
	var rows []runningRow
	if e.responding {
		rows = append(rows, runningRow{"Chat01Icon", d.tr.ChatEndResponse(), ""})
	}
	for _, tab := range e.found.Terminals {
		names := []string{}
		for _, process := range tab.Processes {
			if process.ProcessName != "" {
				names = append(names, process.ProcessName)
			}
		}
		rows = append(rows, runningRow{"ComputerTerminal01Icon", terminalTerminationName(tab.TerminalTarget), strings.Join(names, ", ")})
	}
	for _, service := range e.found.Services {
		ports := make([]string, len(service.Ports))
		for i, port := range service.Ports {
			ports[i] = ":" + strconv.Itoa(port.Port)
		}
		rows = append(rows, runningRow{chatServiceIcon(service), service.Name, strings.Join(ports, " ")})
	}
	return rows
}

func (d *desktop) runningList(ctx *n.Context, rows []runningRow) {
	if len(rows) == 0 {
		return
	}
	t := d.theme
	n.Scroll(ctx).Column().FillWidth().MaxHeight(216).Gap(8).Children(func() {
		for i, row := range rows {
			n.Row(ctx.Key(i)).FillWidth().Shrink(0).Gap(8).AlignItems(n.Center).Children(func() {
				n.Icon(ctx, icons.Get(row.icon, false)).Size(16, 16).Shrink(0).AccessHidden(true).TextColor(t.Tokens.Color("icon"))
				n.Text(ctx, row.name).Grow(1).MinWidth(0).SingleLine().FontSize(t.UIFontSize)
				if row.detail != "" {
					n.Text(ctx, row.detail).Shrink(0).SingleLine().FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).FontFeatures("tnum")
				}
			})
		}
	})
}

// beginChatClose closes a Chat: its view goes away with what runs in it,
// while the conversation stays.
func (d *desktop) beginChatClose(tab *c.ChatTab) {
	target := viewTabTarget{tab.WorktreeID, tab.ID}
	if _, closing := d.closingChats[target]; closing || d.worktreeBusy(tab.WorktreeID) || d.chatEndings.pending(tab.ThreadID) {
		return
	}
	e := &chatEnding{input: c.ChatResourcesRequest{WorktreeID: tab.WorktreeID, ThreadID: tab.ThreadID}}
	e.finish = func(e *chatEnding, confirmed bool) {
		if confirmed {
			d.finishChatClose(target, e)
		}
	}
	d.endChat(e, func(ctx context.Context) error {
		// A Chat that cannot be read may still be closed knowingly.
		e.unavailable = d.readChatResponding(ctx, e) != nil
		// Nothing is stopped for a Chat whose own draft cannot be kept.
		return d.flushChatTabDrafts(ctx, tab.ThreadID)
	})
}

func (d *desktop) finishChatClose(target viewTabTarget, e *chatEnding) {
	thread := e.input.ThreadID
	if _, closing := d.closingChats[target]; closing {
		return
	}
	if d.closingChats == nil {
		d.closingChats = make(map[viewTabTarget]bool)
	}
	view := d.chat.views[thread]
	d.closingChats[target] = !e.runs() && view != nil && !view.messageEdit.busy && view.snapshot != nil
	d.enqueueWorktreeOperation(target.worktree, func(ctx context.Context) (*c.ChatView, error) {
		// An edit queued before this can have bound the Tab to a new Thread,
		// which nobody was asked about.
		presented, err := d.client.GetChatView(ctx, target.worktree)
		if err != nil {
			return nil, err
		}
		for _, item := range presented.Tabs {
			if tab, ok := item.(*c.ChatTab); ok && tab.ID == target.tab && tab.ThreadID != thread {
				return nil, &c.RuntimeError{Code: "CHAT_THREAD_BUSY", Message: "This Chat has just changed."}
			}
		}
		if e.responding || e.unavailable {
			if err := d.client.InterruptChat(ctx, thread); err != nil {
				return nil, err
			}
		} else if snapshot, err := d.client.ReadWorktreeChat(ctx, target.worktree, thread); err != nil {
			return nil, err
		} else if snapshot.Thread.Status == "running" && !snapshot.Execution.TranscriptOnly() {
			// A queued message started meanwhile; closing again asks about it.
			return nil, &c.RuntimeError{Code: "CHAT_THREAD_BUSY", Message: "This Chat started responding."}
		}
		if err := d.flushChatTabDrafts(ctx, thread); err != nil {
			return nil, err
		}
		input := e.input
		input.DiscardDrafts = e.discard
		if !e.discard {
			// Runtime refuses to close over text typed since the inspection,
			// once it has it.
			unsaved, err := d.settleFileDrafts(ctx, target.worktree)
			if err != nil {
				return nil, err
			}
			if slices.ContainsFunc(e.found.TabIDs, func(id string) bool { return unsaved[id] }) {
				return nil, &c.RuntimeError{Code: "CHAT_VIEW_FILES_DIRTY", Message: "Save or discard this Chat's files before closing it."}
			}
		}
		return d.client.CloseChatView(ctx, input)
	}, func(err error) {
		delete(d.closingChats, target)
		if err != nil {
			delete(d.chatEndings.tabs, e.key())
			d.reportWorktreeError(err, "userErrors.chat")
			return
		}
		d.releaseEndedChat(e.key())
	})
}

// closeTerminalChat closes an agent Terminal session with everything its view
// holds. started runs once nothing is left to ask.
func (d *desktop) closeTerminalChat(worktree, tab string, started func()) {
	d.endChat(&chatEnding{
		input: c.ChatResourcesRequest{WorktreeID: worktree, TabID: tab},
		finish: func(e *chatEnding, confirmed bool) {
			if !confirmed {
				return
			}
			target := viewTabTarget{worktree, tab}
			if d.worktreeBusy(worktree) || d.closingTerminals[target] || d.terminatingTerminals[target] || d.terminalClose.awaiting(target) {
				return
			}
			profile := ""
			for _, busy := range e.found.Terminals {
				if busy.TabID == tab {
					target.worktree, profile = busy.WorktreeID, busy.ConnectionProfileID
				}
			}
			d.sendTerminalClose(target, profile, e.confirmed)
			started()
		},
	}, nil)
}
