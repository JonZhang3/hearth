package main

import (
	"context"
	"errors"
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"

	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtimeclient"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type desktopTerminal struct {
	worktreeID string
	tab        *c.TerminalTab
	term       *terminal.Terminal
	stream     *terminalStream
	menu       u.ContextMenuState
	menuLink   string
	linkTarget c.TerminalLink
	hoverLink  terminalLinkHover
	window     *mygo.Window
	focused    bool // observed while building the previous frame
	cancel     context.CancelFunc
	font       string
	fontSize   float32
	appearance *u.Theme
	failure    error
	// attached is when the current stream began to deliver the Terminal, and
	// attachEpoch is the connection epoch in which it was requested.
	attached                 time.Time
	attachEpoch              uint64
	lasted                   bool // Set when the stream broke after delivering for a while.
	slow                     bool // Set once the first attach takes long enough to show progress.
	exited                   bool
	exitCode                 int
	agentKind, agentActivity string
	agentTitle               string
	returnedToShell          bool
	// agentInstance and agentAccount are the Provider instance and account
	// the pane's agent signed in as; agentAccount nil is the Provider's own
	// sign-in.
	agentInstance string
	agentAccount  *string
	// switchingAccount is set while the agent restarts on another account,
	// and accountError holds why it last could not.
	switchingAccount bool
	accountError     error
	// dismissedAccountNotice names the account notice the person closed; a
	// notice about another account or another limit shows again.
	dismissedAccountNotice string
	// commandStarted is the run a command's Terminal last attached to.
	commandStarted string
	// agentSession marks a Terminal that runs, or ran, an agent.
	agentSession bool
	// ownView marks an agent Terminal session's own Terminal, which its
	// Project lists as a Chat until its Tab closes.
	ownView bool
	title   string
	// find owns the search bar over the terminal.
	find, focusFind, refocus bool
	query, searched          string
	// The details card floats over an agent session's Terminal and opens
	// only from the toolbar toggle.
	detailsOpen         bool
	detailsTriggerFrame time.Time
}

var terminalTitleSpinner = regexp.MustCompile(`^((?:π|Pi) )?[\x{2800}-\x{28ff}] *`)
var claudeTerminalTitleMarker = regexp.MustCompile(`^[✳✴]\x{FE0F}?(?: |$)`)

// updateTitle retains the last usable OSC title for the life of the pane.
func (view *desktopTerminal) updateTitle(raw string) bool {
	title := strings.Join(strings.FieldsFunc(raw, func(r rune) bool {
		return r <= 0x1f || r == 0x7f || unicode.IsSpace(r)
	}), " ")
	title = strings.TrimSpace(terminalTitleSpinner.ReplaceAllString(title, "$1"))
	units := 0
	for i, r := range title {
		units++
		if r > 0xffff {
			units++
		}
		if units > 128 {
			title = title[:i]
			break
		}
	}
	if title == "" || title == view.title {
		return false
	}
	view.title = title
	return true
}

func (d *desktop) terminalDisplayTitle(tab *c.TerminalTab) string {
	if tab.CustomTitle != nil {
		if title := strings.TrimSpace(*tab.CustomTitle); title != "" {
			return title
		}
	}
	if view := d.terminals[tab.ID]; view != nil {
		kind := d.terminalProviderKind(tab, view)
		if kind == "opencode" {
			// OpenCode also exposes in-TUI selections through its OSC title,
			// including selections that emit no session event.
			if current, ok := strings.CutPrefix(view.title, "OC | "); ok && current != "" {
				prefix, truncated := strings.CutSuffix(current, "…")
				if current != view.agentTitle && (!truncated || !strings.HasPrefix(view.agentTitle, prefix)) {
					return current
				}
			}
		}
		if view.agentTitle != "" {
			return view.agentTitle
		}
		if kind == "antigravity" || kind == "grok" {
			// Their OSC titles hold their own name and what they do. Hearth reads
			// the conversation's title from their session.
			return d.terminalFallbackTitle(tab)
		}
		if view.title != "" {
			if kind == "claude" {
				title := claudeTerminalTitleMarker.ReplaceAllString(view.title, "")
				if title == "" {
					return d.terminalFallbackTitle(tab)
				}
				return title
			}
			if kind == "pi" {
				if suffix, ok := strings.CutPrefix(view.title, "π - "); ok {
					return "Pi - " + suffix
				}
				if view.title == "π" {
					return "Pi"
				}
			}
			return view.title
		}
	}
	return d.terminalFallbackTitle(tab)
}

const defaultTerminalTitle = "Terminal"

func (d *desktop) terminalFallbackTitle(tab *c.TerminalTab) string {
	if len(tab.Panes) != 0 {
		pane := tab.Panes[0]
		if pane.ID == c.ScriptRunPaneID || pane.ProviderInstanceID != nil {
			return tab.Title
		}
	}
	if tab.Title == defaultTerminalTitle || i18n.IsDefaultTerminalName(tab.Title) {
		return d.tr.TerminalName()
	}
	return tab.Title
}

// terminalStream reads one mirror frame at a time. Its dimensions are applied
// before the frame enters Ghostty, including after a view changes size.
type terminalStream struct {
	client                   *runtimeclient.Client
	ctx                      context.Context
	cancel                   context.CancelFunc
	input                    c.TerminalRequest
	ready                    chan struct{}
	term                     *terminal.Terminal
	frame                    []byte
	exited                   bool
	onExit                   func(int)
	onAgent                  func(string, string, string, bool)
	agentKind, agentActivity string
	agentTitle               string
	returnedToShell          bool
	onAccount                func(string, *string)
	agentInstance            string
	agentAccount             *string
	onError                  func(error)
}

func terminalRequestContext(parent context.Context, method, profile string) (context.Context, context.CancelFunc) {
	if profile != "" && (method == "attach" || method == "close") {
		return context.WithTimeout(parent, runtimeclient.SSHInteractiveTimeout)
	}
	return context.WithTimeout(parent, 5*time.Second)
}

func (s *terminalStream) request(method string, input c.TerminalRequest, result any) error {
	ctx, cancel := terminalRequestContext(s.ctx, method, input.ConnectionProfileID)
	defer cancel()
	return s.client.Request(ctx, "terminal."+method, input, result)
}

func (s *terminalStream) Read(p []byte) (int, error) {
	select {
	case <-s.ready:
	case <-s.ctx.Done():
		return 0, io.EOF
	}
	for len(s.frame) == 0 {
		if s.exited || s.ctx.Err() != nil {
			return 0, io.EOF
		}
		var frame c.TerminalFrame
		if err := s.request("frame", s.input, &frame); err != nil {
			if s.ctx.Err() == nil {
				s.onError(err)
			}
			return 0, err
		}
		s.term.ResizePixels(frame.Cols, frame.Rows, frame.CellWidth, frame.CellHeight)
		s.frame, s.exited = frame.Data, frame.Exited
		if s.agentKind != frame.AgentKind || s.agentActivity != frame.AgentActivity || s.agentTitle != frame.AgentTitle ||
			s.returnedToShell != frame.ReturnedToShell {
			s.agentKind, s.agentActivity = frame.AgentKind, frame.AgentActivity
			s.agentTitle = frame.AgentTitle
			s.returnedToShell = frame.ReturnedToShell
			s.onAgent(frame.AgentKind, frame.AgentActivity, frame.AgentTitle, frame.ReturnedToShell)
		}
		if s.agentInstance != frame.AgentInstance || !equalAccountID(s.agentAccount, frame.AgentAccount) {
			s.agentInstance, s.agentAccount = frame.AgentInstance, frame.AgentAccount
			if s.onAccount != nil {
				s.onAccount(frame.AgentInstance, frame.AgentAccount)
			}
		}
		if frame.Exited {
			s.onExit(frame.ExitCode)
		}
		if len(s.frame) == 0 && !frame.Exited {
			select {
			case <-s.ctx.Done():
				return 0, io.EOF
			case <-time.After(35 * time.Millisecond):
			}
		}
	}
	count := copy(p, s.frame)
	s.frame = s.frame[count:]
	return count, nil
}

func (s *terminalStream) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		size := min(len(p), 64*1024)
		input := s.input
		input.Data = p[:size]
		if err := s.request("input", input, nil); err != nil {
			return written, err
		}
		written += size
		p = p[size:]
	}
	return written, nil
}

func (s *terminalStream) ResizePixels(cols, rows, cellWidth, cellHeight int) error {
	input := s.input
	input.Cols, input.Rows, input.CellWidth, input.CellHeight = cols, rows, cellWidth, cellHeight
	return s.request("resize", input, nil)
}

func terminalColors(theme *terminal.Theme) *c.TerminalColors {
	rgb := func(color n.Color) [3]uint8 { return [3]uint8{color.R, color.G, color.B} }
	colors := &c.TerminalColors{
		Background: rgb(theme.Background), Foreground: rgb(theme.Foreground), Cursor: rgb(theme.Cursor),
	}
	for i, color := range theme.Palette {
		colors.Palette[i] = rgb(color)
	}
	return colors
}

func (s *terminalStream) UseTheme(theme *terminal.Theme) error {
	input := s.input
	input.Colors = terminalColors(theme)
	return s.request("theme", input, nil)
}

func (s *terminalStream) Close() error {
	s.cancel()
	return nil
}

func (d *desktop) canCreateTerminal() bool {
	return !d.resourceUsage.action.busy && !d.terminalShutdownStarted && !d.terminalShutdownDone && d.newTerminalWorktree() != ""
}

// newTerminalWorktree is where a Terminal opened in the presented view runs,
// or nothing when it has no directory to start in. A Chat without a Project
// whose folder is gone falls back to the home directory.
func (d *desktop) newTerminalWorktree() string {
	if d.data == nil || d.data.Session == nil {
		return ""
	}
	worktree := d.data.Session.WorktreeID
	if d.terminalWorktreeAvailable(worktree) {
		return worktree
	}
	if d.isStandaloneWorktree(worktree) && d.terminalWorktreeAvailable(c.HomeWorktreeID) {
		return c.HomeWorktreeID
	}
	return ""
}

func (d *desktop) terminalWorktreeAvailable(id string) bool {
	for _, project := range d.data.Projects {
		for _, worktree := range project.Worktrees {
			if worktree.ID != id {
				continue
			}
			// A removed or missing checkout has no directory to start a shell in.
			if worktree.Availability != "available" {
				return false
			}
			if worktree.BindingID == nil {
				return true
			}
			if project.HostBindings != nil {
				for _, binding := range *project.HostBindings {
					if binding.ID == *worktree.BindingID {
						return binding.Host.Kind == "local" || binding.Host.Kind == "ssh" && binding.Host.ConnectionProfileID != nil
					}
				}
			}
		}
	}
	return false
}

func (d *desktop) createTerminal() {
	d.createTerminalAt(c.TerminalCwd{Kind: "worktree"})
}

// terminalCwdIn is where a Terminal of the presented view starts in a Worktree: the view's
// own, or another folder of its Project.
func (d *desktop) terminalCwdIn(worktree string) c.TerminalCwd {
	if d.data == nil || d.data.Session == nil || d.data.Session.WorktreeID == worktree {
		return c.TerminalCwd{Kind: "worktree"}
	}
	return c.TerminalCwd{Kind: "fixed", Path: d.chatWorktreePath(worktree)}
}

// createTerminalAt returns the ID of the Tab it opens, or nothing.
func (d *desktop) createTerminalAt(cwd c.TerminalCwd) string {
	return d.createTerminalInGroup(nil, defaultTerminalTitle, cwd, "")
}

func (d *desktop) createTerminalInGroup(instance *string, title string, cwd c.TerminalCwd, group string) string {
	if !d.canCreateTerminal() || d.worktreeBusy(d.data.Session.WorktreeID) {
		return ""
	}
	session := d.data.Session
	target := c.TerminalExecutionTarget{Kind: "local"}
	if host, ok := d.chatWorktreeHost(session.WorktreeID); ok && host.Kind == "ssh" {
		if host.ConnectionProfileID == nil || instance != nil || cwd.Kind != "worktree" {
			return ""
		}
		target = c.TerminalExecutionTarget{Kind: "ssh", ConnectionProfileID: *host.ConnectionProfileID}
	}
	paneID := uuid.NewString()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tab := &c.TerminalTab{
		ViewTabBase:  c.ViewTabBase{ID: uuid.NewString(), Kind: "terminal", Title: title, CreatedAt: now},
		ActivePaneID: paneID,
		Layout:       c.TerminalLayoutNode{Kind: "leaf", PaneID: paneID},
		Panes:        []c.TerminalPaneConfig{{ID: paneID, ProviderInstanceID: instance, Target: target, Cwd: cwd, CreatedAt: now}},
	}
	if runs := d.newTerminalWorktree(); runs != session.WorktreeID {
		tab.WorktreeID = &runs
	}
	d.changeChatView(session.WorktreeID, func(current *c.ChatView) (*c.ChatView, error) {
		if instance == nil {
			return core.InsertViewSidebarTab(current, tab)
		}
		target := group
		if !slices.ContainsFunc(current.TabGroups, func(g c.ViewTabGroup) bool { return g.ID == target }) {
			target = current.FocusedGroupID
		}
		return core.InsertViewTab(current, tab, target)
	})
	return tab.ID
}

func (d *desktop) terminalContent(ctx *n.Context, worktree string, tab *c.TerminalTab) {
	if len(tab.Panes) != 1 || tab.Layout.Kind != "leaf" {
		n.Text(ctx, d.tr.TerminalErrorsTargetUnavailable())
		return
	}
	if d.terminals == nil {
		d.terminals = map[string]*desktopTerminal{}
	}
	view := d.terminals[tab.ID]
	if view == nil {
		if d.terminalShutdownStarted || d.terminalShutdownDone || d.resourceRestartActive() {
			return
		}
		view = &desktopTerminal{worktreeID: worktree, tab: tab}
		if session := d.data.Session; session != nil && session.WorktreeID == worktree {
			own, _ := session.TerminalViewTab()
			view.ownView = own == tab.ID
		}
		// A saved Provider or the Terminal's own view makes it an agent
		// session, even when restored after the agent returned to the shell.
		view.agentSession = view.ownView || terminalProviderInstance(tab) != nil
		d.terminals[tab.ID] = view
		d.attachTerminal(worktree, tab, view)
	}
	view.tab = tab
	d.recoverTerminal(worktree, tab, view)
	switch {
	// Once shown, a Terminal keeps its screen; what went wrong heads it.
	case view.failure != nil && view.term == nil:
		n.Column(ctx).Fill().Center().Gap(8).Children(func() {
			n.Text(ctx, d.tr.UserError(view.failure, "terminalErrors.startFailed"))
			var failure *c.RuntimeError
			if errors.As(view.failure, &failure) && failure.Code == "TERMINAL_SHELL_PROFILE_UNAVAILABLE" &&
				d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.CommonConfirm(), Variant: u.ButtonOutline, Size: "sm", Disabled: d.worktreeBusy(worktree)}).Clicked() {
				d.resetTerminalShellProfile(worktree, tab)
			}
			d.terminalFailureAction(ctx, worktree, tab, view)
		})
	case view.term == nil:
		n.Column(ctx).Fill().Center().Background(d.theme.Tokens.Color("background")).Children(func() {
			if view.slow {
				d.theme.Spinner(ctx, d.tr.TerminalStarting())
			}
		})
	case view.window != nil:
		// A detached Terminal returns without the card it had open.
		view.detailsOpen = false
		n.Column(ctx).Fill().Center().Children(func() {
			if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.DetachedReturnToMain(), Variant: u.ButtonOutline}).Clicked() {
				view.window.Close()
			}
		})
	default:
		font, size := d.theme.TerminalFont, d.theme.CodeFontSize
		if view.font != font || view.fontSize != size {
			view.term.SetFont(terminalFont(font, size))
			view.font, view.fontSize = font, size
		}
		// One keyed frame whether or not the card can show, so the Terminal
		// surface keeps its identity and focus when that changes.
		presented := d.presentedTerminalDetails() == view
		if !presented {
			view.detailsOpen = false
		}
		frame := n.Box(ctx).Key(tab.ID).Fill().MinWidth(0).MinHeight(0)
		frame.Children(func() {
			d.renderTerminalView(ctx, tab, view)
			if presented {
				presence := d.detailsTransition(ctx, frame)("terminal-details", view.detailsOpen)
				d.chatDetailsInline(ctx, worktree, presence, view.detailsPanel())
			}
		})
	}
}

// presentedTerminalDetails returns the agent Terminal session the presented
// view exists to show, when its Worktree has details to present.
func (d *desktop) presentedTerminalDetails() *desktopTerminal {
	session := d.presentedChatView()
	if session == nil || d.projectForWorktree(session.WorktreeID) == nil {
		return nil
	}
	id, ok := session.TerminalViewTab()
	// The card draws over the Terminal, so it must be the shown Tab.
	if active := mainViewActiveTab(session); !ok || active == nil || *active != id {
		return nil
	}
	view := d.terminals[id]
	if view == nil || view.window != nil || view.worktreeID != session.WorktreeID {
		return nil
	}
	return view
}

func (d *desktop) renderTerminalView(ctx *n.Context, tab *c.TerminalTab, view *desktopTerminal) {
	frame := n.Column(ctx).Fill().MinWidth(0).MinHeight(0)
	if d.elementShortcut(frame, shortcuts.TerminalFind) && !ctx.ShortcutRepeated() {
		view.find, view.focusFind = true, true
	}
	d.recoverTerminal(view.worktreeID, tab, view)
	frame.Children(func() {
		d.terminalFailureNotice(ctx, tab, view)
		if view.find {
			d.terminalFindBar(ctx, view)
		}
		surface := terminal.ViewWithContextMenu(ctx.Key(tab.ID), view.term, func(trigger n.Element, commands terminal.ContextMenu) {
			d.terminalMenu(ctx, trigger, tab, view, commands)
		}).Grow(1).FillWidth().MinWidth(0).MinHeight(0).AutoFocus()
		// The main window's dispatch yields to a Terminal focused in it, not
		// to one in a detached window.
		view.focused = surface.FocusWithin()
		if view.window == nil && view.focused {
			d.keymap.terminalFocusSeen = true
		}
		if view.refocus {
			surface.Focus()
			view.refocus = false
		}
		if view.exited {
			n.Text(ctx, commandOutcome(d.tr, view.exitCode)).Padding(4, 8)
		}
		// Agents take input at the bottom of their screen, so the notice sits
		// where the person is looking.
		d.terminalAccountNotice(ctx, view)
	})
}

func terminalFont(family string, size float32) terminal.Font {
	return terminal.Font{Family: family, Size: size, Weight: 400, BoldWeight: 600, LineHeight: 1.05}
}

// ANSI defaults for the terminal.
var hearthTerminalLight = [16]string{
	"#2e3436", "#cc0000", "#4e9a06", "#8e7700", "#3465a4", "#75507b", "#05727e", "#6a6a6a",
	"#555753", "#ef2929", "#1b7a1b", "#6d5a00", "#204a87", "#ad7fa8", "#034b50", "#3d3d3d",
}
var hearthTerminalDark = [16]string{
	"#1d1f21", "#cc6666", "#b5bd68", "#f0c674", "#81a2be", "#b294bb", "#8abeb7", "#c5c8c6",
	"#666666", "#d54e53", "#b9ca4a", "#e7c547", "#7aa6da", "#c397d8", "#70c0b1", "#eaeaea",
}

func terminalTheme(app *u.Theme) *terminal.Theme {
	tokens := app.Tokens
	background := tokens.Color("background")
	foreground := n.Hex(app.Appearance.Foreground)
	theme := &terminal.Theme{
		Background: background, Foreground: foreground,
		Cursor: foreground, CursorText: background,
		Selection: tokens.Color("selection"), SelectionInactive: tokens.Color("selection-inactive"),
	}
	if app.AppearanceSeries == "hearth" || app.AppearanceSeries == "" {
		ansi := hearthTerminalLight
		theme.SelectionText = n.Hex("#2e3434")
		if tokens.Dark {
			ansi = hearthTerminalDark
			theme.SelectionText = n.Hex("#ffffff")
		}
		for i, color := range ansi {
			theme.Palette[i] = n.Hex(color)
		}
	} else {
		keys := [16]string{
			"black", "red", "green", "yellow", "blue", "magenta", "cyan", "white",
			"brightBlack", "brightRed", "brightGreen", "brightYellow", "brightBlue", "brightMagenta", "brightCyan", "brightWhite",
		}
		for i, key := range keys {
			theme.Palette[i] = n.Hex(app.Appearance.ANSI[key])
		}
	}
	return theme
}

func terminalMinimumContrast(theme *u.Theme) float32 {
	if theme.Tokens.Dark {
		return 1
	}
	return 4.5
}

func (view *desktopTerminal) applyAppearance(theme *u.Theme) {
	if view.term != nil && view.appearance != theme {
		view.term.SetTheme(terminalTheme(theme), nil)
		view.term.SetMinimumContrast(terminalMinimumContrast(theme))
		view.appearance = theme
	}
}

// recoverTerminal attaches a Terminal on an SSH host again once the host can
// be reached. The host kept the process, so the new stream continues the same
// session, however the old one broke. A stream that never attached, or broke
// right after, waits for the next connection instead of repeating.
func (d *desktop) recoverTerminal(worktree string, tab *c.TerminalTab, view *desktopTerminal) {
	if view.failure == nil || len(tab.Panes) != 1 {
		return
	}
	if commandNotRunning(view.failure) {
		// Only a new run gives the command's Terminal something to show.
		id, _ := c.ScriptRunScriptID(tab.ID)
		if run, ok := d.commandRuns.runs[worktree][id]; ok && view.commandStarted != run.StartedAt {
			view.commandStarted = run.StartedAt
			d.reattachTerminal(worktree, tab, view)
		}
		return
	}
	if d.terminalReturns(tab.Panes[0].Target.ConnectionProfileID, view) {
		d.reattachTerminal(worktree, tab, view)
	}
}

func (d *desktop) terminalReturns(host string, view *desktopTerminal) bool {
	return d.sshAuth.connections[host].Status == "connected" && (view.lasted || view.attachEpoch != d.connectionEpoch(host))
}

// terminalStreamLasts is how long a stream delivers before breaking counts as
// an interruption of one that worked.
const terminalStreamLasts = 5 * time.Second

func (view *desktopTerminal) streamBroke(err error, now time.Time) {
	view.failure = err
	view.lasted = !view.attached.IsZero() && now.Sub(view.attached) >= terminalStreamLasts
}

func commandNotRunning(err error) bool {
	var failure *c.RuntimeError
	return errors.As(err, &failure) && failure.Code == c.ScriptNotRunningCode
}

// reattachTerminal replaces the view's stream and keeps the last screen until
// the new one arrives.
func (d *desktop) reattachTerminal(worktree string, tab *c.TerminalTab, view *desktopTerminal) {
	view.cancel()
	view.failure = nil
	d.attachTerminal(worktree, tab, view)
}

// terminalFailureAction offers what can still help: attaching again, or a new
// Terminal when the session itself is gone.
func (d *desktop) terminalFailureAction(ctx *n.Context, worktree string, tab *c.TerminalTab, view *desktopTerminal) {
	var failure *c.RuntimeError
	if errors.As(view.failure, &failure) && failure.Code == "TERMINAL_SESSION_NOT_FOUND" {
		if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.TerminalOpenNew(), Variant: u.ButtonOutline, Size: "sm", Disabled: d.worktreeBusy(worktree) || !d.canCreateTerminal()}).Clicked() {
			d.replaceTerminal(worktree, tab)
		}
		return
	}
	if commandNotRunning(view.failure) {
		id, _ := c.ScriptRunScriptID(tab.ID)
		if c.IsReplyCommand(id) {
			return // It runs again from the reply that holds it.
		}
		if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.ScriptsRun(tab.Title), Variant: u.ButtonOutline, Size: "sm", Disabled: d.commandRuns.busy[worktree+":"+id]}).Clicked() {
			d.commandAction(false, worktree, c.ScriptDefinition{ID: id})
		}
		return
	}
	if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.EditorRetryFile(), Variant: u.ButtonOutline, Size: "sm"}).Clicked() {
		d.reattachTerminal(worktree, tab, view)
		d.window.Invalidate()
	}
}

// terminalFailureNotice heads a Terminal that stopped updating. The view's own
// notice already covers a host that is out of reach.
func (d *desktop) terminalFailureNotice(ctx *n.Context, tab *c.TerminalTab, view *desktopTerminal) {
	if view.failure == nil || view.window == nil && d.sshOutOfReach(view.worktreeID) {
		return
	}
	n.Box(ctx.Key("terminal-failure")).FillWidth().Padding(8).Shrink(0).Children(func() {
		d.theme.Alert(ctx, u.AlertOptions{
			Icon:    func() { n.Icon(ctx, icons.Get("AlertCircleIcon", false)).Size(16, 16) },
			Content: func() { d.theme.AlertTitle(ctx, d.tr.UserError(view.failure, "terminalErrors.unavailable")) },
			Action:  func() { d.terminalFailureAction(ctx, view.worktreeID, tab, view) },
		})
	})
}

// replaceTerminal closes a Terminal and opens a new one in the presented view
// once it has closed, so cancelling its running process keeps just the old one.
func (d *desktop) replaceTerminal(runs string, tab *c.TerminalTab) {
	view := d.presentedChatView()
	if view == nil || !d.closeTerminalTab(runs, tab.ID, false) {
		return
	}
	if d.replacingTerminals == nil {
		d.replacingTerminals = make(map[viewTabTarget]string)
	}
	d.replacingTerminals[viewTabTarget{runs, tab.ID}] = view.ViewID
}

// terminalProgressDelay keeps a Terminal that opens at once from flashing progress.
const terminalProgressDelay = 300 * time.Millisecond

func (d *desktop) attachTerminal(worktree string, tab *c.TerminalTab, view *desktopTerminal) {
	ctx, cancel := context.WithCancel(context.Background())
	view.cancel = cancel
	input := c.TerminalRequest{ConnectionProfileID: tab.Panes[0].Target.ConnectionProfileID, WorktreeID: worktree, TabID: tab.ID, PaneID: tab.ActivePaneID, StreamID: uuid.NewString()}
	client := d.client
	s := &terminalStream{client: client, ctx: ctx, cancel: cancel, input: input, ready: make(chan struct{})}
	view.stream, view.attached, view.lasted, view.attachEpoch = s, time.Time{}, false, d.connectionEpoch(input.ConnectionProfileID)
	s.onError = func(err error) {
		mygo.RunOnMain(func() {
			if view.stream != s {
				return
			}
			var failure *c.RuntimeError
			if errors.As(err, &failure) && failure.Code == "TERMINAL_RETIRED" && d.terminals[tab.ID] == view {
				d.applyTerminalRetirements(worktree, []string{tab.ID})
				d.window.Invalidate()
				return
			}
			view.streamBroke(err, time.Now())
			d.window.Invalidate()
		})
	}
	s.onAgent = func(kind, activity, title string, returnedToShell bool) {
		mygo.RunOnMain(func() {
			if ctx.Err() != nil || d.terminals[tab.ID] != view {
				return
			}
			view.agentKind, view.agentActivity = kind, activity
			view.agentTitle = title
			view.returnedToShell = returnedToShell
			if kind != "" {
				view.agentSession = true
			}
			if view.window != nil {
				view.window.SetTitle(d.terminalDisplayTitle(view.tab))
			}
			d.window.Invalidate()
		})
	}
	s.onAccount = func(instance string, account *string) {
		mygo.RunOnMain(func() {
			if ctx.Err() != nil || d.terminals[tab.ID] != view {
				return
			}
			view.agentInstance, view.agentAccount = instance, account
			d.window.Invalidate()
		})
	}
	s.onExit = func(code int) {
		mygo.RunOnMain(func() {
			if view.stream != s {
				return
			}
			view.exited, view.exitCode = true, code
			d.window.Invalidate()
		})
	}
	appearance := d.theme
	font, size := appearance.TerminalFont, appearance.CodeFontSize
	theme := terminalTheme(appearance)
	contrast := terminalMinimumContrast(appearance)
	if view.slow = false; view.term == nil {
		time.AfterFunc(terminalProgressDelay, func() {
			mygo.RunOnMain(func() {
				if view.stream == s && view.term == nil && view.failure == nil && d.terminals[tab.ID] == view {
					view.slow = true
					d.window.Invalidate()
				}
			})
		})
	}
	go func() {
		attach := input
		attach.Colors = terminalColors(theme)
		err := s.request("attach", attach, nil)
		if err == nil {
			s.term, err = terminal.New(terminal.Options{
				Conn: s, ResizeByConn: true, Theme: theme, MinimumContrast: contrast,
				Font: terminalFont(font, size), Scrollback: c.TerminalScrollbackBytes,
				NoClipboardWrite: true, ImageLimit: -1, LegacyShiftEnter: true,
				LinkAvailable:      func(link string) bool { return d.terminalLinkAvailable(view, link) },
				OnLinkClick:        func(link string, event n.InputEvent) { d.clickTerminalLink(view, link, event) },
				LinkClickModifiers: terminalLinkModifiers,
				OnPaste:            func(data transfer.Data) bool { return d.pasteTerminalImage(s, data) },
				OnTitle: func(title string) {
					mygo.RunOnMain(func() {
						if ctx.Err() != nil || d.terminals[tab.ID] != view || !view.updateTitle(title) {
							return
						}
						if view.window != nil {
							view.window.SetTitle(d.terminalDisplayTitle(view.tab))
						}
						d.window.Invalidate()
					})
				},
				OnClear: func(terminal.Clear) bool {
					go func() { _ = s.request("clear", input, nil) }()
					return true
				},
			})
		}
		mygo.RunOnMain(func() {
			if d.terminals[tab.ID] != view || view.stream != s {
				cancel()
				if s.term != nil {
					_ = s.term.Close()
				}
				return
			}
			view.failure = err
			if err != nil {
				cancel()
			} else {
				if view.term != nil {
					_ = view.term.Close()
				}
				view.term, view.attached = s.term, time.Now()
				view.font, view.fontSize, view.appearance = font, size, appearance
				close(s.ready)
				view.applyAppearance(d.theme)
			}
			d.window.Invalidate()
		})
	}()
}

type terminalCloseRequest struct {
	worktreeID, tabID string
	processes         []c.TerminalCloseProcess
	targets           []c.TerminalTarget
}

type terminalCloseState struct {
	terminalCloseRequest
	queue               []terminalCloseRequest
	open, inventoryBusy bool
	dialog              u.DialogState
}

func (s *terminalCloseState) awaiting(target viewTabTarget) bool {
	return s.open && s.worktreeID == target.worktree && s.tabID == target.tab ||
		slices.ContainsFunc(s.queue, func(request terminalCloseRequest) bool {
			return request.worktreeID == target.worktree && request.tabID == target.tab
		})
}

func (d *desktop) terminalCloseDialog(ctx *n.Context) {
	state := &d.terminalClose
	for !d.settings.open && !d.resourceUsage.action.open && !state.open && len(state.queue) > 0 {
		next := state.queue[0]
		state.queue = slices.Delete(state.queue, 0, 1)
		if len(next.targets) > 0 || d.terminalTab(next.worktreeID, next.tabID) != nil {
			state.terminalCloseRequest, state.open = next, true
		}
	}
	t, tr := d.theme, d.tr
	title, description, confirm := tr.TerminalCloseTitle(), tr.TerminalCloseDescription(), tr.TerminalStopAndClose()
	if len(state.targets) > 0 {
		title, description, confirm = tr.ResourcesActionsTerminate(), tr.ResourcesActionsTerminateDescription(), tr.ResourcesActionsConfirm()
	}
	t.DialogContent(ctx, &state.dialog, &state.open, u.DialogOptions{Title: title, Description: description, CloseLabel: tr.CommonClose()}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, title)
			t.DialogDescription(ctx, description)
		})
		n.Column(ctx).Gap(8).Children(func() {
			for _, process := range state.processes {
				name := d.terminalCloseProcessName(state.worktreeID, state.tabID, process.ProcessName)
				location := path.Base(strings.ReplaceAll(process.Cwd, "\\", "/"))
				if location == "." || location == "/" {
					location = process.Cwd
				}
				n.Text(ctx, tr.TerminalProcessLocation(name, location)).MinWidth(0).FontSize(t.UIFontSize).FontWeight(500).TextColor(t.Tokens.Color("foreground"))
			}
		})
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline}).Clicked() {
				state.open = false
			}
			if t.Button(ctx, u.ButtonOptions{Label: confirm, Variant: u.ButtonDestructive}).Clicked() {
				state.open = false
				if len(state.targets) > 0 {
					d.terminateTerminalInventory(state.targets)
				} else {
					d.closeTerminalTab(state.worktreeID, state.tabID, true)
				}
			}
		})
	})
	// A replacement waits only while its close runs or asks to stop the
	// running process: a dialog dismissed in any way, or a close that ended
	// as a terminate, drops it.
	for target := range d.replacingTerminals {
		if !d.closingTerminals[target] && !state.awaiting(target) {
			delete(d.replacingTerminals, target)
		}
	}
}

func (d *desktop) terminalCloseProcessName(worktree, id, name string) string {
	if tab := d.terminalTab(worktree, id); tab != nil && terminalProviderInstance(tab) != nil {
		return d.terminalDisplayTitle(tab)
	}
	if name == "" {
		return d.tr.TerminalName()
	}
	return name
}

// closeTerminalTab closes a Terminal, ending its process. A Terminal belongs
// to the one Chat that shows it. It reports whether the close started.
func (d *desktop) closeTerminalTab(worktreeID, id string, confirmed bool) bool {
	// A Terminal that came with the draft closes where it runs.
	if session := d.presentedChatView(); session != nil && session.WorktreeID == worktreeID {
		for _, item := range session.Tabs {
			if tab, ok := item.(*c.TerminalTab); ok && tab.ID == id {
				worktreeID = tab.RunsIn(worktreeID)
			}
		}
	}
	target := viewTabTarget{worktreeID, id}
	if d.worktreeBusy(worktreeID) || d.closingTerminals[target] || d.terminatingTerminals[target] || !confirmed && d.terminalClose.awaiting(target) || d.terminalTab(worktreeID, id) == nil {
		return false
	}
	if !confirmed {
		// A replacement waits only on the close its notice started.
		delete(d.replacingTerminals, target)
	}
	profile := ""
	if tab := d.terminalTab(worktreeID, id); len(tab.Panes) == 1 {
		profile = tab.Panes[0].Target.ConnectionProfileID
	}
	d.sendTerminalClose(target, profile, confirmed)
	return true
}

// sendTerminalClose closes a Terminal whether or not its view is on screen.
func (d *desktop) sendTerminalClose(target viewTabTarget, profile string, confirmed bool) {
	worktreeID, id := target.worktree, target.tab
	if d.closingTerminals == nil {
		d.closingTerminals = make(map[viewTabTarget]bool)
	}
	d.closingTerminals[target] = true
	var result c.TerminalCloseResult
	d.enqueueWorktreeOperation(worktreeID, func(ctx context.Context) (*c.ChatView, error) {
		requestCtx, cancel := terminalRequestContext(ctx, "close", profile)
		defer cancel()
		err := d.client.Request(requestCtx, "terminal.close", c.TerminalRequest{ConnectionProfileID: profile, WorktreeID: worktreeID, TabID: id, ConfirmedRunningProcess: confirmed}, &result)
		return nil, err
	}, func(err error) {
		delete(d.closingTerminals, target)
		if err != nil {
			delete(d.replacingTerminals, target)
			d.toastError(d.tr.ErrorTitlesCloseTerminal(), err, "terminalErrors.unavailable")
		} else if len(result.Processes) > 0 {
			if !d.terminatingTerminals[target] {
				d.terminalClose.queue = append(d.terminalClose.queue, terminalCloseRequest{worktreeID: worktreeID, tabID: id, processes: result.Processes})
			}
		} else {
			d.applyTerminalRetirements(worktreeID, []string{id})
			if view, ok := d.replacingTerminals[target]; ok {
				delete(d.replacingTerminals, target)
				if presented := d.presentedChatView(); presented != nil && presented.ViewID == view && d.canCreateTerminal() {
					d.createTerminal()
				}
			}
		}
	})
}

// Acknowledged retirements are final even if the subsequent refresh fails.
func (d *desktop) applyTerminalRetirements(worktree string, ids []string) {
	if len(ids) == 0 {
		return
	}
	previous := d.worktreePublications[worktree].session
	if current := d.data.Session; current != nil && (current.WorktreeID == worktree || viewRunsTerminalIn(current, worktree, ids)) {
		previous = current
	} else if fallback := d.navigationFallback; fallback != nil && fallback.Session != nil && fallback.Session.WorktreeID == worktree {
		previous = fallback.Session
	}
	if d.retiredTerminalTabs == nil {
		d.retiredTerminalTabs = make(map[viewTabTarget]bool)
	}
	for _, id := range ids {
		d.releaseTerminalView(id)
		d.departSidebarTerminal(id)
		d.forgetSidebarTerminalChat(worktree, id)
		delete(d.terminalAnnotations, id)
		d.releaseEndedChat(id)
		// A command's output Terminal shows its next run again.
		if !c.IsScriptRunTab(id) {
			d.retiredTerminalTabs[viewTabTarget{worktree, id}] = true
		}
	}
	next := d.withoutRetiredTerminals(previous)
	if next != previous {
		d.publishChatView(previous, next)
	}
	d.enqueueWorktreeOperation(worktree, func(ctx context.Context) (*c.ChatView, error) {
		return refreshRetiredTerminalWorktree(ctx, worktree, d.client.GetChatView)
	}, func(error) {})
}

func (d *desktop) withoutRetiredTerminals(session *c.ChatView) *c.ChatView {
	if session == nil || len(d.retiredTerminalTabs) == 0 {
		return session
	}
	next := session
	for _, item := range session.Tabs {
		if tab, ok := item.(*c.TerminalTab); ok && d.retiredTerminalTabs[viewTabTarget{tab.RunsIn(session.WorktreeID), tab.ID}] {
			if updated, err := core.RemoveViewTab(next, tab.ID); err == nil {
				next = updated
			}
		}
	}
	return next
}

func refreshRetiredTerminalWorktree(ctx context.Context, worktree string, read func(context.Context, string) (*c.ChatView, error)) (*c.ChatView, error) {
	var err error
	for range 2 {
		attempt, cancel := context.WithTimeout(ctx, 3*time.Second)
		session, readErr := read(attempt, worktree)
		cancel()
		if readErr == nil {
			return session, nil
		}
		err = readErr
		if ctx.Err() != nil {
			break
		}
	}
	return nil, err
}

func (d *desktop) terminalTab(worktree, id string) *c.TerminalTab {
	if d.data != nil && d.data.Session != nil {
		session := d.data.Session
		for _, resource := range session.Tabs {
			if tab, ok := resource.(*c.TerminalTab); ok && tab.ID == id && tab.RunsIn(session.WorktreeID) == worktree {
				return tab
			}
		}
		if session.WorktreeID == worktree {
			return nil
		}
	}
	if view := d.terminals[id]; view != nil && view.worktreeID == worktree {
		return view.tab
	}
	return nil
}

func (d *desktop) releaseTerminalView(id string) {
	if view := d.terminals[id]; view != nil {
		delete(d.terminals, id)
		if view.tab != nil {
			delete(d.sidebarChatActions.menus, c.TerminalChatKey(view.tab.ID))
		}
		if view.window != nil {
			view.window.Close()
		}
		view.cancel()
		if view.term != nil {
			_ = view.term.Close()
		}
	}
}

func (d *desktop) terminalAgentTabIcon(ctx *n.Context, tab *c.TerminalTab) {
	view := d.terminals[tab.ID]
	if kind := d.terminalProviderKind(tab, view); kind != "" {
		activity := ""
		if view != nil {
			activity = view.agentActivity
		}
		if activity == "" || activity == "unknown" {
			activity = "idle"
		}
		d.agentStatusIcon(ctx.Key("terminal-agent:"+tab.ID), activity, kind, "ComputerTerminal01Icon")
		return
	}
	n.Icon(ctx, icons.Get("ComputerTerminal01Icon", false)).Size(16, 16)
}

// terminalAgentTabMark is the agent Terminal's Provider logo alone, as a
// Chat's Tab shows its Provider.
func (d *desktop) terminalAgentTabMark(ctx *n.Context, tab *c.TerminalTab) {
	if kind := d.terminalProviderKind(tab, d.terminals[tab.ID]); kind != "" {
		assets.ProviderLogo(ctx, kind, d.theme.Tokens.Dark).Size(14, 14)
		return
	}
	n.Icon(ctx, icons.Get("ComputerTerminal01Icon", false)).Size(14, 14)
}

// terminalElsewhereNotice heads a Terminal that runs in another Worktree than
// the presented view's, as when it came along with the draft. Closing it ends
// its process; a new Terminal starts in the view's Worktree instead.
func (d *desktop) terminalElsewhereNotice(ctx *n.Context, runs string, tab *c.TerminalTab) {
	t, tr := d.theme, d.tr
	n.Box(ctx.Key("terminal-elsewhere")).FillWidth().Padding(8).Shrink(0).Children(func() {
		t.Alert(ctx, u.AlertOptions{
			Icon:    func() { n.Icon(ctx, icons.Get("AlertCircleIcon", false)).Size(16, 16) },
			Content: func() { t.AlertTitle(ctx, tr.TerminalOutsideChatWorktree()) },
			Action: func() {
				busy := d.worktreeBusy(runs)
				if t.Button(ctx, u.ButtonOptions{Label: tr.CommonClose(), Variant: u.ButtonGhost, Size: "sm", Disabled: busy}).Clicked() {
					d.closeTerminalTab(runs, tab.ID, false)
				}
				if t.Button(ctx, u.ButtonOptions{Label: tr.TerminalOpenNew(), Size: "sm", Disabled: busy || !d.canCreateTerminal()}).Clicked() {
					d.replaceTerminal(runs, tab)
				}
			},
		})
	})
}

// viewRunsTerminalIn reports whether view shows one of the Terminals ids that
// run in worktree, as the draft's view does after it moved.
func viewRunsTerminalIn(view *c.ChatView, worktree string, ids []string) bool {
	for _, item := range view.Tabs {
		if tab, ok := item.(*c.TerminalTab); ok && slices.Contains(ids, tab.ID) && tab.RunsIn(view.WorktreeID) == worktree {
			return true
		}
	}
	return false
}

func equalAccountID(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// terminalAccountNotice tells that the agent in a Terminal runs on an account
// other than the one new work here starts on, or on one that reached its limit,
// and offers to continue its session on the account new work would use.
func (d *desktop) terminalAccountNotice(ctx *n.Context, view *desktopTerminal) {
	state, ok := d.terminalAccountState(view)
	if !ok {
		return
	}
	var text []n.Span
	notice, target, found := "", (*string)(nil), false
	t := d.theme
	project := d.accountProject(view.worktreeID)
	_, projectSet := state.ProjectAccount(project)
	current := state.NewWorkAccount(project)
	// A Project keeps its account at its limit, so the notice does not send a
	// session back to it until it works again.
	waiting := projectSet && terminalAccountLimited(state, current, time.Now())
	if !waiting && !equalAccountID(current, view.agentAccount) && (current != nil || !c.ProviderSharesLogin(state.Provider)) {
		changed := d.tr.TerminalAccountChanged
		if projectSet {
			changed = d.tr.TerminalProjectAccountChanged
		}
		text = emphasizedSpans(func(names ...string) string { return changed(names[0], names[1]) }, t.Tokens.Color("foreground"), d.providerAccountLabel(state, view.agentAccount), d.providerAccountLabel(state, current))
		notice = "default:" + accountKey(view.agentAccount) + ":" + accountKey(current)
		target, found = current, true
	} else if until, limited := terminalAccountCooldown(state, view.agentAccount, time.Now()); limited {
		notice = "limit:" + accountKey(view.agentAccount) + ":" + until
		target, found = terminalNextAccount(state, view.agentAccount, time.Now())
		if found {
			text = emphasizedSpans(func(names ...string) string { return d.tr.TerminalAccountLimitedNext(names[0], names[1]) }, t.Tokens.Color("foreground"), d.providerAccountLabel(state, view.agentAccount), d.providerAccountLabel(state, target))
		} else {
			text = emphasizedSpans(func(names ...string) string { return d.tr.TerminalAccountLimited(names[0]) }, t.Tokens.Color("foreground"), d.providerAccountLabel(state, view.agentAccount))
		}
	} else {
		return
	}
	if view.dismissedAccountNotice == notice {
		return
	}
	busy := c.TerminalAgentBusy(view.agentActivity)
	n.Row(ctx.Key("account-notice")).FillWidth().Padding(6, 12).Gap(8).AlignItems(n.Center).Background(t.Tokens.Color("muted")).Role(n.RoleStatus).Children(func() {
		n.Icon(ctx, icons.Get("UserCircleIcon", false)).Size(14, 14).Shrink(0).AccessHidden(true)
		n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
			n.RichText(ctx, text...).FillWidth().MinWidth(0).Wrap().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			if view.accountError != nil {
				n.Text(ctx, d.tr.UserError(view.accountError, "terminal.continueOnAccountFailed")).FillWidth().MinWidth(0).Wrap().
					FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("destructive")).Role(n.RoleAlert)
			}
		})
		if found {
			// The sentence names the account; the button's spoken name repeats
			// it so the button alone says where the session goes.
			button := t.Button(ctx.Key("continue"), u.ButtonOptions{Label: d.tr.TerminalSwitchAndContinue(), Variant: u.ButtonOutline, Size: "xs", Disabled: busy || view.switchingAccount}).Shrink(0).
				Label(d.tr.TerminalContinueOnAccount(d.providerAccountLabel(state, target)))
			if busy {
				t.Tooltip(ctx, button, d.tr.TerminalContinueOnAccountBusy())
			}
			if button.Clicked() {
				d.continueTerminalOnAccount(view, target)
			}
		}
		closeCtx := ctx.Key("close")
		if t.Button(closeCtx, u.ButtonOptions{Label: d.tr.CommonClose(), Variant: u.ButtonGhost, Size: "icon-xs", MutedForeground: true, Children: func() {
			n.Icon(closeCtx, icons.Get("Cancel01Icon", false)).Size(14, 14)
		}}).Shrink(0).Clicked() {
			view.dismissedAccountNotice, view.accountError = notice, nil
			d.window.Invalidate()
		}
	})
}

// terminalAccountState is the account catalog of the agent running in a
// Terminal. The desktop reads this computer's accounts only, so an agent on
// another host has none here.
func (d *desktop) terminalAccountState(view *desktopTerminal) (c.ProviderAccountState, bool) {
	if view.agentInstance == "" || view.exited || view.returnedToShell {
		return c.ProviderAccountState{}, false
	}
	if host, ok := d.chatWorktreeHost(view.worktreeID); !ok || host.ConnectionProfileID != nil {
		return c.ProviderAccountState{}, false
	}
	return d.providerAccountState(view.agentInstance)
}

// terminalDetailsAccount shows the account the agent in a Terminal runs on;
// choosing another continues its session there, as the notice's button does.
func (d *desktop) terminalDetailsAccount(ctx *n.Context, view *desktopTerminal) bool {
	state, ok := d.terminalAccountState(view)
	if !ok {
		return false
	}
	busy := c.TerminalAgentBusy(view.agentActivity)
	reason := ""
	if busy {
		reason = d.tr.TerminalContinueOnAccountBusy()
	}
	shown := d.detailsAccountChoice(ctx, state, view.worktreeID, view.agentAccount, busy || view.switchingAccount, reason, func(account *string) {
		d.continueTerminalOnAccount(view, account)
	})
	if shown && view.accountError != nil {
		d.errorNotice(ctx, view.accountError, "terminal.continueOnAccountFailed")
	}
	return shown
}

// emphasizedSpans formats a message whose values are names and sets the names
// apart by color and weight. The message is translated whole, with markers in
// place of the names, so every language keeps its own word order.
func emphasizedSpans(format func(...string) string, color n.Color, names ...string) []n.Span {
	markers := make([]string, len(names))
	for i := range names {
		markers[i] = "\uE000" + strconv.Itoa(i) + "\uE001"
	}
	message := format(markers...)
	var spans []n.Span
	for message != "" {
		at, which := len(message), -1
		for i, marker := range markers {
			if index := strings.Index(message, marker); index >= 0 && index < at {
				at, which = index, i
			}
		}
		if at > 0 {
			spans = append(spans, n.Span{Text: message[:at]})
		}
		if which < 0 {
			break
		}
		spans = append(spans, n.Span{Text: names[which], Color: color, Weight: 500})
		message = message[at+len(markers[which]):]
	}
	return spans
}

// terminalAccountLimited reports whether the account is waiting for its limit
// to reset.
func terminalAccountLimited(state c.ProviderAccountState, account *string, now time.Time) bool {
	_, limited := terminalAccountCooldown(state, account, now)
	return limited
}

// terminalAccountCooldown is when the account's limit resets, if it has not
// yet.
func terminalAccountCooldown(state c.ProviderAccountState, account *string, now time.Time) (string, bool) {
	for _, entry := range state.Rotation {
		if equalAccountID(entry.AccountID, account) {
			if entry.CooldownUntil == nil {
				return "", false
			}
			until, err := time.Parse(time.RFC3339Nano, *entry.CooldownUntil)
			return *entry.CooldownUntil, err == nil && until.After(now)
		}
	}
	return "", false
}

func accountKey(account *string) string {
	if account == nil {
		return ""
	}
	return *account
}

// terminalNextAccount is the first account after the given one, in switching
// order, that is neither paused, waiting for its limit, nor signed out.
func terminalNextAccount(state c.ProviderAccountState, account *string, now time.Time) (*string, bool) {
	if c.ProviderSharesLogin(state.Provider) {
		// The Terminal goes where the sign-in goes, which the person changes.
		return nil, false
	}
	rotation := providerAccountRotation(state)
	start := slices.IndexFunc(rotation, func(entry c.ProviderAccountRotationEntry) bool { return equalAccountID(entry.AccountID, account) })
	for step := 1; step < len(rotation); step++ {
		entry := rotation[(start+step+len(rotation))%len(rotation)]
		if entry.Paused || terminalAccountLimited(state, entry.AccountID, now) {
			continue
		}
		if entry.AccountID == nil {
			if state.SystemDefault.AuthStatus != "authenticated" {
				continue
			}
		} else if !slices.ContainsFunc(state.Accounts, func(a c.ProviderManagedAccountSummary) bool {
			return a.AccountID == *entry.AccountID && a.AuthStatus == "authenticated"
		}) {
			continue
		}
		return entry.AccountID, true
	}
	return nil, false
}

// continueTerminalOnAccount restarts the Terminal's agent on the account,
// resuming its session. The view keeps its stream, so the new process shows
// in place.
func (d *desktop) continueTerminalOnAccount(view *desktopTerminal, account *string) {
	stream := view.stream
	if stream == nil {
		return
	}
	view.switchingAccount, view.accountError = true, nil
	input := stream.input
	input.Colors = terminalColors(terminalTheme(d.theme))
	input.ProviderAccountID = account
	go func() {
		ctx, cancel := context.WithTimeout(stream.ctx, 30*time.Second)
		defer cancel()
		err := stream.client.Request(ctx, "terminal.agent.continueOnAccount", input, nil)
		mygo.RunOnMain(func() {
			view.switchingAccount, view.accountError = false, err
			d.window.Invalidate()
		})
	}()
	d.window.Invalidate()
}
