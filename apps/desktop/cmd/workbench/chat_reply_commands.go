package main

import (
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
			read.command.ThreadID, read.command.MessageID = state.replyThread, state.replyID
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

const (
	// commandRowHeight is the least height of the row below a command, which
	// starts commandRowMargin below the block.
	commandRowHeight = 28
	commandRowMargin = 2
	// commandLineGap parts both ends of the connecting line from what they
	// point at.
	commandLineGap = 4
)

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
// runs, and turns into the button that stops it under the pointer.
func (d *desktop) runReplyCommandButton(ctx *n.Context, state *chatMarkdownState, command chatReplyCommand) {
	t, tr := d.theme, d.tr
	run, ran := d.commandRuns.runs[state.worktree][command.id]
	live := ran && run.State != "exited"
	// Nothing can be asked while Runtime answers or the command is stopping.
	waiting := d.commandRuns.busy[state.worktree+":"+command.id] || run.State == "stopping"
	if epoch, read := d.commandRuns.epochs[state.worktree]; (!read || epoch != d.worktreeConnectionEpoch(state.worktree)) && d.worktreeReachable(state.worktree) {
		// An SSH host keeps its runs while Hearth restarts, and a command may
		// have ended while the host was out of reach.
		d.watchCommandRuns()
		d.loadWorktreeRuns(state.worktree)
	}
	label := tr.ChatCommandRun()
	if live {
		label = tr.ChatCommandStop()
	}
	control := n.Box(ctx.Key("run-command"))
	hovered := control.Hovered()
	// The click that started the command leaves the pointer on the button. It
	// has to come back before it can stop the command, so a double click does
	// not, and the spinner shows.
	if !hovered && state.startedCommand == command.id {
		state.startedCommand = ""
	}
	fresh := state.startedCommand == command.id
	control.Children(func() {
		button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs", Disabled: waiting, Children: func() {
			switch {
			case !live && !waiting:
				n.Icon(ctx, icons.Get("PlayIcon", false)).Size(14, 14).AccessHidden(true)
			case hovered && !waiting && !fresh:
				n.Icon(ctx, icons.Filled("StopIcon")).Size(14, 14).TextColor(t.Tokens.Color("destructive")).AccessHidden(true)
			default:
				t.Spinner(ctx, "").Size(14, 14).AccessHidden(true)
			}
		}})
		if !fresh {
			t.Tooltip(ctx, button, label)
		}
		switch {
		case !button.Clicked():
		case !live:
			state.startedCommand = command.id
			d.startReplyCommand(state, command, button)
		case !fresh:
			d.sendCommand(c.ScriptRunInput{WorktreeID: state.worktree, ScriptID: command.id}, d.client.StopScriptRun, tr.ErrorTitlesStopCommand())
		}
	})
}

// markReply notes that a row stands below a command of a Chat message.
func (s *commandRunsState) markReply(message, command string) {
	if s.replies == nil {
		s.replies = map[string]map[string]bool{}
	}
	if s.replies[message] == nil {
		s.replies[message] = map[string]bool{}
	}
	s.replies[message][command] = true
}

// startReplyCommand runs a command and keeps its button in place.
func (d *desktop) startReplyCommand(state *chatMarkdownState, command chatReplyCommand, button n.Element) {
	// The row that appears must not move what the reader looks at.
	if state.hold != nil {
		state.hold(button)
	}
	d.watchCommandRuns()
	d.commandRuns.markReply(state.replyID, command.id)
	input := c.ScriptRunInput{WorktreeID: state.worktree, ScriptID: command.id, Reply: &command.command}
	d.sendCommand(input, d.client.StartScriptRun, d.tr.ErrorTitlesRunCommand())
}

// commandConnector draws the line that ties a run's row to the command above:
// down from its block and, with a round corner, to the middle of the row, with
// the same gap at both ends.
func commandConnector(ctx *n.Context, color n.Color) {
	const radius = 6
	const top = commandLineGap - commandRowMargin
	n.Box(ctx).Size(12, commandRowHeight/2+.5-top).Margin(top, 0, 0, 0).AlignSelf(n.Start).Shrink(0).AccessHidden(true).Draw(func(p *n.Painter, r n.Rect) {
		// Only the bottom left corner of the outline lies within the box.
		p.Clip(r, 0, func() {
			p.Stroke(n.Rect{X: r.X, Y: r.Y - 2*radius, W: r.W + 2*radius, H: r.H + 2*radius}, color, radius, 1)
		})
	})
}

// levelWithIcon raises a label a little. Fonts leave more room above their
// glyphs than below, so a centered label looks lower than the icon beside it.
func (d *desktop) levelWithIcon(label n.Element) n.Element {
	return label.Translate(0, -.05*d.theme.UIFontSize)
}

// replyCommandRow follows a command once it has run: its output, how it ended
// and, when the agent does not have the result, a button that gives it.
func (d *desktop) replyCommandRow(ctx *n.Context, state *chatMarkdownState, command chatReplyCommand) {
	run, ran := d.commandRuns.runs[state.worktree][command.id]
	busy := d.commandRuns.busy[state.worktree+":"+command.id]
	// The row stands from the click on, while the scroll position is held.
	if !ran && !busy {
		return
	}
	d.commandRuns.markReply(state.replyID, command.id)
	t, tr := d.theme, d.tr
	input := c.ScriptRunInput{WorktreeID: state.worktree, ScriptID: command.id}
	note := func(text, color string) {
		d.levelWithIcon(n.Text(ctx, text)).SingleLine().MinWidth(0).FontSize(t.UIFontSize - 1.2).TextColor(t.Tokens.Color(color)).FontFeatures("tnum").Unselectable()
	}
	n.Row(ctx.Key("command-run")).MaxWidthPercent(100).MinHeight(commandRowHeight).Margin(commandRowMargin, 0, 0, 0).Padding(0, 0, 0, 14).Gap(commandLineGap).AlignItems(n.Center).Children(func() {
		commandConnector(ctx, t.Tokens.Color("muted-foreground").Alpha(.45))
		// Stopping a command ends its Terminal, so nothing is left to show.
		if !run.Stopped && !run.OutputReleased {
			// The icon's own margin is part of the gap to the line.
			const iconInset = 2
			if t.Button(ctx.Key("output"), u.ButtonOptions{Label: tr.ChatCommandViewOutput(), Variant: u.ButtonGhost, Size: "sm", Disabled: !ran, Children: func() {
				n.Icon(ctx, icons.Get("ComputerTerminal01Icon", false)).Size(14, 14).AccessHidden(true)
				d.levelWithIcon(n.Text(ctx, tr.ChatCommandViewOutput())).SingleLine()
			}}).Padding(0, 6, 0, commandLineGap-iconInset).Margin(0, 0, 0, -commandLineGap).Shrink(0).Clicked() {
				d.openReplyCommandOutput(state.worktree, run)
			}
		}
		switch {
		case run.State == "stopping":
			note(tr.ScriptsStateStopping(), "muted-foreground")
		case run.Stopped:
			note(tr.ScriptsStateStopped(), "muted-foreground")
		case run.ExitCode != nil && *run.ExitCode != 0:
			note(commandOutcome(tr, *run.ExitCode), "destructive")
		case run.OutputReleased:
			// Without the button, nothing else would stand in the row.
			note(tr.ChatResponseDone(), "muted-foreground")
		}
		switch run.Handover {
		case c.ScriptHandoverHeld, c.ScriptHandoverFailed:
			if run.Handover == c.ScriptHandoverFailed {
				note(tr.ChatCommandNotHandedOver(), "muted-foreground")
			} else if run.SecretsMasked {
				note(tr.ChatCommandSecretsMasked(), "muted-foreground")
			}
			if t.Button(ctx.Key("hand-over"), u.ButtonOptions{Label: tr.ChatCommandHandOver(), Variant: u.ButtonGhost, Size: "sm", Disabled: busy, Children: func() {
				d.levelWithIcon(n.Text(ctx, tr.ChatCommandHandOver())).SingleLine()
				n.Icon(ctx, chatSendGlyph).Size(14, 14).AccessHidden(true)
			}}).PaddingX(6).Shrink(0).Clicked() {
				d.sendCommand(input, d.client.HandOverScriptRun, tr.ErrorTitlesHandOverCommand())
			}
		}
	})
}

// openReplyCommandOutput shows the Terminal of a reply's command beside its
// Chat. Closing that Tab releases the output of a finished command.
func (d *desktop) openReplyCommandOutput(worktree string, run c.ScriptRun) {
	tab := d.commandOutputTab(worktree, run)
	d.openViewTab(worktree, func(current *c.ChatView) (*c.ChatView, error) { return core.OpenViewSidebarTab(current, tab) })
}

// resultRun finds the run whose result a Chat message carried to the agent,
// while its output can still be shown.
func (s *commandRunsState) resultRun(worktree, message string) (c.ScriptRun, bool) {
	for _, run := range s.runs[worktree] {
		if run.ResultMessageID == message && !run.OutputReleased {
			return run, true
		}
	}
	return c.ScriptRun{}, false
}

// commandResult reads the command result that an entry's message handed to the
// agent, if that is what it holds.
func (e chatTimelineEntry) commandResult() (c.CommandResult, bool) {
	if e.message == nil || e.message.Role != "user" {
		return c.CommandResult{}, false
	}
	return c.ReadCommandResult(e.message.Content)
}

// placeChatCommandResults puts each command result that began a Turn below that
// Turn's header, right above what the agent answers.
func placeChatCommandResults(rows []chatTurnRow) {
	for i := 0; i+1 < len(rows); i++ {
		header := rows[i+1]
		if !chatCommandResultRow(rows[i]) || header.kind != "working" && header.kind != "worked" {
			continue
		}
		rows[i], rows[i+1] = header, rows[i]
		// The rows the header folds no longer touch it.
		if i+2 < len(rows) {
			rows[i+2].headed = false
		}
		i++
	}
}

func chatCommandResultRow(row chatTurnRow) bool {
	if row.kind != "" || row.entry == nil {
		return false
	}
	_, ok := row.entry.commandResult()
	return ok
}

// chatCommandResult names the command that the reply below it answers and how
// it ended, tied to that reply by a line. An arrow opens the command's Terminal
// for as long as that is kept.
func (d *desktop) chatCommandResult(ctx *n.Context, id, worktree, message string, result c.CommandResult) {
	const (
		// lineLeft puts the line above the reply's first letter.
		lineLeft = 7
		radius   = 6
		// below is how far the line reaches into the space above the reply's
		// first letters, which leaves the same gap there as before the icon.
		below = 3
	)
	t, tr := d.theme, d.tr
	n.Row(ctx.Key(id)).FillWidth().MinWidth(0).Height(commandRowHeight).Padding(0, 0, 0, lineLeft).AlignItems(n.Center).TextColor(t.Tokens.Color("faint-foreground")).Children(func() {
		color := t.Tokens.Color("muted-foreground").Alpha(.45)
		n.Box(ctx).Size(12, commandRowHeight/2+.5).AlignSelf(n.End).Shrink(0).AccessHidden(true).Draw(func(p *n.Painter, r n.Rect) {
			// Only the top left corner of the outline lies within the clip.
			r.H += below
			p.Clip(r, 0, func() {
				p.Stroke(n.Rect{X: r.X, Y: r.Y, W: r.W + 2*radius, H: r.H + 2*radius}, color, radius, 1)
			})
		})
		n.Icon(ctx, icons.Get("ComputerTerminal01Icon", false)).Size(16, 16).Margin(0, 7, 0, commandLineGap).Shrink(0).AccessHidden(true)
		command := d.levelWithIcon(n.Text(ctx, chatQueueExcerpt(result.Command))).SingleLine().MinWidth(0)
		t.TooltipIfTruncated(ctx, command, command, result.Command)
		tone := "faint-foreground"
		if result.ExitCode != 0 {
			tone = "destructive"
		}
		d.levelWithIcon(n.Text(ctx, commandOutcome(tr, result.ExitCode))).SingleLine().Margin(0, 0, 0, 10).Shrink(0).FontSize(t.UIFontSize - 1.2).FontFeatures("tnum").TextColor(t.Tokens.Color(tone))
		if run, kept := d.commandRuns.resultRun(worktree, message); kept {
			open := t.Button(ctx.Key("output"), u.ButtonOptions{Label: tr.ChatCommandViewOutput(), Variant: u.ButtonGhost, Size: "icon-xs", Children: func() {
				n.Icon(ctx, icons.Get("ArrowRight01Icon", false)).Size(14, 14).AccessHidden(true)
			}}).Margin(0, 0, 0, 4).Shrink(0)
			if t.Tooltip(ctx, open, tr.ChatCommandViewOutput()).Clicked() {
				d.openReplyCommandOutput(worktree, run)
			}
		}
	})
}
