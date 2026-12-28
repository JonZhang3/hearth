package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
)

// checkoutTools read the Worktree directory, so they close with it.
var checkoutTools = []string{"file-explorer", "source-control"}

// worktreeDirectoryMissing reports a local Worktree whose checkout is gone.
// An SSH Worktree also turns unavailable while its host is offline, but its
// directory and remote shells survive the disconnect, so it never counts.
func (d *desktop) worktreeDirectoryMissing(id string) bool {
	if d.data == nil || !d.chatWorktreeIsLocal(id) {
		return false
	}
	return !d.worktreeAvailable(id)
}

// closeMissingWorktreeResources retires every Terminal that runs in, and closes
// the checkout tools of, each known local Worktree whose directory is gone. The
// shells' working directory no longer exists, so no confirmation is asked;
// an Agent session can be resumed later through Provider history. A Terminal
// its view holds but which runs in another Worktree keeps running.
func (d *desktop) closeMissingWorktreeResources() {
	if d.data == nil {
		return
	}
	sessions := map[string]*c.ChatView{}
	for id, publication := range d.worktreePublications {
		if publication.session != nil {
			sessions[id] = publication.session
		}
	}
	if session := d.data.Session; session != nil {
		sessions[session.WorktreeID] = session
	}
	for _, session := range sessions {
		d.closeMissingWorktreeViews(session)
	}
}

func (d *desktop) closeMissingWorktreeViews(session *c.ChatView) {
	worktree := session.WorktreeID
	if d.terminalShutdownStarted || d.terminalShutdownDone || d.worktreeBusy(worktree) || !d.worktreeDirectoryMissing(worktree) {
		return
	}
	// Commands run in the checkout too; Runtime stops every one it runs
	// there, including those no view shows.
	live := false
	for _, run := range d.commandRuns.runs[worktree] {
		live = live || run.State != "exited"
	}
	if live || !d.commandRuns.loaded[worktree] {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := d.client.StopWorktreeScriptRuns(ctx, worktree); err != nil {
				mygo.RunOnMain(func() {
					d.toastError(d.tr.ErrorTitlesStopCommand(), err, "userErrors.scripts")
				})
			}
		}()
	}
	var targets []c.TerminalTarget
	for _, item := range session.Tabs {
		tab, ok := item.(*c.TerminalTab)
		if !ok || c.IsScriptRunTab(tab.ID) || tab.RunsIn(worktree) != worktree {
			continue
		}
		key := viewTabTarget{worktree, tab.ID}
		if d.retiredTerminalTabs[key] || d.terminatingTerminals[key] || d.closingTerminals[key] {
			continue
		}
		targets = append(targets, c.TerminalTarget{WorktreeID: worktree, TabID: tab.ID, Title: d.terminalDisplayTitle(tab)})
	}
	if len(targets) == 0 {
		d.closeMissingCheckoutTools(session)
		return
	}
	if d.terminatingTerminals == nil {
		d.terminatingTerminals = make(map[viewTabTarget]bool)
	}
	for _, target := range targets {
		d.terminatingTerminals[viewTabTarget{worktree, target.TabID}] = true
	}
	var results []c.TerminalTermination
	d.enqueueWorktreeOperation(worktree, func(ctx context.Context) (*c.ChatView, error) {
		requestCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		return nil, d.client.Request(requestCtx, "terminal.terminate", c.TerminalRequest{Targets: targets}, &results)
	}, func(err error) {
		var retired, failed []string
		for _, target := range targets {
			delete(d.terminatingTerminals, viewTabTarget{worktree, target.TabID})
			i := slices.IndexFunc(results, func(result c.TerminalTermination) bool { return result.TabID == target.TabID })
			if err != nil || i < 0 || results[i].Error != "" {
				failed = append(failed, terminalTerminationName(target))
				continue
			}
			retired = append(retired, target.TabID)
		}
		d.applyTerminalRetirements(worktree, retired)
		if d.toasts != nil {
			if len(failed) > 0 {
				d.toasts.Show(u.ToastError, d.tr.ResourcesActionsPartial(len(retired), strings.Join(failed, ", ")), u.ToastOptions{})
			} else {
				d.toasts.Show(u.ToastInfo, d.tr.WorktreeMissingTerminalsClosed(len(retired)), u.ToastOptions{})
			}
		}
		if latest := d.worktreePublications[worktree].session; latest != nil {
			d.closeMissingCheckoutTools(latest)
		}
		d.window.Invalidate()
	})
}

// Terminals retire first, so closing the last tool can also hide a sidebar
// that no longer holds anything.
func (d *desktop) closeMissingCheckoutTools(session *c.ChatView) {
	if !slices.ContainsFunc(checkoutTools, func(tool string) bool { return containsTool(session.Sidebar.OpenTools, tool) }) {
		return
	}
	d.changeChatView(session.WorktreeID, func(current *c.ChatView) (*c.ChatView, error) {
		var err error
		for _, tool := range checkoutTools {
			if err == nil && containsTool(current.Sidebar.OpenTools, tool) {
				current, err = core.CloseViewSidebarTool(current, tool)
			}
		}
		return current, err
	})
}

// checkWorktreeRootAfterDeletion catches a checkout deleted from inside Hearth,
// such as `rm -rf` in its own Terminal, which never moves window focus and so
// never triggers the focus refresh. Only deletions can remove the root.
func (d *desktop) checkWorktreeRootAfterDeletion(worktree string, event *c.FileChangedEvent) {
	if !event.Overflow && !slices.ContainsFunc(event.Changes, func(change c.FileChange) bool { return change.Change == "deleted" }) {
		return
	}
	project := d.projectForWorktree(worktree)
	if project == nil || !d.chatWorktreeIsLocal(worktree) {
		return
	}
	i := slices.IndexFunc(project.Worktrees, func(w c.Worktree) bool { return w.ID == worktree })
	if i < 0 || project.Worktrees[i].Availability != "available" {
		return
	}
	root := project.Worktrees[i].Path
	go func() {
		if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
			mygo.RunOnMain(d.refreshProjects)
		}
	}()
}
