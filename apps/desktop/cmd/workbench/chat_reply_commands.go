package main

import (
	"fmt"
	"runtime"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	n "github.com/egoist/mygo/ui"
)

// chatReplyCommand is what one code block of a reply was read as.
type chatReplyCommand struct {
	source  string // the block's text, whose change makes the reading stale
	id      string // the run's command ID
	command c.ReplyCommand
	ok      bool
}

// runnableReply names the Chat whose commands in message the person can run, or
// nothing. Only a finished answer counts: reasoning, notes between steps and
// plans tell what the agent itself does.
func (d *desktop) runnableReply(view *chatView, message c.ChatMessage) string {
	thread := view.snapshot.Thread
	if message.Role != "assistant" || message.Status != "done" || message.Stream != "assistant" || message.Phase == "commentary" || message.ProposedPlan ||
		view.agentTranscript || thread.ArchivedAt != nil || view.snapshot.Execution.TranscriptOnly() ||
		!d.worktreeReachable(thread.WorktreeID) || !d.worktreeAvailable(thread.WorktreeID) {
		return ""
	}
	return thread.ID
}

// replyCommand reads the code block at key as a command, once per text.
func (d *desktop) replyCommand(state *chatMarkdownState, key int, language, source string) (chatReplyCommand, bool) {
	if state.replyThread == "" {
		return chatReplyCommand{}, false
	}
	read, known := state.commands[key]
	if !known || read.source != source {
		read = chatReplyCommand{source: source}
		// A command on an SSH host runs in that host's POSIX shell.
		read.command, read.ok = core.ReplyCommand(language, source, runtime.GOOS == "windows" && state.localImages)
		if read.ok {
			read.command.ThreadID = state.replyThread
			read.id = c.ReplyCommandID(state.replyThread, state.replyID, key, read.command.Command)
		}
		if state.commands == nil {
			state.commands = map[int]chatReplyCommand{}
		}
		state.commands[key] = read
	}
	return read, read.ok
}

// commandLineHeight is the height of a command's buttons, on which its first
// line is centered.
const commandLineHeight = 24

// markdownCommand shows a block of commands: as wide as its text, with the
// buttons at the end of the first line. Text too wide for the message scrolls
// sideways. A run shows below the block, whose size it leaves alone.
func (d *desktop) markdownCommand(ctx *n.Context, state *chatMarkdownState, key int, value string, command chatReplyCommand, runnable bool) {
	t := d.theme
	const inset = 6
	linePadding := (commandLineHeight - t.CodeFontSize - 8) / 2
	n.Column(ctx).FillWidth().MinWidth(0).AlignItems(n.Start).Children(func() {
		n.Row(ctx).MaxWidthPercent(100).MinWidth(0).Padding(inset, 8, 0, 12).Gap(8).AlignItems(n.Start).
			Radius(u.RadiusLG).Background(t.Tokens.Color("sunken")).TextColor(t.Tokens.Color("foreground")).Clip().Children(func() {
			// The scroll bar lies in the inset below the text, not on it.
			n.ScrollHorizontal(ctx).MinWidth(0).Shrink(1).Padding(linePadding, 0, linePadding+inset, 0).TrackScroll(state.codeScroll(key)).Children(func() {
				d.codeText(ctx, value).NoWrap()
			})
			n.Row(ctx).Shrink(0).Margin(0, 0, inset, 0).Gap(2).Children(func() {
				if runnable {
					d.runReplyCommandButton(ctx, state, command)
				}
				d.codeCopyButton(ctx, state, key, value)
			})
		})
		if runnable {
			d.replyCommandRow(ctx, state, command)
		}
	})
}

// runReplyCommandButton runs a reply's command. It spins while the command
// runs, which its row below can stop.
func (d *desktop) runReplyCommandButton(ctx *n.Context, state *chatMarkdownState, command chatReplyCommand) {
	t, tr := d.theme, d.tr
	run, ran := d.commandRuns.runs[state.worktree][command.id]
	busy := d.commandRuns.busy[state.worktree+":"+command.id]
	live := ran && run.State != "exited"
	if live && d.commandRuns.epochs[state.worktree] != d.worktreeConnectionEpoch(state.worktree) {
		// The host was out of reach, and the command may have ended meanwhile.
		d.loadWorktreeRuns(state.worktree)
	}
	button := t.Button(ctx.Key("run-command"), u.ButtonOptions{Label: tr.ChatCommandRun(), Variant: u.ButtonGhost, Size: "icon-xs", Disabled: live || busy, Children: func() {
		if live || busy {
			t.Spinner(ctx, tr.ScriptsStateRunning()).Size(14, 14)
			return
		}
		n.Icon(ctx, icons.Get("PlayIcon", false)).Size(14, 14)
	}})
	if !t.Tooltip(ctx, button, tr.ChatCommandRun()).Clicked() {
		return
	}
	// The row that appears must not move what the reader looks at.
	if state.hold != nil {
		state.hold(button)
	}
	d.watchCommandRuns()
	s := &d.commandRuns
	if s.replies == nil {
		s.replies = map[string]map[string]bool{}
	}
	if s.replies[state.replyID] == nil {
		s.replies[state.replyID] = map[string]bool{}
	}
	s.replies[state.replyID][command.id] = true
	input := c.ScriptRunInput{WorktreeID: state.worktree, ScriptID: command.id, Reply: &command.command}
	d.sendCommand(input, d.client.StartScriptRun, tr.ErrorTitlesRunCommand())
}

// replyCommandRow follows a command once it has run: its output, how it ended
// and whether the agent has the result.
func (d *desktop) replyCommandRow(ctx *n.Context, state *chatMarkdownState, command chatReplyCommand) {
	run, ran := d.commandRuns.runs[state.worktree][command.id]
	busy := d.commandRuns.busy[state.worktree+":"+command.id]
	// The row stands from the click on, while the scroll position is held.
	if !ran && !busy {
		return
	}
	t, tr := d.theme, d.tr
	live := run.State != "exited"
	input := c.ScriptRunInput{WorktreeID: state.worktree, ScriptID: command.id}
	note := func(text, color string) {
		n.Text(ctx, text).SingleLine().MinWidth(0).FontSize(t.UIFontSize - 1.2).TextColor(t.Tokens.Color(color)).FontFeatures("tnum").Unselectable()
	}
	n.Row(ctx.Key("command-run")).MaxWidthPercent(100).MinHeight(28).Margin(2, 0, 0, 0).Gap(6).AlignItems(n.Center).Children(func() {
		// Stopping a command ends its Terminal, so nothing is left to show.
		if !run.Stopped {
			if t.Button(ctx.Key("output"), u.ButtonOptions{Label: tr.ChatCommandViewOutput(), Variant: u.ButtonGhost, Size: "sm", Disabled: !ran, Children: func() {
				n.Icon(ctx, icons.Get("ComputerTerminal01Icon", false)).Size(14, 14).AccessHidden(true)
				n.Text(ctx, tr.ChatCommandViewOutput()).SingleLine()
			}}).Shrink(0).Clicked() {
				tab := d.commandOutputTab(state.worktree, run)
				d.openViewTab(state.worktree, func(current *c.ChatView) (*c.ChatView, error) { return core.OpenViewSidebarTab(current, tab) })
			}
		}
		switch {
		case run.State == "stopping":
			note(tr.ScriptsStateStopping(), "muted-foreground")
		case live:
			stop := t.Button(ctx.Key("stop"), u.ButtonOptions{Label: tr.ChatCommandStop(), Variant: u.ButtonGhost, Size: "icon-xs", Disabled: busy || !ran, Children: func() {
				n.Icon(ctx, icons.Filled("StopIcon")).Size(14, 14)
			}})
			if t.Tooltip(ctx, stop, tr.ChatCommandStop()).Clicked() {
				d.sendCommand(input, d.client.StopScriptRun, tr.ErrorTitlesStopCommand())
			}
		case run.Stopped:
			note(tr.ScriptsStateStopped(), "muted-foreground")
		case run.ExitCode != nil && *run.ExitCode != 0:
			note(tr.ChatResponseExitCode()+" "+fmt.Sprint(*run.ExitCode), "destructive")
		}
		switch run.Handover {
		case c.ScriptHandoverSent:
			note(tr.ChatCommandHandedOver(), "muted-foreground")
		case c.ScriptHandoverHeld, c.ScriptHandoverFailed:
			if run.Handover == c.ScriptHandoverFailed {
				note(tr.ChatCommandNotHandedOver(), "muted-foreground")
			} else if run.SecretsMasked {
				note(tr.ChatCommandSecretsMasked(), "muted-foreground")
			}
			if t.Button(ctx.Key("hand-over"), u.ButtonOptions{Label: tr.ChatCommandHandOver(), Variant: u.ButtonOutline, Size: "sm", Disabled: busy}).Shrink(0).Clicked() {
				d.sendCommand(input, d.client.HandOverScriptRun, tr.ErrorTitlesHandOverCommand())
			}
		}
	})
}
