package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// commandRunsState is the desktop's view of each Worktree's command runs, kept
// current by Runtime events, and the toolbar menu that runs them.
type commandRunsState struct {
	runs       map[string]map[string]c.ScriptRun
	loaded     map[string]bool
	busy       map[string]bool
	subscribed bool
	open       bool
	motion     u.MorphPopoverState
}

// watchCommandRuns follows run changes for every Worktree once.
func (d *desktop) watchCommandRuns() {
	s := &d.commandRuns
	if s.subscribed || d.client == nil {
		return
	}
	s.subscribed = true
	d.client.Subscribe(func(envelope c.RuntimeEventEnvelope) {
		run := envelope.Event.ScriptRun
		if run == nil {
			return
		}
		mygo.RunOnMain(func() {
			d.acceptCommandRun(*run)
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	})
}

func (d *desktop) acceptCommandRun(run c.ScriptRun) {
	s := &d.commandRuns
	if s.runs == nil {
		s.runs = map[string]map[string]c.ScriptRun{}
	}
	if s.runs[run.WorktreeID] == nil {
		s.runs[run.WorktreeID] = map[string]c.ScriptRun{}
	}
	s.runs[run.WorktreeID][run.ScriptID] = run
}

// runningCommands counts a Worktree's live command runs.
func (d *desktop) runningCommands(worktree string) int {
	count := 0
	for _, run := range d.commandRuns.runs[worktree] {
		if run.State != "exited" {
			count++
		}
	}
	return count
}

// loadCommandRuns reads a Project's commands and a Worktree's runs.
func (d *desktop) loadCommandRuns(project, worktree string) {
	s := &d.commandRuns
	d.watchCommandRuns()
	d.reloadProjectScripts(project)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		runs, err := d.client.ListScriptRuns(ctx, worktree)
		mygo.RunOnMain(func() {
			if err != nil {
				d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.scripts"), u.ToastOptions{})
				return
			}
			if s.loaded == nil {
				s.loaded = map[string]bool{}
			}
			s.loaded[worktree] = true
			for _, run := range runs {
				d.acceptCommandRun(run)
			}
			d.window.Invalidate()
		})
	}()
}

// commandAction runs or stops a command; Runtime events carry the resulting
// state, and the reply covers a missed event.
func (d *desktop) commandAction(stop bool, worktree string, script c.ScriptDefinition) {
	s := &d.commandRuns
	key := worktree + ":" + script.ID
	if s.busy[key] {
		return
	}
	if s.busy == nil {
		s.busy = map[string]bool{}
	}
	s.busy[key] = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		input := c.ScriptRunInput{WorktreeID: worktree, ScriptID: script.ID}
		send := d.client.StartScriptRun
		if stop {
			send = d.client.StopScriptRun
		}
		run, err := send(ctx, input)
		mygo.RunOnMain(func() {
			delete(s.busy, key)
			if err != nil {
				var failure *c.RuntimeError
				if errors.As(err, &failure) && failure.Code == "SCRIPT_STOP_TIMEOUT" {
					d.toasts.Show(u.ToastError, d.tr.ScriptsStopTimeout(), u.ToastOptions{})
				} else {
					d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.scripts"), u.ToastOptions{})
				}
			} else if run != nil {
				d.acceptCommandRun(*run)
			}
			d.window.Invalidate()
		})
	}()
}

// openCommandOutput shows a command's output in the presented Chat's view.
// Every view shows the same Terminal; closing it there leaves it running.
func (d *desktop) openCommandOutput(worktree string, run c.ScriptRun) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tab := &c.TerminalTab{
		ViewTabBase:  c.ViewTabBase{ID: run.TabID, Kind: "terminal", Title: run.Name, CreatedAt: now},
		ActivePaneID: c.ScriptRunPaneID,
		Layout:       c.TerminalLayoutNode{Kind: "leaf", PaneID: c.ScriptRunPaneID},
		Panes:        []c.TerminalPaneConfig{{ID: c.ScriptRunPaneID, Target: c.TerminalExecutionTarget{Kind: "local"}, Cwd: c.TerminalCwd{Kind: "worktree"}, CreatedAt: now}},
	}
	d.changeChatView(worktree, func(current *c.ChatView) (*c.ChatView, error) {
		if viewHasTab(current, tab.ID) {
			return core.ActivateViewTab(current, tab.ID)
		}
		return core.InsertViewTab(current, tab, "")
	})
}

// commandsMenu lists a Project's commands with each one's run in this
// Worktree: start, stop, restart and output, then managing the commands.
func (d *desktop) commandsMenu(ctx *n.Context, trigger n.Element, project c.ProjectWithWorktrees, worktree string) {
	s, t, tr := &d.commandRuns, d.theme, d.tr
	local := d.chatWorktreeIsLocal(worktree) && d.worktreeAvailable(worktree)
	t.MorphPopover(ctx, &s.motion, trigger, &s.open, 360, tr.ScriptsTitle(), func() {
		n.Column(ctx).FillWidth().Padding(4).Gap(2).Children(func() {
			list := d.projectScripts(project.Project.ID)
			scripts := list.items
			switch {
			case list.failure != nil && !list.loaded:
				n.Text(ctx, tr.UserError(list.failure, "userErrors.scripts")).Wrap().Padding(12).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			case !s.loaded[worktree] || !list.loaded:
				n.Row(ctx).FillWidth().Height(64).Center().Children(func() { t.Spinner(ctx, tr.ScriptsTitle()) })
			case len(scripts) == 0:
				n.Column(ctx).FillWidth().Padding(12).Gap(4).Children(func() {
					n.Text(ctx, tr.ScriptsEmptyTitle()).FontWeight(500)
					n.Text(ctx, tr.ScriptsEmptyMenuDescription()).Wrap().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				})
			default:
				if !local {
					n.Text(ctx, tr.ScriptsLocalOnly()).Wrap().Padding(8, 10).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				}
				for _, script := range scripts {
					d.commandRow(ctx, worktree, script, local)
				}
			}
		})
		if d.popoverFooterAction(ctx, "manage-commands", "Settings02Icon", tr.ScriptsManage()) {
			s.open = false
			d.openProjectCommands(project, worktree)
		}
	}, u.MorphPopoverOptions{AlignEnd: true, Radius: u.RadiusXL, CollisionPadding: 8, Unpadded: true})
}

// commandRow presses as a whole: it starts or restarts the command, or shows
// the output of a live run. Its trailing buttons sit above that press.
func (d *desktop) commandRow(ctx *n.Context, worktree string, script c.ScriptDefinition, local bool) {
	t, tr := d.theme, d.tr
	run, ran := d.commandRuns.runs[worktree][script.ID]
	busy := d.commandRuns.busy[worktree+":"+script.ID]
	live := ran && run.State != "exited"
	dot := t.Tokens.Color("faint-foreground")
	status := ""
	switch {
	case ran && (run.State == "running" || run.State == "starting"):
		dot, status = t.Tokens.Color("git-added"), tr.ScriptsStateRunning()
	case ran && run.State == "stopping":
		dot, status = t.Tokens.Color("warning"), tr.ScriptsStateStopping()
	case ran && run.Stopped:
		status = tr.ScriptsStateStopped()
	case ran && run.ExitCode != nil:
		status = tr.ScriptsStateExited(fmt.Sprint(*run.ExitCode))
		if *run.ExitCode != 0 {
			dot = t.Tokens.Color("destructive")
		}
	}
	detail := script.Command
	if status != "" {
		detail = status + " · " + strings.TrimSpace(script.Command)
	}
	label, disabled := tr.ScriptsRun(script.Name), busy || !local
	switch {
	case live:
		label, disabled = tr.ScriptsShowOutput(script.Name), false
	case ran:
		label = tr.ScriptsRestart(script.Name)
	}
	buttons := 1
	if ran {
		buttons = 2
	}
	const buttonSize, buttonGap, inset = 28, 2, 10
	n.Box(ctx.Key(script.ID)).FillWidth().Children(func() {
		row := t.ButtonBase(ctx.Key("row"), disabled).Label(label).Description(detail).DimDisabled(false).
			FillWidth().MinHeight(40).Padding(4, float32(inset+buttons*buttonSize+(buttons-1)*buttonGap+10), 4, inset).
			Gap(10).Radius(u.RadiusLG).Justify(n.Start).AlignItems(n.Center).
			FocusRing(true).FocusRingOffset(-2).FocusRingColor(t.Tokens.Color("ring"))
		if !disabled {
			if row.Pressed() {
				row.Background(t.Tokens.Color("state-active"))
			} else if row.Hovered() || row.FocusVisible() {
				row.Background(t.Tokens.Color("state-hover"))
			}
		}
		row.Children(func() {
			n.Box(ctx).Size(8, 8).Shrink(0).Radius(8 / 2.0).Background(dot).AccessHidden(true)
			n.Column(ctx).Grow(1).MinWidth(0).Children(func() {
				n.Text(ctx, script.Name).SingleLine().MinWidth(0)
				n.Text(ctx, detail).SingleLine().MinWidth(0).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			})
		})
		if row.Clicked() {
			if live {
				d.commandRuns.open = false
				d.openCommandOutput(worktree, run)
			} else {
				d.commandAction(false, worktree, script)
			}
		}
		n.Row(ctx).Absolute().Top(0).Bottom(0).Right(inset).ZIndex(1).Gap(buttonGap).AlignItems(n.Center).Children(func() {
			button := func(key, label string, disabled bool, icon *n.SVG, color ...string) bool {
				b := t.Button(ctx.Key(key), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-sm", Disabled: disabled, Children: func() {
					glyph := n.Icon(ctx, icon).Size(16, 16)
					if len(color) > 0 {
						glyph.TextColor(t.Tokens.Color(color[0]))
					}
				}})
				t.Tooltip(ctx, b, label)
				return b.Clicked()
			}
			if ran && button("output", tr.ScriptsShowOutput(script.Name), false, icons.Get("ComputerTerminal01Icon", false)) {
				d.commandRuns.open = false
				d.openCommandOutput(worktree, run)
			}
			switch {
			case live:
				if button("stop", tr.ScriptsStop(script.Name), busy || run.State == "stopping", icons.Filled("StopIcon"), "destructive") {
					d.commandAction(true, worktree, script)
				}
			case ran:
				if button("restart", tr.ScriptsRestart(script.Name), busy || !local, icons.Get("ReloadIcon", false)) {
					d.commandAction(false, worktree, script)
				}
			default:
				if button("run", tr.ScriptsRun(script.Name), busy || !local, icons.Get("PlayIcon", false)) {
					d.commandAction(false, worktree, script)
				}
			}
		})
	})
}
