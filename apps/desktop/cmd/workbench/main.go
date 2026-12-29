// Command hearth is the native application, backed by a supervised Go Runtime.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/browser"
	"github.com/JonZhang3/hearth/apps/desktop/internal/fileicons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/platform"

	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtimeclient"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type desktop struct {
	dataRoot                    string
	preferenceReload            preferenceReloadState
	mcpVault                    func(string, string) (string, error)
	historyPreviewDirs          []string
	pictureCopies               []string // folders of pictures handed to other applications
	visiblePDFs, visibleVideos  []*fileView
	videoStreams                videoStreams
	diffMedia                   diffMediaStore
	quitRequest                 *desktopQuitRequest
	hideAfterFullScreen         bool
	quitDialog                  u.DialogState
	closeOperations             int
	simulatorSaving             int // recordings stopped whose video the Runtime is still saving
	simulatorSaveClose          simulatorSaveCloseState
	providerHistoryDialog       nativeProviderHistoryDialog
	browser                     browserWorktree
	simulators                  map[string]*simulatorTabView
	fileClose                   fileCloseState
	queuedFileCloses            map[viewTabTarget]bool
	worktreeWrites              []viewWrite
	worktreeWriting             bool
	viewTabSelection            map[string]*string
	worktreeInFlight            map[string]bool
	otherWorktreeWritesInFlight int
	runtimeRecoveryPending      bool
	explorer                    explorerState
	rightSidebar                rightSidebarState
	panels                      panelFolderState
	worktreeToolbarMenu         u.ContextMenuState
	webServers                  webServerWatch
	downloads                   downloadList
	downloadHistory             *downloadHistory
	sourceControl               sourceControlState
	terminals                   map[string]*desktopTerminal
	terminalAnnotations         map[string]*terminalAnnotationList // By agent Terminal Tab.
	appIcon                     applicationIcon
	terminalClose               terminalCloseState
	messageRewind               messageRewindState
	pluginApprovals             pluginApprovalState
	providerSwitch              providerSwitchState
	terminalLink                *pendingTerminalLink
	sidebarTerminal             *c.TerminalTarget
	terminalLinkGeneration      uint64
	terminalShutdownStarted     bool
	terminalShutdownDone        bool
	updates                     desktopApplicationUpdates
	power                       desktopPower
	notificationAudio           func([]byte, int) error
	preferences                 *app.PreferenceStore
	settings                    settingsView
	archived                    archivedSettings
	notifications               notificationState
	toasts                      *u.ToastStore
	toaster                     u.ToasterState
	captures                    u.CaptureTrayState
	captureLightbox             u.ImageLightboxState
	runtimeEpoch                uint64            // grows when the Runtime is back
	hostEpochs                  map[string]uint64 // each SSH host's, when it or its service is back
	mediaSound                  u.MediaSound      // of every player
	videoScreen                 *videoScreen
	videoScreenLeaving          bool // the window leaves full screen once it entered
	lightboxShown               bool // an image or video covers the window in this build
	windowButtonsHidden         bool
	captureWatches              map[string]context.CancelFunc
	toastWindow                 *mygo.Window
	chat                        chatAreaState
	sshAuth                     sshAuthenticationView
	sshProject                  *sshProjectState
	removal                     *projectRemovalState
	projectRelink               *projectRelinkState
	client                      *runtimeclient.Client
	projectMenu                 projectMenuState
	commandRuns                 commandRunsState
	chatEndings                 chatEndings
	chatServices                chatServicesWatch
	scriptLists                 map[string]*projectScriptList
	worktreeRename              worktreeRenameState
	worktreeRemoval             *sidebarWorktreeRemoval
	worktreeCreate              *sidebarWorktreeCreate
	// pendingNewChat is the Worktree whose selection should end in a new Chat.
	pendingNewChat             string
	sidebarNavigating          bool
	chatViewNavigations        map[string]int
	navigationID               atomic.Uint64
	navigationFallback         *app.ActivatedProjects
	navigationReadVersion      uint64
	worktreePublicationVersion uint64
	worktreePublications       map[string]viewPublication
	retiredTerminalTabs        map[viewTabTarget]bool
	closingTerminals           map[viewTabTarget]bool
	// replacingTerminals opens a new Terminal in the named view once the
	// Terminal it replaces has closed.
	replacingTerminals              map[viewTabTarget]string
	terminatingTerminals            map[viewTabTarget]bool
	movingChatWorktrees             map[string]bool
	closingChats                    map[viewTabTarget]bool
	runtimeRecovering               bool
	sidebarChats                    sidebarChatState
	quickOpen                       quickOpenState
	keymap                          shortcutState
	zoomCommandAt                   time.Time // when a zoom command last ran
	menu                            applicationMenu
	sidebarProviders                sidebarProviderUpdatesState
	providerUsage                   providerUsageView
	resourceUsage                   resourceUsageView
	sidebarChatActions              sidebarChatActions
	scriptEditor                    *scriptEditorState
	sidebarState                    *c.SidebarState
	projectIcons                    map[string]*desktopProjectIcon
	projectRefreshing               bool
	projectCommandsView             projectCommandsView
	window                          *mygo.Window
	owner                           *app.ProjectActivation
	data                            *app.ActivatedProjects
	theme                           *u.Theme
	tr                              i18n.Translator
	layout                          *app.ShellLayout
	shell                           u.WorkbenchState
	logo                            assets.LogoState
	hearthling                      *assets.HearthlingState // The companion of the Chat presented last.
	onboarding                      onboardingState
	opening                         *openingState        // While the first launch's animation plays.
	hearthlingArrives               bool                 // Turned on in Settings and not shown since.
	tabs                            map[string]*viewTabs // by ViewIdentity
	presentedTabs                   *viewTabs
	collapsed                       map[string]bool
	palette, confirmation           bool
	projectAdding                   bool
	paletteState, confirmationState u.DialogState
	projectCommands                 u.CommandState
	projectAdd                      *projectAddState
	projectMerge                    *projectMergeState
	query, pendingPath              string
	// failure is why the last Project could not be added.
	failure  i18n.UserMessage
	external externalApplicationState
}

// Show an application-level notice when there is no main window yet.
func showStartupNotice(title, message, detail string) {
	log.Print(message)
	mygo.App.WhenReady(func() {
		go func() {
			if _, err := mygo.Dialog.Message(mygo.MessageOptions{
				Type: mygo.MessageWarning, Title: title, Message: message, Detail: detail,
			}); err != nil {
				log.Print(err)
			}
			mygo.RunOnMain(mygo.App.Quit)
		}()
	})
	if err := mygo.App.Run(); err != nil {
		log.Print(err)
	}
}

// runtimeStartupNotice explains why Hearth could not open its data or start its
// Runtime.
func runtimeStartupNotice(tr i18n.Translator, err error) (title, message string) {
	code := ""
	var failure *c.RuntimeError
	if errors.As(err, &failure) && failure != nil {
		code = failure.Code
	}
	switch code {
	case "STORAGE_VERSION":
		return tr.StartupErrorsDataTitle(), tr.StartupErrorsVersion()
	case "STORAGE_CORRUPT":
		return tr.StartupErrorsDataTitle(), tr.StartupErrorsCorrupt()
	case "STORAGE_UNAVAILABLE":
		return tr.StartupErrorsDataTitle(), tr.StartupErrorsUnavailable()
	case "RUNTIME_STARTUP_TIMEOUT":
		return tr.StartupErrorsServiceTitle(), tr.UserErrorsStartupTimeout()
	default:
		return tr.StartupErrorsServiceTitle(), tr.StartupErrorsService()
	}
}

func main() {
	name := "Hearth"
	if developmentBuild == "1" {
		name = "Hearth Dev"
	}
	mygo.App.SetName(name)

	root := flag.String("data-root", "", "absolute Hearth data directory")
	workRoot := flag.String("work-root", "", "absolute managed Worktree directory")
	runtimePath := flag.String("runtime", "", "Runtime executable")
	flag.Parse()
	if *root == "" {
		if exe, err := os.Executable(); err == nil {
			configPath := filepath.Join(filepath.Dir(exe), "dev-launch.json")
			if runtime.GOOS == "darwin" {
				configPath = filepath.Join(filepath.Dir(exe), "..", "Resources", "dev-launch.json")
			}
			if raw, err := os.ReadFile(configPath); err == nil {
				var config struct{ DataRoot string }
				if json.Unmarshal(raw, &config) == nil {
					*root = config.DataRoot
				}
			}
		}
	}
	if *root == "" {
		data, work, err := defaultDesktopPaths()
		if err != nil {
			log.Fatal(err)
		}
		*root = data
		if *workRoot == "" {
			*workRoot = work
		}
	}
	if !filepath.IsAbs(*root) {
		log.Fatal("absolute data-root required")
	}
	if *runtimePath == "" {
		exe, err := os.Executable()
		if err != nil {
			log.Fatal(err)
		}
		*runtimePath = filepath.Join(filepath.Dir(exe), "hearth-runtime")
	}
	// The Runtime creates its database, so this has to be asked before it starts.
	_, err := os.Stat(filepath.Join(*root, "hearth.sqlite3"))
	windowTests := os.Getenv("HEARTH_RUN_WINDOW_TESTS") == "1"
	firstLaunch := errors.Is(err, fs.ErrNotExist) && !windowTests
	var readyBrowserHost atomic.Pointer[desktop]
	defer readyBrowserHost.Store(nil)
	vault := platform.NewMcpVault(*root, mygo.Shell.OpenExternal)
	arguments := []string{"--data-root", *root, "--work-root", *workRoot, "--desktop-pid", fmt.Sprint(os.Getpid()), "--app-version", mygo.App.Version()}
	if firstLaunch {
		arguments = append(arguments, "--await-opening")
	}
	if developmentBuild == "1" {
		arguments = append(arguments, "--development")
	}
	client, err := runtimeclient.StartSupervisedWithHosts(*runtimePath, vault, func(ctx context.Context, request c.BrowserAgentRequest) c.BrowserAgentResult {
		if d := readyBrowserHost.Load(); d != nil {
			return d.callBrowserAgent(ctx, request)
		}
		return c.BrowserAgentResult{Error: "Browser is unavailable"}
	}, arguments...)
	if err != nil {
		log.Print(err)
		// The workbench never opens, so its language is chosen here.
		preferences := app.OpenPreferences(*root, func(err error) { log.Print(err) })
		tr := i18n.Translator{Locale: app.ResolveLanguage(preferences.Current.Language, mygo.App.PreferredLanguages())}
		title, message := runtimeStartupNotice(tr, err)
		// The folder and the technical message help to find the cause.
		showStartupNotice(title, message, *root+"\n\n"+err.Error())
		return
	}
	defer client.Close()
	d := &desktop{dataRoot: *root, client: client, mcpVault: vault, owner: app.NewProjectActivation(client), theme: u.NewTheme(true, nil), tr: i18n.Translator{Locale: "zh-CN"}, tabs: map[string]*viewTabs{}, collapsed: map[string]bool{}}
	d.preferences = app.OpenPreferences(*root, func(err error) { log.Print(err) })
	// A write that kept a hand edit shows the file's value at once.
	d.preferences.OnExternalEdit(func() { go mygo.RunOnMain(d.reloadPreferences) })
	defer d.preferences.Close()
	// After an update from a version without the opening, it plays once too, but
	// without the pages: everything they ask is already set up. Someone still on
	// the pages has seen it. The Runtime does not wait this time, as the system
	// asked its questions long ago, and the workbench is ready sooner.
	showOpening := firstLaunch || !windowTests && !d.preferences.Current.OpeningSeen && !d.preferences.Current.Onboarding
	if showOpening || d.preferences.Current.Onboarding {
		d.preferences.Update(func(p *app.Preferences) {
			p.OpeningSeen = true
			p.Onboarding = p.Onboarding || firstLaunch
		})
	}
	for id := range d.preferences.Current.SidebarCollapsedProjects {
		d.collapsed[id] = true
	}
	if os.Getenv("HEARTH_RUN_WINDOW_TESTS") == "1" && os.Getenv("HEARTH_VALIDATE_SETTINGS") == "1" {
		d.settings.layoutEvidencePath = filepath.Join(*root, "validation-settings-layout.json")
	}
	d.toasts = u.NewToastStore(func() {
		mygo.RunOnMain(func() {
			if d.toastWindow != nil {
				d.toastWindow.Invalidate()
			}
		})
	})
	defer d.toasts.Close()
	defer func() {
		for _, dir := range append(d.historyPreviewDirs, d.pictureCopies...) {
			_ = os.RemoveAll(dir)
		}
	}()
	detachToasts := d.toasts.Attach()
	defer detachToasts()
	d.layout = app.OpenShellLayout(filepath.Join(*root, "shell.json"), func(err error) { log.Print(err) })
	d.sidebarState, err = client.GetSidebarState(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	d.data, err = d.owner.Load(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	d.mountSSHAuthentication()
	d.mountNotifications()
	defer d.notifications.stop()
	d.mountPower()
	d.mountDownloadHistory(*root)
	defer d.power.stop()
	d.mountExplorer(*root)
	defer d.stopExplorer()
	defer func() {
		for id := range d.terminals {
			d.releaseTerminalView(id)
		}
	}()
	d.mountChat()
	defer d.chat.stop()
	defer d.mountSidebarChats()()
	defer d.mountSidebarProviderUpdates()()
	defer d.mountProviderUsage()()
	d.updateSSHAuthenticationScope()
	defer d.sshAuth.controller.Unmount()
	defer d.sshAuth.stop()
	defer client.OnRuntimeRecovered(func() {
		mygo.RunOnMain(func() {
			d.runtimeRecoveryPending = true
			if firstLaunch && d.opening == nil {
				// The new Runtime waits for the opening again.
				d.reportOpeningEnd()
			}
			d.resetBrowserAgents()
			d.resetResourceUsage()
			d.providerUsage.loaded, d.providerUsage.lastOpenRefresh, d.providerUsage.values = false, time.Time{}, nil
			d.settings.providers.accounts.values, d.settings.providers.accounts.err = nil, nil
			if d.settings.providers.settings == nil {
				// The stopped Runtime may have failed the load; try again.
				d.settings.providers.err = nil
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	})()
	mygo.App.WhenReady(func() {
		d.window = mygo.NewWindow(mygo.WindowOptions{
			Title:     mygo.App.Name(),
			ForceSRGB: runtime.GOOS == "darwin",
			Width:     1100,
			Height:    780,
			Maximized: true,
			MinWidth:  840,
			MinHeight: 620,
			// The opening shows the window itself.
			Hidden: showOpening,
			// An inset title bar adds an empty AppKit toolbar to the full-screen reveal.
			TitleBarStyle:        mygo.TitleBarHidden,
			TitleBarHeight:       int(u.WindowTitleBarHeight),
			TrafficLightPosition: &mygo.Point{X: 16, Y: 19},
			Content:              n.View(d.render),
		})
		d.setToastWindow(d.window)
		d.mountBrowser(filepath.Join(*root, "browser"))
		d.warmBrowserEngine()
		readyBrowserHost.Store(d)
		d.mountResourceUsage()
		d.mountHostActivity(*root)
		d.mountApplicationUpdates(*root)
		d.applyPreferences()
		d.installApplicationMenu()
		platform.WatchSwitcherKeys(d.chatSwitcherEscaped, d.chatSwitcherModifiers)
		d.installSettingsValidationMenu()
		d.window.OnBlur(func() {
			for _, view := range d.chat.views {
				if view.draft != nil && view.draft.ViewSnapshot().Dirty {
					d.flushChat(view)
				}
			}
			if d.preferences.Current.AutoSaveMode == "on-window-change" {
				d.saveAllFiles()
			}
		})
		if showOpening && !d.playOpening() {
			d.window.Show()
			d.reportOpeningEnd()
		}
		if !d.onboardingShown() && d.opening == nil {
			d.requestInitialNotificationPermission()
		}
		d.refreshProjects()
		d.window.OnFocus(func() {
			d.setToastWindow(d.window)
			d.reloadPreferences()
			d.refreshProjects()
			// Attached files may have moved while another app was in front.
			d.window.Invalidate()
			for _, id := range d.explorer.activeWorktrees {
				if v := d.explorer.views[id]; v != nil {
					d.scheduleExplorerGit(v)
				}
			}
			if d.settings.open && d.settings.section == "notifications" {
				d.refreshNotificationPermission(false)
			}
			d.recheckPlugins()
			d.rereadSharedLogin()
			if d.onboardingShown() && d.onboarding.step == onboardingAgents {
				// An Agent may have been installed or signed in to meanwhile.
				d.refreshProviderSettings("")
			}
		})
		// A quit starts here (Quit menu, Cmd+Q, Dock, update, session end);
		// a close the window receives without one is its close button.
		mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { d.beginQuit() })
		mygo.App.OnQuitCanceled(d.dropUnstartedQuit)
		d.window.OnClose(d.handleApplicationClose)
		d.watchVideoScreen()
		// Close Tab and the close button hide the window; the Dock
		// icon brings it back.
		mygo.App.OnActivate(func(hasVisibleWindows bool) {
			if !hasVisibleWindows && d.quitRequest == nil {
				d.window.Show()
			}
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Print(err)
	}
	d.stopResourceUsage()
	client.Close()
	// CEF tears down process-wide resources on its initialization thread.
	// The window close callback only drains guests while AppKit still runs.
	if d.browser.engine != nil {
		d.browser.engine.Shutdown()
	}
	if err := browser.PurgeRetiredProfiles(d.browser.profileRoot, d.browser.profileVersions); err != nil {
		log.Printf("Remove retired browser profiles: %v", err)
	}
}

// beginQuit keeps the pending request, so a quit resumed after its work
// settles closes the window it was waiting on.
func (d *desktop) beginQuit() {
	if d.opening != nil {
		// Work that waits for the opening would hold up the quit.
		d.reportOpeningEnd()
	}
	// A setting changed just before quitting is written now, not after a delay.
	d.preferences.Close()
	// So is a text still being typed in Settings: its field never loses focus.
	if d.settings.open {
		d.commitSourcePrompt()
		d.commitAgentModels()
	}
	if d.quitRequest == nil {
		d.quitRequest = &desktopQuitRequest{}
	}
}

// dropUnstartedQuit clears a quit canceled before the window saw it, so the
// close button and the Dock go back to hiding and showing the window. A quit
// the window is waiting on keeps its request until it resumes or is canceled.
func (d *desktop) dropUnstartedQuit() {
	if request := d.quitRequest; request != nil && !request.waiting && !request.approved {
		d.cancelApplicationClose(nil)
	}
}

// closeButtonHidesWindow: only macOS has a Dock icon to show a hidden window
// again. Elsewhere the close button quits.
var closeButtonHidesWindow = runtime.GOOS == "darwin"

func (d *desktop) handleApplicationClose(e *mygo.CloseEvent) {
	if d.quitRequest == nil {
		if closeButtonHidesWindow {
			e.PreventDefault()
			d.hideMainWindow()
			return
		}
		d.beginQuit()
	}
	request := d.quitRequest
	previousProgress := request.progress
	// A quit that has to wait, for work to settle or for the user to resolve
	// dirty drafts, shows the window Close Tab may have hidden.
	defer func() {
		if !e.DefaultPrevented() || d.quitRequest != request {
			return
		}
		progressChanged := !request.waiting || request.progress != previousProgress
		request.waiting = true
		if d.window != nil {
			if progressChanged {
				d.window.Invalidate()
			}
			if !d.window.IsVisible() {
				d.window.Show()
			}
		}
	}()
	if request.approved {
		return
	}
	if d.closeOperations > 0 || d.sourceControl.writes > 0 || d.resourceUsage.action.busy || d.explorer.autoSave.busy ||
		d.otherWorktreeWritesInFlight > 0 || slices.ContainsFunc(d.worktreeWrites, func(write viewWrite) bool { return !write.browserSave }) ||
		len(d.explorer.mutations) > 0 || d.fileClose.open || d.fileClose.pending || d.fileClose.finishing || d.chat.closing || d.explorer.closing {
		e.PreventDefault()
		return
	}
	if d.flushFilesBeforeClose() || d.inspectFilesBeforeClose() || d.flushChatsBeforeClose() {
		e.PreventDefault()
		return
	}
	d.browser.quitRequested = true
	if !d.advanceQuitSteps(request) {
		e.PreventDefault()
		return
	}
	for _, view := range d.terminals {
		if view.window != nil {
			view.window.Close()
		}
	}
	request.approved = true
}

// Register before launching work. RunOnMain returns after the result and any
// dependent writes have been applied, even when the window is hidden.
func (d *desktop) runCloseWork(work func()) {
	settled := d.beginCloseWork()
	go func() {
		defer mygo.RunOnMain(settled)
		work()
	}()
}

func (d *desktop) beginCloseWork() func() {
	d.closeOperations++
	return func() {
		d.closeOperations--
		d.advanceFileClose()
		d.resumeApplicationClose()
	}
}

func (d *desktop) resumeApplicationClose() {
	if d.window == nil {
		return
	}
	if next := d.nextCloseAttempt(d.window.Close); next != nil {
		go mygo.RunOnMain(next)
	}
}

// A canceled request cannot close a later window or take over a new request.
func (d *desktop) nextCloseAttempt(closeWindow func()) func() {
	request := d.quitRequest
	if request == nil || request.scheduled || request.approved || d.closeOperations != 0 {
		return nil
	}
	request.scheduled = true
	return func() {
		if d.quitRequest != request {
			return
		}
		request.scheduled = false
		if !request.approved && d.closeOperations == 0 {
			closeWindow()
		}
	}
}

func (d *desktop) cancelApplicationClose(err error) {
	d.quitRequest = nil
	if d.window != nil {
		d.window.Invalidate()
	}
	d.fileClose.approved = false
	d.browser.quitRequested = false
	if !d.chat.closing && d.updates.owner != nil {
		d.updates.requested = false
		d.updates.owner.AbortInstall(err)
	}
}

// applyNavigation keeps intermediate selections off screen. If the last
// request fails, the last committed selection is the durable fallback.
func (d *desktop) applyNavigation(data *app.ActivatedProjects) bool {
	if data != nil && data.Session != nil {
		worktree := data.Session.WorktreeID
		if latest := d.worktreePublications[worktree]; latest.version > 0 && latest.session == nil {
			if latest.version > d.navigationReadVersion {
				data = nil
			} else {
				// A fresh successful activation can reopen a previously removed Worktree.
				delete(d.worktreePublications, worktree)
			}
		}
	}
	if data != nil {
		data.Session = d.withoutRetiredTerminals(d.chatViewAfterRead(data.Session, d.navigationReadVersion))
		d.navigationFallback = data
	}
	nav := &d.explorer.autoSave
	if nav.pendingNavigation != nil || nav.nextWorktree != "" || nav.nextSidebarChat != nil || d.navigationFallback == nil {
		return false
	}
	next := d.navigationFallback
	d.navigationFallback = nil
	// Selection reads a project list too. Keep the current projection when
	// it already knows the target, since project edits can finish meanwhile.
	if d.data != nil && next.Session != nil && d.projectForWorktree(next.Session.WorktreeID) != nil {
		next.Projects = d.data.Projects
	}
	d.mergeCurrentFileDrafts(next.Session)
	d.data = next
	if next.Session != nil {
		d.recordViewPublication(next.Session.WorktreeID, next.Session)
		// Restored Terminals of a checkout that vanished while Hearth was away.
		d.closeMissingWorktreeViews(next.Session)
	}
	d.updateSSHAuthenticationScope()
	d.redirectUnavailableLanding()
	return data != nil
}

// worktreeBusy reports whether a Worktree takes no actions right now.
func (d *desktop) worktreeBusy(id string) bool {
	return d.movingChatWorktrees[id] || d.worktreeBlocked(id)
}

// worktreeBlocked is worktreeBusy without the brief move of a Chat between
// Worktrees. Sidebar rows dim by it, since dimming for a move would flash them.
func (d *desktop) worktreeBlocked(id string) bool {
	if d.runtimeRecovering || d.fileClose.application && (d.fileClose.pending || d.fileClose.finishing || d.fileClose.open) || d.terminalShutdownStarted {
		return true
	}
	if state := d.worktreeRemoval; state != nil && state.busy && state.inspection != nil && state.worktree.ID == id {
		return true
	}
	if state := d.removal; state != nil && state.busy {
		return slices.ContainsFunc(state.project.Worktrees, func(worktree c.Worktree) bool { return worktree.ID == id })
	}
	return false
}

func (d *desktop) beginWorktreeNavigation() func() bool {
	d.sidebarNavigating = true
	return d.newWorktreeNavigationIntent()
}

func (d *desktop) newWorktreeNavigationIntent() func() bool {
	d.navigationReadVersion = d.worktreePublicationVersion
	token := d.navigationID.Add(1)
	return func() bool { return d.navigationID.Load() == token }
}

func (d *desktop) clearDeferredWorktreeNavigation() {
	nav := &d.explorer.autoSave
	nav.pendingNavigation, nav.nextWorktree, nav.nextSidebarChat = nil, "", nil
	d.terminalLink, d.sidebarTerminal, d.pendingNewChat = nil, nil, ""
	d.notifications.pendingChat = chatNotificationTarget{}
}

func (d *desktop) completeWorktreeSelection(id string) {
	current := d.beginWorktreeNavigation()
	link, terminal, newChat := d.terminalLink, d.sidebarTerminal, d.pendingNewChat == id
	d.terminalLink, d.sidebarTerminal, d.pendingNewChat = nil, nil, ""
	var data *app.ActivatedProjects
	d.enqueueWorktreeOperation(id, func(ctx context.Context) (*c.ChatView, error) {
		var err error
		data, err = d.owner.SelectWhileCurrent(ctx, id, current)
		if err != nil && current() {
			data, _ = d.owner.Load(ctx)
		}
		return nil, err
	}, func(err error) {
		if !current() {
			return
		}
		d.sidebarNavigating = false
		if err != nil {
			d.toastError(d.tr.ErrorTitlesOpenProject(), err, "userErrors.project")
		}
		if !d.applyNavigation(data) || err != nil || d.data.Session == nil {
			return
		}
		if link != nil && d.data.Session.WorktreeID == link.worktree {
			if link.page != "" {
				d.createBrowserAt(link.page)
			} else {
				d.openTerminalWorktreeTarget(link.target)
			}
		}
		// The pending target may be any tab kind when the recent-tab switcher navigates.
		if terminal != nil && d.data.Session.WorktreeID == terminal.WorktreeID && viewHasTab(d.presentedChatView(), terminal.TabID) {
			d.activateSidebarTerminal(terminal.TabID)
		}
		if newChat && d.data.Session.WorktreeID == id {
			d.showChatLanding()
		}
	})
}

// add adds a folder as a Project. If the folder may be a Project that moved,
// input can ask for an offer to relink that one instead.
func (d *desktop) add(input c.ProjectAddInput) {
	if d.projectAddBlocked() {
		return
	}
	d.projectAdding = true
	d.failure = i18n.UserMessage{}
	current := d.beginProjectNavigation()
	d.runCloseWork(func() {
		ctx := context.Background()
		result, data, err := d.owner.AddWhileCurrent(ctx, input, current)
		data = d.projectNavigationResult(ctx, current, data)
		mygo.RunOnMain(func() {
			d.projectAdding = false
			var project *c.ProjectWithWorktrees
			if result != nil {
				project = result.Project
			}
			d.finishProjectNavigation(current, data, project)
			if err != nil {
				d.failure = d.tr.ExplainError(err, "userErrors.project")
			} else if result.Status == "confirmation-required" && len(result.Repositories) > 0 {
				d.offerFolders(result.Repositories, result.Path)
			} else if result.Status == "confirmation-required" {
				d.pendingPath = result.Path
				d.confirmation = true
			} else if result.Status == "relink-offered" {
				d.projectRelink = &projectRelinkState{question: relinkOffered, open: true, activate: true, projects: []c.ProjectRelinkCandidate{*result.Relink}}
			} else {
				d.palette = false
				d.confirmation = false
				d.pendingPath = ""
				d.dismissRelink()
			}
			d.window.Invalidate()
		})
	})
}
func (d *desktop) choose() {
	if d.projectAddBlocked() {
		return
	}
	d.projectAdding = true
	d.runCloseWork(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: d.tr.ProjectAddSelectDirectory(), Directory: true, Multiple: true})
		mygo.RunOnMain(func() {
			d.projectAdding = false
			if err != nil {
				d.failure = d.tr.ExplainError(err, "userErrors.project")
			} else if len(paths) > 1 {
				d.offerFolders(paths, "")
			} else if len(paths) > 0 {
				d.add(c.ProjectAddInput{Path: paths[0], Mode: "detect", OfferRelink: true})
			}
			d.window.Invalidate()
		})
	})
}

// worktreeName is a Worktree's name as people see it: its own name, else its
// branch, else its directory.
func worktreeName(w c.Worktree) string {
	if w.DisplayName != nil && *w.DisplayName != nil && **w.DisplayName != "" {
		return **w.DisplayName
	}
	if w.Branch != nil && *w.Branch != "" {
		return *w.Branch
	}
	return filepath.Base(w.Path)
}
func (d *desktop) render(ctx *n.Context) {
	ctx.SetZoom(d.interfaceZoom())
	previous, previousVideos := d.visiblePDFs, d.visibleVideos
	d.visiblePDFs, d.visibleVideos = nil, nil
	d.lightboxShown = false
	d.diffMedia.beginBuild()
	defer func() {
		d.syncWindowButtons()
		if d.diffMedia.endBuild() {
			ctx.AnimationFrame()
		}
		for _, v := range previous {
			if !slices.Contains(d.visiblePDFs, v) {
				v.pdf.hide()
			}
		}
		for _, v := range previousVideos {
			if !slices.Contains(d.visibleVideos, v) {
				v.hideFileVideo()
			}
		}
	}()
	d.processBrowserEvents()
	if d.runtimeRecoveryPending && !d.applicationWorkPending() && !d.explorer.autoSave.busy {
		d.runtimeRecoveryPending = false
		d.recoverRuntime()
	}
	if d.quitRequest == nil && !d.runtimeRecovering && !d.sidebarNavigating && !d.projectAdding && d.notifications.pendingChat.threadID != "" {
		target := d.notifications.pendingChat
		d.notifications.pendingChat = chatNotificationTarget{}
		d.openNotificationChat(target)
	}
	d.clearVisibleChatNotifications()
	d.applyPreferences()
	d.updateResourceUsageVisibility()
	t, tr := d.theme, d.tr
	t.Apply(ctx)
	t.InputObserver = d.power.observeActivity
	t.TransientOverlayProvider(ctx, func() {
		d.syncShortcutPreferences()
		d.observeChatVisit()
		d.dispatchWindowShortcuts(ctx)
		toggleSidebar := d.quickOpen.toggleSidebar
		d.quickOpen.toggleSidebar = false
		workbenchVisible := !d.settings.open
		d.syncRightSidebarView()
		n.Box(ctx).Key("retained-workbench").Fill().Hidden(d.settings.open).ObserveInput(func(ev n.InputEvent) { d.chatSwitcherReleased(ev) }).Children(func() {
			if d.onboardingShown() {
				d.onboardingPage(ctx.Key("onboarding"))
			} else {
				t.Workbench(ctx, &d.shell, u.WorkbenchOptions{Layout: d.layout, Translate: tr, ToolsVisible: d.rightSidebarVisible(), ToolsWidth: d.rightSidebarWidth(), TitleBar: windowTitleBarHeight(ctx), FullScreen: d.window != nil && d.window.IsFullScreen(), ToggleRequested: toggleSidebar}, u.WorkbenchSlots{
					Sidebar: func() { d.sidebar(ctx) }, Main: func(widths app.ShellWidths) { d.main(ctx, widths) }, Status: func() { d.workbenchStatus(ctx) },
				})
			}
			d.dialogs(ctx)
			d.projectDialogs(ctx)
			d.sidebarChatDialogs(ctx)
			d.chatEndingDialogs(ctx)
			d.sidebarChatDepartureLayer(ctx)
			for _, worktree := range d.panelRepositories() {
				d.sourceCommitDialog(ctx.Key("source-commit").Key(worktree), worktree)
			}
			d.sourceBranchDialogs(ctx.Key("source-branch"))
			d.renderProviderHistoryDialog(ctx.Key("provider-history"))
			d.chatContextDialog(ctx.Key("chat-context"))
			d.captureTray(ctx.Key("capture-tray"))
		})
		n.Box(ctx).Key("retained-settings").Absolute().Fill().Hidden(!d.settings.open).Children(func() {
			if d.preferences != nil {
				d.settingsPage(ctx)
			}
		})
		if hasWindowTitleBar && !d.onboardingShown() {
			d.windowTitleBar(ctx.Key("window-title-bar"))
		}
		d.videoScreenOverlay(ctx.Key("video-screen"))
		// Project and Worktree dialogs open from both the Sidebar and Project settings.
		d.worktreeRenameDialog(ctx)
		d.worktreeRemovalDialog(ctx)
		d.worktreeCreateDialog(ctx)
		d.projectRemovalDialog(ctx)
		d.projectAddDialogs(ctx.Key("project-add"))
		d.projectRelinkDialog(ctx)
		d.projectMergeDialog(ctx)
		d.browserClearDataDialog(ctx.Key("browser-clear-data"))
		d.projectCommandsDialog(ctx)
		d.projectCommandDeleteDialog(ctx)
		d.scriptDialog(ctx)
		d.sshProjectDialog(ctx)
		d.explorerDialogs(ctx)
		d.applicationCloseDialog(ctx)
		d.fileCloseDialog(ctx)
		d.terminalCloseDialog(ctx)
		d.messageRewindDialog(ctx)
		d.providerSwitchDialog(ctx)
		d.simulatorSaveCloseDialog(ctx)
		d.sshAuthenticationDialog(ctx)
		d.pluginApprovalDialog(ctx.Key("plugin-approval"))
		d.updateFileAutoSave()
		if workbenchVisible && !d.settings.open && d.settings.returnFocus {
			d.settings.focus.Restore(ctx)
			d.settings.returnFocus = false
		}
		d.quickOpenDialog(ctx)
		d.chatSwitcherOverlay(ctx)
		d.zoomLabel(ctx)
		d.renderToasts(ctx, d.window, &d.toaster, true)
	})
	d.syncApplicationMenu()
}

// Transfer presentation without restarting the remaining lifetime or keeping the old hover pause.
func (d *desktop) setToastWindow(w *mygo.Window) {
	if d.toastWindow == w {
		return
	}
	previous := d.toastWindow
	d.toastWindow = w
	d.toasts.SetPaused(false)
	if previous != nil && !previous.IsDestroyed() {
		previous.Invalidate()
	}
	if w != nil {
		w.Invalidate()
	}
}

func (d *desktop) renderToasts(ctx *n.Context, w *mygo.Window, state *u.ToasterState, customHeader bool) {
	if w == nil || d.toastWindow != w {
		state.Unmount(ctx)
		return
	}
	var safeTop float32
	if customHeader {
		safeTop = 52 + u.WindowButtonsDrop(ctx)
		if hasWindowTitleBar {
			safeTop = windowTitleBarHeight(ctx) + u.MorphingTabsHeaderHeight
		}
	}
	d.theme.Toaster(ctx, d.toasts, state, u.ToasterOptions{Label: d.tr.SettingsSectionsNotifications(), CloseLabel: d.tr.CommonClose(), SafeTop: safeTop})
}

// main lays out the presented Worktree beside its right Sidebar.
func (d *desktop) main(ctx *n.Context, widths app.ShellWidths) {
	row := n.Row(ctx).Key("worktree-with-tools").Fill().MinWidth(0)
	sidebar := d.layoutRightSidebar(row, widths)
	watched := d.explorerWatchTargets(sidebar.view)
	d.activateExplorerViews(watched)
	row.Children(func() {
		content := n.Box(ctx).Key("worktree-main").Grow(1).MinWidth(0).FillHeight()
		if sidebar.expanded {
			// The expanded Sidebar covers the Worktree, which stays mounted.
			content.Clip().Disabled(true).DimDisabled(false).AccessHidden(true)
		}
		if sidebar.fill {
			content.Grow(0)
		}
		content.Children(func() { d.chatViewContent(ctx) })
		d.renderRightSidebar(ctx, widths, sidebar)
	})
	for _, v := range watched {
		d.syncExplorerWatch(v)
	}
}

// sidebarCreateButton opens something in the right Sidebar of the presented
// view. It sits beside New chat, quieter than it. blocked says why a disabled
// button cannot open anything, when that does not pass by itself.
func (d *desktop) sidebarCreateButton(ctx *n.Context, label, icon string, command shortcuts.CommandID, disabled bool, blocked string) bool {
	t := d.theme
	tip := label
	if blocked != "" {
		tip += " · " + blocked
	} else if hint := shortcuts.FormatCommand(command, shortcuts.Current(), d.keymap.overrides); hint != "" {
		tip += "  " + hint
	}
	clicked := false
	slot := n.Box(ctx.Key(icon)).Size(32, 32).Shrink(0)
	slot.Children(func() {
		button := t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon", Disabled: disabled, Children: func() {
			n.Icon(ctx, icons.Get(icon, false)).Size(16, 16)
		}}).Size(32, 32).Radius(u.RadiusLG).FocusRingOffset(-2)
		if disabled || !button.Hovered() {
			button.TextColor(t.Tokens.Color("icon"))
		}
		clicked = button.Clicked()
		// A disabled control never reports hover, so its slot shows the tip.
		anchor := button
		if disabled {
			anchor = slot
		}
		t.TooltipWithOptions(ctx, anchor, tip, u.TooltipOptions{Side: n.AnchorBottom, HoverDelay: 300 * time.Millisecond})
	})
	return clicked
}

func (d *desktop) sidebar(ctx *n.Context) {
	ctx.After(time.Minute - time.Duration(ctx.Now().UnixNano())%time.Minute)
	t, tr := d.theme, d.tr
	root := n.Column(ctx).Fill()
	d.sidebarChatActions.root = root.Bounds()
	root.Children(func() {
		sidebarHeaderSpace(ctx)
		n.Column(ctx).Padding(0, 8, 8, 8).FillWidth().Children(func() {
			if t.SidebarMenuButton(ctx, tr.NavigationSearch(), false, false, func() {
				n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16)
				n.Text(ctx, tr.NavigationSearch()).Grow(1)
				if keys := shortcuts.FormatCommand(shortcuts.QuickOpen, shortcuts.Current(), d.keymap.overrides); keys != "" {
					t.Kbd(ctx, keys, false)
				}
			}).Clicked() {
				d.openQuickOpen()
			}
			session := d.presentedChatView()
			busy := session == nil || d.worktreeBlocked(session.WorktreeID)
			// Moving to another Chat, or a draft to another Worktree, only
			// ignores clicks: dimming the row for that moment would flash it.
			navigating := d.sidebarNavigating || len(d.movingChatWorktrees) != 0
			n.Row(ctx.Key("new-resources")).FillWidth().Gap(2).AlignItems(n.Center).Children(func() {
				if t.SidebarMenuButton(ctx, tr.TabsNewChat(), false, busy || !d.worktreeAvailable(d.newChatWorktree(session.WorktreeID)), func() {
					n.Icon(ctx, icons.Get("Chat01Icon", false)).Size(16, 16)
					n.Text(ctx, tr.TabsNewChat()).Grow(1).MinWidth(0).SingleLine()
				}).Width(0).Grow(1).MinWidth(0).Clicked() && !navigating {
					d.createChat()
				}
				blocked := ""
				if session != nil && d.newTerminalWorktree() == "" {
					if _, w := d.worktreeByID(session.WorktreeID); w != nil && w.Availability != "available" {
						blocked = d.worktreeUnavailableReason(*w)
					}
				}
				if d.sidebarCreateButton(ctx, tr.TabsNewTerminal(), "ComputerTerminal01Icon", shortcuts.NewTerminal, busy || !d.canCreateTerminal(), blocked) && !navigating {
					d.openExpanded(d.createTerminalAt(c.TerminalCwd{Kind: "worktree"}))
				}
				if d.sidebarCreateButton(ctx, tr.TabsNewBrowser(), "Globe02Icon", shortcuts.NewBrowser, busy || !d.browser.available, "") && !navigating {
					d.openExpanded(d.createBrowserAt(blankBrowserPage))
				}
			})
			if t.SidebarMenuButton(ctx, tr.SettingsSectionsPlugins(), false, false, func() {
				n.Icon(ctx, icons.Get("PuzzleIcon", false)).Size(16, 16)
				n.Text(ctx, tr.SettingsSectionsPlugins()).Grow(1).MinWidth(0).SingleLine()
			}).Clicked() {
				d.selectSettingsSection("plugins", "")
				d.showSettings(ctx)
			}
		})
		scroll := n.Scroll(ctx).Grow(1).MinHeight(0).FillWidth().Scrollbars(ctx.Preferences().ScrollbarMode != n.ScrollbarDefault).TrackScroll(&d.sidebarChats.scroll)
		d.sidebarChats.viewport = scroll.Bounds()
		d.sidebarChats.beginSidebarFrame()
		scroll.Children(func() {
			n.Column(ctx).Padding(8).FillWidth().Children(func() {
				d.projectRows(ctx)
			})
		})
		d.sidebarChats.restoreSidebarAnchor(ctx)
		n.Column(ctx).Padding(8).Gap(8).FillWidth().Shrink(0).Children(func() {
			d.providerUpdatesNotice(ctx)
			// The update pill lies on the Settings row, so the row keeps its full
			// width and hover fill whether an update waits or not.
			n.Box(ctx.Key("settings-row")).FillWidth().Height(32).Children(func() {
				if t.SidebarMenuButton(ctx, tr.NavigationSettings(), false, false, func() {
					n.Icon(ctx, icons.Get("Settings02Icon", false)).Size(16, 16).Shrink(0)
					n.Text(ctx, tr.NavigationSettings()).MinWidth(0).SingleLine()
				}).Clicked() {
					d.showSettings(ctx)
				}
				n.Row(ctx).Absolute().Right(5).Top(0).Height(32).AlignItems(n.Center).Children(func() {
					d.applicationUpdateButton(ctx)
				})
			})
		})
	})
}

// windowStartInset is how far the window controls and the Sidebar toggle reach
// into the start of the content panel's header while navigation is collapsed.
func (d *desktop) windowStartInset(ctx *n.Context) float32 {
	switch {
	case d.layout.Open, hasWindowTitleBar:
		return 0
	case d.window != nil && d.window.IsFullScreen():
		return 40
	}
	return u.WindowButtonsEnd(ctx) + 24
}

// headerStartSpace keeps width clear at the start of a Tab header.
func headerStartSpace(width float32) func(*n.Context) {
	if width <= 0 {
		return nil
	}
	return func(ctx *n.Context) {
		n.Box(ctx).Width(width).Height(u.MorphingTabsHeaderHeight).Shrink(0).AccessHidden(true)
	}
}

// viewTabs is the Tab rail of one view. It remembers the panel the view showed
// last, so views never share one.
type viewTabs struct {
	rail           u.MorphingTabsView
	worktree, view string
}

// presentViewTabs returns the rail of the view being built.
func (d *desktop) presentViewTabs(session *c.ChatView) *viewTabs {
	tabs := d.tabs[session.ViewIdentity()]
	if tabs == nil {
		tabs = &viewTabs{}
		d.tabs[session.ViewIdentity()] = tabs
	}
	// A blank view takes its first Chat's ID and stays the same view.
	tabs.worktree, tabs.view = session.WorktreeID, session.ViewID
	if d.presentedTabs != tabs {
		if d.presentedTabs != nil {
			d.presentedTabs.rail.Unmount(nil)
		}
		// The Sidebar led here; its sheet would cover the view.
		d.shell.CloseSheet()
		d.presentedTabs = tabs
	}
	return tabs
}

// releaseViewTabs forgets the rails of a Worktree's view that ended, or of all
// its views when view is empty.
func (d *desktop) releaseViewTabs(worktree, view string) {
	maps.DeleteFunc(d.tabs, func(_ string, tabs *viewTabs) bool {
		return tabs.worktree == worktree && (view == "" || tabs.view == view)
	})
}

// chatViewContent shows the presented view's Tabs.
func (d *desktop) chatViewContent(ctx *n.Context) {
	// A Chat needs no Project, so this only shows when Runtime could not open
	// a page for one.
	if d.data.Application.CurrentView == "standalone-chat" || d.data.Session == nil {
		hint := d.tr.ChatLandingNoProject()
		if len(d.namedProjects()) > 0 {
			hint = d.tr.ChatLandingChooseProject()
		}
		n.Column(ctx).Fill().Children(func() {
			d.chatLandingPlaceholder(ctx, hint)
			n.Box(ctx).Key("empty-worktree-header-drag").Absolute().Left(0).Right(0).Top(0).Height(36).DragWindow()
		})
		return
	}
	d.mergeCurrentFileDrafts(d.data.Session)
	session := d.presentedChatView()
	rail := d.presentViewTabs(session)
	// A new worktree's rail is genuinely empty. Never fabricate resources to
	// make an unimplemented feature look connected, or overwrite restored tabs.
	chatTabID := viewOwningChatTab(session)
	items := make([]u.MorphingTabsItem, 0, len(session.Tabs)+1)
	// The draft's page keeps a Tab for its new-chat page while other Tabs
	// are open, so the page can be shown again. The page loads by being shown,
	// so it has its Tab before it is ready.
	var landingTabID string
	l := d.chat.landing[session.WorktreeID]
	ready := l != nil && l.ready()
	if session.IsBlankView() && len(viewMainTabs(session)) > 0 && (ready || d.chatLandingVisible(session)) {
		thread := ""
		landingTabID = chatLandingTabPrefix
		if ready {
			landingTabID, thread = l.tab.ID, l.tab.ThreadID
		}
		items = append(items, u.MorphingTabsItem{
			MorphingTab:     u.MorphingTab{ID: landingTabID, Label: d.tr.TabsNewChat(), Fixed: true, Unclosable: true},
			NoTooltip:       true,
			ContentIdentity: thread,
			Icon:            func(ctx *n.Context) { n.Icon(ctx, icons.Get("Chat01Icon", false)).Size(16, 16) },
			Content:         func(ctx *n.Context) { d.chatLandingContent(ctx, session.WorktreeID) },
		})
	}
	for _, tab := range viewMainTabs(session) {
		item := d.viewResourceTab(session.WorktreeID, tab)
		if chat, ok := tab.(*c.ChatTab); ok {
			if view := d.chat.views[chat.ThreadID]; view != nil && view.snapshot != nil {
				item.Label = view.snapshot.Thread.Title
			}
			if item.Label == c.DefaultChatTitle {
				item.Label = d.tr.TabsNewChat()
			}
			item.Disabled = false
			item.Fixed = item.ID == chatTabID
			// A Chat's own view always shows the Chat; it leaves by archiving.
			item.Unclosable = true
			item.KeepPreviousPanel = true
			item.ContentIdentity = chat.ThreadID
			// A Chat's title is its first message, often far too long to repeat.
			item.NoTooltip = true
			item.Content = func(ctx *n.Context) { d.chatContent(ctx, chat) }
			item.Icon = func(ctx *n.Context) { d.chatTabIcon(ctx, chat) }
			item.StyleLabel = func(label n.Element) {
				// Optically align the title glyphs with the centered provider icon.
				label.Translate(0, -.07*d.theme.UIFontSize)
			}
		}
		if terminal, ok := tab.(*c.TerminalTab); ok && item.ID == chatTabID && !item.Disabled {
			// An agent Terminal's own view presents it as its Chat: first,
			// fixed in place, titled without a tooltip or activity ring. It
			// closes from its Sidebar row, which confirms running processes.
			item.Fixed = true
			item.Unclosable = true
			item.NoTooltip = true
			item.Icon = func(ctx *n.Context) { d.terminalAgentTabMark(ctx, terminal) }
			item.StyleLabel = func(label n.Element) {
				label.Translate(0, -.07*d.theme.UIFontSize)
			}
		}
		items = append(items, item)
	}
	activeTab := mainViewActiveTab(session)
	singleTitleID := chatTabID
	var emptyContentIdentity string
	if d.chatLandingVisible(session) {
		// No Tab is selected while the new-chat page covers the main area,
		// except the page's own.
		activeTab = nil
		if landingTabID != "" {
			activeTab = &landingTabID
		}
		singleTitleID = ""
		if landing := d.chat.landing[session.WorktreeID]; landing != nil && landing.ready() {
			emptyContentIdentity = landing.tab.ThreadID
		}
	}
	d.theme.MorphingTabs(ctx, &rail.rail, u.MorphingTabsOptions{Items: items, Value: activeTab, SingleTitleID: singleTitleID, AriaLabel: d.tr.ViewTabs(), CloseLabel: func(title string) string {
		return d.tr.ViewCloseTab() + " · " + title
	}, StartContent: headerStartSpace(d.windowStartInset(ctx)), EndContent: func(ctx *n.Context, budget float32) {
		d.chatToolbar(ctx, budget, session)
	},
		Callbacks: u.MorphingTabsCallbacks{
			OnValueChange: func(id string) {
				if id == landingTabID {
					d.showChatLanding()
					return
				}
				d.activateChatTab(id)
			},
			OnClose: d.closeChatTab,
			OnOrderChange: func(ids []string, moved string) {
				if d.worktreeBusy(session.WorktreeID) {
					return
				}
				requested := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == landingTabID })
				if moved == landingTabID {
					return
				}
				d.changeChatView(session.WorktreeID, func(current *c.ChatView) (*c.ChatView, error) {
					return reorderMainViewTabs(current, requested, moved)
				})
			},
		},
		// The worktree panel already clips its corners. A radius here would
		// cut a notch where the rail meets the tools sidebar.
		EmptyContentIdentity: emptyContentIdentity,
		EmptyContent: func(ctx *n.Context) {
			d.chatLandingContent(ctx, session.WorktreeID)
		},
	})
}

// The focused main group keeps its selection while a sidebar resource owns focus.
func mainViewActiveTab(session *c.ChatView) *string {
	if session == nil {
		return nil
	}
	if session.ActiveTabID != nil && containsTool(session.Sidebar.TabIDs, *session.ActiveTabID) {
		for _, group := range session.TabGroups {
			if group.ID == session.FocusedGroupID {
				return group.ActiveTabID
			}
		}
		return nil
	}
	return session.ActiveTabID
}

// viewOwningChatTab returns the Tab a view exists to show: its Chat's, or
// its agent Terminal session's.
func viewOwningChatTab(session *c.ChatView) string {
	terminalID, terminalView := session.TerminalViewTab()
	for _, tab := range session.Tabs {
		if chat, ok := tab.(*c.ChatTab); ok && chat.ThreadID == session.ViewID {
			return chat.ID
		}
		if terminal, ok := tab.(*c.TerminalTab); ok && terminalView && terminal.ID == terminalID {
			return terminal.ID
		}
	}
	return ""
}

func reorderMainViewTabs(session *c.ChatView, requested []string, moved string) (*c.ChatView, error) {
	chatID := viewOwningChatTab(session)
	if moved == chatID {
		return session, nil
	}
	for _, group := range session.TabGroups {
		if !slices.Contains(group.TabIDs, moved) {
			continue
		}
		order := rebaseTabOrder(group.TabIDs, requested)
		if index := slices.Index(order, chatID); index > 0 {
			copy(order[1:index+1], order[:index])
			order[0] = chatID
		}
		return core.ReorderViewGroupTabs(session, group.ID, order, moved)
	}
	return session, nil
}

// Group membership and order are persisted independently of resource storage.
func viewMainTabs(session *c.ChatView) []c.ViewTab {
	byID := make(map[string]c.ViewTab, len(session.Tabs))
	for _, tab := range session.Tabs {
		byID[tab.TabIdentity().ID] = tab
	}
	tabs := make([]c.ViewTab, 0, len(session.Tabs))
	for _, group := range session.TabGroups {
		for _, id := range group.TabIDs {
			if tab := byID[id]; tab != nil {
				tabs = append(tabs, tab)
			}
		}
	}
	// Old sessions can restore the owning Chat after a resource. Keep the
	// remaining tabs in their stored relative order across all groups.
	chatID := viewOwningChatTab(session)
	if index := slices.IndexFunc(tabs, func(tab c.ViewTab) bool { return tab.TabIdentity().ID == chatID }); index > 0 {
		chat := tabs[index]
		copy(tabs[1:index+1], tabs[:index])
		tabs[0] = chat
	}
	return tabs
}

func (d *desktop) viewResourceTab(worktree string, tab c.ViewTab) u.MorphingTabsItem {
	id := tab.TabIdentity()
	item := u.MorphingTabsItem{MorphingTab: u.MorphingTab{ID: id.ID, Label: id.Title, Disabled: true, Unclosable: true}}
	if agent, ok := tab.(*c.SubagentTab); ok {
		item.Disabled, item.Unclosable = false, false
		item.Content = func(ctx *n.Context) { d.agentContent(ctx, agent) }
		item.Icon = func(ctx *n.Context) { n.Icon(ctx, icons.Get("BotIcon", false)).Size(16, 16) }
		if agent.AgentID == "" {
			item.Label = d.tr.ChatAgentsTitle()
		}
	}
	if side, ok := tab.(*c.SideChatTab); ok {
		item.Disabled, item.Unclosable = false, false
		item.Label = d.tr.ChatSideListTitle()
		if d.sideChatTabUnread(side) {
			item.UnsavedDescription = d.tr.ChatSideUnread()
		}
		item.Content = func(ctx *n.Context) { d.sideChatContent(ctx, side) }
		item.Icon = func(ctx *n.Context) { n.Icon(ctx, icons.Get("BubbleChatQuestionIcon", false)).Size(16, 16) }
	}
	if paste, ok := tab.(*c.PastedTextTab); ok {
		item.Disabled, item.Unclosable = false, false
		item.Label = d.pastedTextTitle()
		item.Content = func(ctx *n.Context) { d.pastedTextEditor(ctx, paste) }
		item.Icon = func(ctx *n.Context) { fileicons.Draw(ctx, "text.txt", d.theme.Tokens.Dark) }
	}
	if file, ok := tab.(*c.FileTab); ok {
		item.Disabled = false
		item.Unclosable = false
		item.Content = func(ctx *n.Context) { d.fileContent(ctx, file) }
		item.Icon = func(ctx *n.Context) { fileicons.Draw(ctx, file.RelativePath, d.theme.Tokens.Dark) }
		if d.fileHasDraft(file) {
			item.UnsavedDescription = d.tr.TabSwitcherUnsaved()
		}
	}
	if diff, ok := tab.(*c.GitDiffTab); ok && id.Status == "ready" {
		item.Disabled, item.Unclosable = false, false
		item.Label = d.sourceDiffTitle(diff)
		item.Content = func(ctx *n.Context) { d.sourceDiff(ctx, diff) }
		item.Icon = func(ctx *n.Context) { n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(16, 16) }
	}
	if simulator, ok := tab.(*c.SimulatorTab); ok && runtime.GOOS == "darwin" {
		item.Disabled, item.Unclosable = false, false
		item.Label = d.tr.SimulatorTitle()
		item.Icon = func(ctx *n.Context) { n.Icon(ctx, icons.Get("AppleIcon", false)).Size(16, 16) }
		item.Content = func(ctx *n.Context) { d.simulatorContent(ctx, simulator) }
		// A recording marks its tab as a draft does, in the recording's red.
		if state := d.simulators[simulator.ID]; state != nil && len(state.recording) > 0 {
			item.UnsavedDescription, item.UnsavedColor = d.tr.SimulatorRecording(), "destructive"
		}
	}
	if browser, ok := tab.(*c.BrowserTab); ok {
		item.Disabled, item.Unclosable = false, false
		if page := d.browser.pages[browserKey{browser.WorktreeID, browser.ID}]; page != nil {
			item.Label = page.tab.Title
		}
		if item.Label == "New Browser" {
			item.Label = d.tr.TabsNewBrowser()
		}
		item.Content = func(ctx *n.Context) { d.browserContent(ctx, browser) }
		item.Icon = func(ctx *n.Context) {
			if page := d.browser.pages[browserKey{browser.WorktreeID, browser.ID}]; page != nil && page.icon != nil {
				n.Image(ctx, page.icon).Size(16, 16).Radius(u.RadiusXS)
			} else {
				n.Icon(ctx, icons.Get("Globe02Icon", false)).Size(16, 16)
			}
		}
	}
	if terminal, ok := tab.(*c.TerminalTab); ok && (d.terminalWorktreeAvailable(worktree) || d.terminalWorktreeAvailable(terminal.RunsIn(worktree))) {
		item.Disabled, item.Unclosable = false, false
		item.Label = d.terminalDisplayTitle(terminal)
		// A Terminal that came with the draft from another Worktree keeps
		// running there. One from the page of a Chat without a Project started
		// before the Chat had its folder, which needs no notice.
		runs := terminal.RunsIn(worktree)
		item.Content = func(ctx *n.Context) {
			if runs == worktree || runs == c.HomeWorktreeID && d.isStandaloneWorktree(worktree) {
				d.terminalContent(ctx, runs, terminal)
				return
			}
			n.Column(ctx).Fill().MinHeight(0).Children(func() {
				d.terminalElsewhereNotice(ctx, runs, terminal)
				n.Box(ctx).Grow(1).MinHeight(0).FillWidth().Children(func() { d.terminalContent(ctx, runs, terminal) })
			})
		}
		item.Icon = func(ctx *n.Context) { d.terminalAgentTabIcon(ctx, terminal) }
	}
	switch tab.(type) {
	case *c.FileTab, *c.GitDiffTab, *c.TerminalTab:
		if content := item.Content; content != nil && d.worktreeSSHProfile(worktree) != "" {
			// The notice comes and goes above content that keeps its place.
			item.Content = func(ctx *n.Context) {
				n.Column(ctx).Fill().MinWidth(0).MinHeight(0).Children(func() {
					d.sshHostNotice(ctx, worktree)
					n.Box(ctx.Key("content")).Grow(1).MinHeight(0).FillWidth().Children(func() { content(ctx) })
				})
			}
		}
	}
	return item
}

func (d *desktop) dialogs(ctx *n.Context) {
	d.theme.ContextMenuExit(ctx, &d.worktreeToolbarMenu)
	d.theme.ContextMenuExit(ctx, &d.rightSidebar.openMenu)
}

// projectAddDialogs add Projects, and folders to those there are.
func (d *desktop) projectAddDialogs(ctx *n.Context) {
	t, tr := d.theme, d.tr
	d.projectPalette(ctx)
	t.DialogContent(ctx, &d.confirmationState, &d.confirmation, u.DialogOptions{Title: tr.ProjectAddConfirmTitle(), Width: 448, HideCloseButton: true, AllowDismiss: func(u.DialogDismissReason) bool { return !d.projectAdding }}, func(n.Element) {
		t.DialogTitle(ctx, tr.ProjectAddConfirmTitle())
		t.DialogDescription(ctx, tr.ProjectAddConfirmDescription())
		if d.failure.Text != "" {
			d.failureNotice(ctx, tr.ErrorTitlesAddFolder(), d.failure)
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: d.projectAdding}).Clicked() {
				d.confirmation = false
				d.failure = i18n.UserMessage{}
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddInitialize(), Variant: u.ButtonSecondary, Disabled: d.projectAddBlocked()}).Clicked() {
				d.add(c.ProjectAddInput{Path: d.pendingPath, Mode: "initialize-git"})
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddOpenAsFolder(), Disabled: d.projectAddBlocked()}).Clicked() {
				d.add(c.ProjectAddInput{Path: d.pendingPath, Mode: "folder"})
			}
		})
	})
}

// applicationWorkPending protects Runtime ownership during shutdown and recovery.
func (d *desktop) applicationWorkPending() bool {
	return d.worktreeWriting || len(d.worktreeWrites) != 0 || d.nonWorktreeWorkPending()
}

func (d *desktop) nonWorktreeWorkPending() bool {
	return d.projectAdding || d.sidebarNavigating || d.runtimeRecovering || d.fileClose.pending ||
		d.settings.projects.busy || d.projectMenu.ordering ||
		d.worktreeRename.saving || d.terminalClose.inventoryBusy ||
		d.worktreeCreate != nil && d.worktreeCreate.busy ||
		d.worktreeRemoval != nil && d.worktreeRemoval.busy ||
		d.removal != nil && d.removal.busy ||
		d.projectRelink != nil && d.projectRelink.busy ||
		len(d.archived.pending) != 0 || len(d.settings.mcp.toggling) != 0
}
