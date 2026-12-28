package main

import (
	"context"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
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
	runs   map[string]map[string]c.ScriptRun
	loaded map[string]bool
	// epochs holds the connection epoch each Worktree's runs were read in; a
	// host that comes back may have ended some meanwhile.
	epochs map[string]uint64
	// failures holds why a Worktree's runs could not be read.
	failures map[string]error
	// missing holds, per Worktree, the commands whose working directory that
	// Worktree lacks, so they cannot start there.
	missing map[string]map[string]bool
	// ports holds, per Worktree, the ports each running command listens on.
	// They are read while the menu is open or the toolbar button is hovered.
	ports   map[string]map[string][]c.ListeningPort
	portsAt map[string]time.Time
	// portsTarget is the Worktree whose ports are followed.
	portsTarget string
	portsBusy   bool
	portsTimer  *time.Timer
	busy        map[string]bool
	// replies holds, per Chat message, the commands run from it. Each adds a
	// row below the command, which changes the message's height.
	replies    map[string]map[string]bool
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
	// The reply to starting a quick command can come after the event that
	// it ended.
	if known := s.runs[run.WorktreeID][run.ScriptID]; known.StartedAt == run.StartedAt && known.State == "exited" && run.State != "exited" {
		return
	}
	// An ended run's ports are free for any other server, so they never
	// carry over to the next run.
	if run.State == "exited" || s.runs[run.WorktreeID][run.ScriptID].StartedAt != run.StartedAt {
		delete(s.ports[run.WorktreeID], run.ScriptID)
	}
	s.runs[run.WorktreeID][run.ScriptID] = run
}

// runningCommands counts a Project's commands running in a Worktree. Those run
// from a Chat's reply show there instead.
func (d *desktop) runningCommands(worktree string) int {
	count := 0
	for id, run := range d.commandRuns.runs[worktree] {
		if run.State != "exited" && !c.IsReplyCommand(id) {
			count++
		}
	}
	return count
}

// loadCommandRuns reads a Project's commands and a Worktree's runs.
func (d *desktop) loadCommandRuns(project, worktree string) {
	d.watchCommandRuns()
	d.reloadProjectScripts(project)
	if !d.worktreeReachable(worktree) {
		return
	}
	d.loadScriptAvailability(worktree)
	d.loadWorktreeRuns(worktree)
}

// loadWorktreeRuns reads a Worktree's runs.
func (d *desktop) loadWorktreeRuns(worktree string) {
	s := &d.commandRuns
	if s.epochs == nil {
		s.epochs = map[string]uint64{}
	}
	s.epochs[worktree] = d.worktreeConnectionEpoch(worktree)
	known := slices.Collect(maps.Keys(s.runs[worktree]))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		runs, err := d.client.ListScriptRuns(ctx, worktree)
		mygo.RunOnMain(func() {
			if s.loaded == nil {
				s.loaded, s.failures = map[string]bool{}, map[string]error{}
			}
			if s.failures[worktree] = err; err != nil {
				d.window.Invalidate()
				return
			}
			s.loaded[worktree] = true
			// A host can lose its runs while it is out of reach.
			for _, id := range known {
				if !slices.ContainsFunc(runs, func(run c.ScriptRun) bool { return run.ScriptID == id }) {
					delete(s.runs[worktree], id)
				}
			}
			for _, run := range runs {
				d.acceptCommandRun(run)
			}
			d.window.Invalidate()
		})
	}()
}

// loadScriptAvailability reads which commands can start in a Worktree. A
// failed read leaves the last answer: starting a command still reports why
// it cannot run.
func (d *desktop) loadScriptAvailability(worktree string) {
	if d.client == nil || worktree == "" {
		return
	}
	s := &d.commandRuns
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		list, err := d.client.ScriptAvailability(ctx, worktree)
		if err != nil {
			return
		}
		next := map[string]bool{}
		for _, item := range list {
			if item.DirectoryMissing {
				next[item.ScriptID] = true
			}
		}
		mygo.RunOnMain(func() {
			if previous, known := s.missing[worktree]; known && maps.Equal(previous, next) {
				return
			}
			if s.missing == nil {
				s.missing = map[string]map[string]bool{}
			}
			s.missing[worktree] = next
			d.window.Invalidate()
		})
	}()
}

// commandPortsInterval is how often ports are read while the menu is open.
const commandPortsInterval = 3 * time.Second

// refreshCommandPorts keeps the ports of the Worktree's running commands
// current: it reads them unless they were read recently, and while the menu
// stays open it reads again on an interval, since a server often listens only
// seconds after its command starts. The Worktree asked for last is the one
// followed.
func (d *desktop) refreshCommandPorts(worktree string) {
	s := &d.commandRuns
	if s.portsTarget != worktree {
		s.portsTarget = worktree
		s.stopPortsTimer()
	}
	if d.client == nil || s.portsBusy || d.runningCommands(worktree) == 0 || !d.worktreeReachable(worktree) {
		return
	}
	if wait := commandPortsInterval - time.Since(s.portsAt[worktree]); wait > 0 {
		if s.open && s.portsTimer == nil {
			d.schedulePortsRead(wait)
		}
		return
	}
	s.stopPortsTimer()
	s.portsBusy = true
	// Runs are told apart by their start, so ports read for a run that ended
	// meanwhile are not shown on the next.
	started := map[string]string{}
	for id, run := range s.runs[worktree] {
		started[id] = run.StartedAt
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		list, err := d.client.ScriptRunPorts(ctx, worktree)
		mygo.RunOnMain(func() {
			s.portsBusy = false
			if s.portsAt == nil {
				s.portsAt = map[string]time.Time{}
			}
			s.portsAt[worktree] = time.Now()
			if err == nil && s.acceptPorts(worktree, started, list) {
				d.window.Invalidate()
			}
			if s.open {
				d.refreshCommandPorts(s.portsTarget)
			}
		})
	}()
}

// schedulePortsRead refreshes the followed Worktree after wait if the menu is
// still open.
func (d *desktop) schedulePortsRead(wait time.Duration) {
	s := &d.commandRuns
	var timer *time.Timer
	timer = time.AfterFunc(wait, func() {
		mygo.RunOnMain(func() {
			// A timer stopped after it fired has been replaced.
			if s.portsTimer != timer {
				return
			}
			s.portsTimer = nil
			if s.open {
				d.refreshCommandPorts(s.portsTarget)
			}
		})
	})
	s.portsTimer = timer
}

func (s *commandRunsState) stopPortsTimer() {
	if s.portsTimer != nil {
		s.portsTimer.Stop()
		s.portsTimer = nil
	}
}

// acceptPorts keeps the ports read for runs that are still the ones started
// at the given times, and reports whether what is shown changed.
func (s *commandRunsState) acceptPorts(worktree string, started map[string]string, list []c.ScriptRunPorts) bool {
	next := map[string][]c.ListeningPort{}
	for _, item := range list {
		run, ok := s.runs[worktree][item.ScriptID]
		if ok && run.State != "exited" && run.StartedAt == started[item.ScriptID] && len(item.Ports) > 0 {
			next[item.ScriptID] = item.Ports
		}
	}
	if maps.EqualFunc(s.ports[worktree], next, slices.Equal) {
		return false
	}
	if s.ports == nil {
		s.ports = map[string]map[string][]c.ListeningPort{}
	}
	s.ports[worktree] = next
	return true
}

// commandPortsSummary names each running command's ports, for the toolbar
// button's tooltip: "dev :5173 · api :8080".
func (d *desktop) commandPortsSummary(worktree string) string {
	var parts []string
	for id, ports := range d.commandRuns.ports[worktree] {
		run, ok := d.commandRuns.runs[worktree][id]
		if !ok || run.State == "exited" || c.IsReplyCommand(id) {
			continue
		}
		labels := make([]string, len(ports))
		for i, port := range ports {
			labels[i] = ":" + strconv.Itoa(port.Port)
		}
		parts = append(parts, run.Name+" "+strings.Join(labels, " "))
	}
	slices.Sort(parts)
	return strings.Join(parts, " · ")
}

// maxPortChips is how many ports a row names before gathering the rest.
const maxPortChips = 3

const (
	portChipPadding = 6
	portChipGap     = 6
)

// visiblePorts returns the first ports, up to limit, and a count of the others.
func visiblePorts(ports []c.ListeningPort, limit int) ([]c.ListeningPort, string) {
	if len(ports) <= limit {
		return ports, ""
	}
	return ports[:limit], "+" + strconv.Itoa(len(ports)-limit)
}

// portChipsWidth is the width of a row's ports with up to limit of them named.
func (d *desktop) portChipsWidth(ctx *n.Context, ports []c.ListeningPort, limit int) float32 {
	shown, extra := visiblePorts(ports, limit)
	texts := make([]string, 0, len(shown)+1)
	for _, port := range shown {
		texts = append(texts, ":"+strconv.Itoa(port.Port))
	}
	if extra != "" {
		texts = append(texts, extra)
	}
	width := float32(max(0, len(texts)-1)) * portChipGap
	for _, text := range texts {
		w, _ := ctx.MeasureText(0, n.Span{Text: text, Font: d.theme.UIFont, Size: d.theme.CaptionFontSize(), Weight: 500, Features: "tnum"})
		width += w + 2*portChipPadding
	}
	return width
}

func portAddress(port c.ListeningPort) string {
	return net.JoinHostPort(port.Host, strconv.Itoa(port.Port))
}

// portOpens reports whether using the port opens its page rather than copying
// its address. The Browser opens in the presented Chat's view, so it needs one
// that can take a new Tab.
func (d *desktop) portOpens(port c.ListeningPort) bool {
	if port.URL == "" || !d.browser.available {
		return false
	}
	session := d.presentedChatView()
	return session != nil && !d.worktreeBusy(session.WorktreeID)
}

// usePort opens a port that serves a page in the Browser, after dismiss closes
// the popover naming it, and copies the address of any other.
func (d *desktop) usePort(port c.ListeningPort, dismiss func()) {
	if d.portOpens(port) {
		dismiss()
		d.openWebServer(c.WorktreeWebServer{URL: port.URL, Port: port.Port})
		return
	}
	address := portAddress(port)
	mygo.Clipboard.WriteText(address)
	d.toasts.Show(u.ToastSuccess, d.tr.ScriptsPortCopied(address), u.ToastOptions{})
}

// portChips draws a row's ports up to limit, with a menu of them all when there
// are more.
func (d *desktop) portChips(ctx *n.Context, ports []c.ListeningPort, limit int, dismiss func()) {
	shown, extra := visiblePorts(ports, limit)
	for _, port := range shown {
		label := d.tr.ScriptsCopyPort(portAddress(port))
		if d.portOpens(port) {
			label = d.tr.ScriptsOpenPort(portAddress(port))
		}
		text := ":" + strconv.Itoa(port.Port)
		chip := d.portChip(ctx.Key("port-"+text), text, label, false)
		if d.theme.Tooltip(ctx, chip, label).Clicked() {
			d.usePort(port, dismiss)
		}
	}
	if extra == "" {
		return
	}
	anchor := n.Box(ctx.Key("all-ports")).Shrink(0)
	menu := n.Local(anchor, "menu", func() u.ContextMenuState {
		return u.ContextMenuState{Above: true, FitContent: true, MinWidth: 168, ListMaxHeight: 280}
	})
	anchor.Children(func() {
		label := d.tr.ScriptsAllPorts(len(ports))
		more := d.portChip(ctx.Key("more"), extra, label, menu.Open).HasPopup(n.PopupMenu).Expanded(menu.Open)
		d.theme.TooltipWithOptions(ctx, more, label, u.TooltipOptions{Hidden: menu.Open})
		chosen := d.theme.ContextMenuDynamic(ctx, menu, more, func(bool) []u.ContextMenuAction {
			actions := make([]u.ContextMenuAction, len(ports))
			for i, port := range ports {
				// The icon tells opening from copying.
				icon := "Copy01Icon"
				if d.portOpens(port) {
					icon = "Globe02Icon"
				}
				actions[i] = u.ContextMenuAction{ID: strconv.Itoa(port.Port), Label: portAddress(port), Icon: icon}
			}
			return actions
		})
		for _, port := range ports {
			if chosen == strconv.Itoa(port.Port) {
				d.usePort(port, dismiss)
			}
		}
	})
}

func (d *desktop) portChip(ctx *n.Context, text, label string, active bool) n.Element {
	t := d.theme
	fill := t.Tokens.Color("well")
	chip := t.ButtonBase(ctx, false).Label(label).Shrink(0).Height(22).PaddingX(portChipPadding).Radius(u.RadiusMD).
		Background(fill).TextColor(t.Tokens.Color("muted-foreground")).FontSize(t.CaptionFontSize()).
		FocusRing(true).FocusRingColor(t.Tokens.Color("ring"))
	if active || chip.Hovered() || chip.Pressed() {
		chip.Background(t.Tokens.Color("state-hover").Over(fill)).TextColor(t.Tokens.Color("foreground"))
	}
	return chip.Children(func() { n.Text(ctx, text).SingleLine().FontFeatures("tnum") })
}

// commandAction runs or stops a command; Runtime events carry the resulting
// state, and the reply covers a missed event.
func (d *desktop) commandAction(stop bool, worktree string, script c.ScriptDefinition) {
	input := c.ScriptRunInput{WorktreeID: worktree, ScriptID: script.ID}
	if stop {
		d.sendCommand(input, d.client.StopScriptRun, d.tr.ErrorTitlesStopCommand())
		return
	}
	d.sendCommand(input, d.client.StartScriptRun, d.tr.ErrorTitlesRunCommand())
}

// sendCommand asks Runtime to change a command's run, one request at a time
// per command. A failure shows under title.
func (d *desktop) sendCommand(input c.ScriptRunInput, send func(context.Context, c.ScriptRunInput) (*c.ScriptRun, error), title string) {
	s := &d.commandRuns
	key := input.WorktreeID + ":" + input.ScriptID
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
		run, err := send(ctx, input)
		mygo.RunOnMain(func() {
			delete(s.busy, key)
			if err != nil {
				d.toastError(title, err, "userErrors.scripts")
			} else if run != nil {
				d.acceptCommandRun(*run)
			}
			d.window.Invalidate()
		})
	}()
}

// stoppableCommands lists the live runs of a Project's commands in a Worktree
// that are not stopping yet, including those of commands deleted since they
// started.
func (d *desktop) stoppableCommands(worktree string) []string {
	var scripts []string
	for id, run := range d.commandRuns.runs[worktree] {
		if run.State != "exited" && run.State != "stopping" && !c.IsReplyCommand(id) && !d.commandRuns.busy[worktree+":"+id] {
			scripts = append(scripts, id)
		}
	}
	return scripts
}

// commandOutcome says in words how a command ended, with the exit code of a
// failure. Codes from 126 have a fixed meaning in a shell, where a program
// ended by a signal reports 128 plus that signal; 9009 is how cmd.exe reports
// an unknown command.
func commandOutcome(tr i18n.Translator, code int) string {
	text := strconv.Itoa(code)
	if c.CommandInterrupted(code) {
		return tr.ChatCommandInterrupted(text)
	}
	switch code {
	case 0:
		return tr.ChatResponseDone()
	case 126:
		return tr.ChatCommandNotExecutable(text)
	case 127, 9009:
		return tr.ChatCommandNotFound(text)
	case 132, 134, 136, 139: // SIGILL, SIGABRT, SIGFPE and SIGSEGV.
		return tr.ChatCommandCrashed(text)
	case 137: // SIGKILL, also sent by the system when memory runs out.
		return tr.ChatCommandKilled(text)
	case 143: // SIGTERM.
		return tr.ChatCommandTerminated(text)
	}
	return tr.ChatCommandFailed(text)
}

// openCommandOutput shows a command's output in the presented Chat's view.
// Every view shows the same Terminal; closing it there leaves it running.
func (d *desktop) openCommandOutput(worktree string, run c.ScriptRun) {
	tab := d.commandOutputTab(worktree, run)
	d.openViewTab(worktree, func(current *c.ChatView) (*c.ChatView, error) {
		if viewHasTab(current, tab.ID) {
			return core.ActivateViewTab(current, tab.ID)
		}
		return core.InsertViewTab(current, tab, "")
	})
}

// commandOutputTab is the Terminal Tab that shows a command's output.
func (d *desktop) commandOutputTab(worktree string, run c.ScriptRun) *c.TerminalTab {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	target := c.TerminalExecutionTarget{Kind: "local"}
	if host := d.worktreeSSHProfile(worktree); host != "" {
		target = c.TerminalExecutionTarget{Kind: "ssh", ConnectionProfileID: host}
	}
	return &c.TerminalTab{
		ViewTabBase:  c.ViewTabBase{ID: run.TabID, Kind: "terminal", Title: run.Name, CreatedAt: now},
		ActivePaneID: c.ScriptRunPaneID,
		Layout:       c.TerminalLayoutNode{Kind: "leaf", PaneID: c.ScriptRunPaneID},
		Panes:        []c.TerminalPaneConfig{{ID: c.ScriptRunPaneID, Target: target, Cwd: c.TerminalCwd{Kind: "worktree"}, CreatedAt: now}},
	}
}

// commandsMenu lists a Project's commands with each one's run in this
// Worktree: start, stop, restart and output, then managing the commands.
func (d *desktop) commandsMenu(ctx *n.Context, trigger n.Element, project c.ProjectWithWorktrees, worktree string) {
	s, t, tr := &d.commandRuns, d.theme, d.tr
	reachable := d.worktreeReachable(worktree)
	runnable := reachable && d.worktreeAvailable(worktree)
	if s.open {
		if reachable && s.epochs[worktree] != d.worktreeConnectionEpoch(worktree) {
			d.loadCommandRuns(project.Project.ID, worktree)
		}
		d.refreshCommandPorts(worktree)
	}
	t.MorphPopover(ctx, &s.motion, trigger, &s.open, 360, tr.ScriptsTitle(), func() {
		n.Column(ctx).FillWidth().Padding(4).Gap(2).Children(func() {
			// Runs, stops and output all belong to this Worktree.
			if owner, w := d.worktreeByID(worktree); w != nil {
				n.Row(ctx).FillWidth().Height(28).Padding(0, 10).Gap(6).AlignItems(n.Center).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
					drawWorktreeIcon(ctx, owner.Project.VCS == "git")
					n.Text(ctx, composerWorktreeName(*owner, *w)).Grow(1).MinWidth(0).SingleLine().FontSize(t.CaptionFontSize())
					if d.runningCommands(worktree) > 0 {
						d.stopAllCommands(ctx, worktree)
					}
				})
			}
			list := d.projectScripts(project.Project.ID)
			scripts := list.items
			switch {
			case list.failure != nil && !list.loaded:
				n.Text(ctx, tr.UserError(list.failure, "userErrors.scripts")).Wrap().Padding(12).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			case !reachable:
				// Also a host that nothing has asked for since Hearth started.
				if host := d.worktreeSSHProfile(worktree); host != "" {
					d.sshHostAlert(ctx, host)
				}
			case s.failures[worktree] != nil:
				n.Text(ctx, tr.UserError(s.failures[worktree], "userErrors.scripts")).Wrap().Padding(12).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			case !s.loaded[worktree] || !list.loaded:
				n.Row(ctx).FillWidth().Height(64).Center().Children(func() { t.Spinner(ctx, tr.ScriptsTitle()) })
			case len(scripts) == 0:
				n.Column(ctx).FillWidth().Padding(12).Gap(4).Children(func() {
					n.Text(ctx, tr.ScriptsEmptyTitle()).FontWeight(500)
					n.Text(ctx, tr.ScriptsEmptyMenuDescription()).Wrap().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				})
			default:
				for _, script := range scripts {
					d.commandRow(ctx, worktree, script, runnable)
				}
			}
		})
		if d.popoverFooterAction(ctx, "manage-commands", "Settings02Icon", tr.ScriptsManage()) {
			s.open = false
			d.openProjectCommands(project, worktree)
		}
	}, u.MorphPopoverOptions{AlignEnd: true, Radius: u.RadiusXL, CollisionPadding: 8, Unpadded: true})
}

// stopAllCommands offers to stop every command running in the Worktree. Each
// stops on its own, so one that hangs does not hold up the others.
func (d *desktop) stopAllCommands(ctx *n.Context, worktree string) {
	t, tr := d.theme, d.tr
	running := d.stoppableCommands(worktree)
	button := t.Button(ctx.Key("stop-all"), u.ButtonOptions{Label: tr.ScriptsStopAll(), Variant: u.ButtonGhost, Size: "xs", Disabled: len(running) == 0}).
		Shrink(0).Margin(0, -6, 0, 0)
	if button.Clicked() {
		for _, id := range running {
			d.commandAction(true, worktree, c.ScriptDefinition{ID: id})
		}
	}
}

// commandRow presses as a whole: it starts or restarts the command, or shows
// the output of a live run. Its trailing buttons sit above that press.
func (d *desktop) commandRow(ctx *n.Context, worktree string, script c.ScriptDefinition, runnable bool) {
	t, tr := d.theme, d.tr
	run, ran := d.commandRuns.runs[worktree][script.ID]
	busy := d.commandRuns.busy[worktree+":"+script.ID]
	live := ran && run.State != "exited"
	// A live run keeps its controls even if its directory went away since.
	missing := !live && d.commandRuns.missing[worktree][script.ID]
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
		status = commandOutcome(tr, *run.ExitCode)
		if *run.ExitCode != 0 {
			dot = t.Tokens.Color("destructive")
		}
	}
	detail := strings.TrimSpace(script.Command)
	if missing {
		detail = tr.ScriptsDirectoryUnavailable(strings.TrimSpace(script.WorkingDirectory))
	}
	if status != "" {
		detail = status + " · " + detail
	}
	label, disabled := tr.ScriptsRun(script.Name), busy || !runnable || missing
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
	// Ports sit before the trailing buttons, above the row's press like them;
	// the row's text gives way to their measured width.
	var ports []c.ListeningPort
	if live {
		ports = d.commandRuns.ports[worktree][script.ID]
	}
	shown, extra := visiblePorts(ports, maxPortChips)
	portsWidth := float32(0)
	for _, port := range shown {
		w, _ := ctx.MeasureText(0, n.Span{Text: ":" + strconv.Itoa(port.Port), Font: t.UIFont, Size: t.CaptionFontSize()})
		portsWidth += w + 12 + buttonGap
	}
	if extra != "" {
		w, _ := ctx.MeasureText(0, n.Span{Text: extra, Font: t.UIFont, Size: t.CaptionFontSize()})
		portsWidth += w + 12 + buttonGap
	}
	if portsWidth > 0 {
		portsWidth += 4
	}
	n.Box(ctx.Key(script.ID)).FillWidth().Children(func() {
		row := t.ButtonBase(ctx.Key("row"), disabled).Label(label).Description(detail).DimDisabled(false).
			FillWidth().MinHeight(40).Padding(4, float32(inset+buttons*buttonSize+(buttons-1)*buttonGap+10)+portsWidth, 4, inset).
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
				name := n.Text(ctx, script.Name).SingleLine().MinWidth(0)
				if missing {
					name.TextColor(t.Tokens.Color("muted-foreground"))
				}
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
			d.portChips(ctx, ports, maxPortChips, func() { d.commandRuns.open = false })
			if len(shown) > 0 {
				n.Box(ctx).Width(4)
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
				if button("restart", tr.ScriptsRestart(script.Name), busy || !runnable || missing, icons.Get("ReloadIcon", false)) {
					d.commandAction(false, worktree, script)
				}
			default:
				if button("run", tr.ScriptsRun(script.Name), busy || !runnable || missing, icons.Get("PlayIcon", false)) {
					d.commandAction(false, worktree, script)
				}
			}
		})
	})
}
