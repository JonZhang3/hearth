// Command hearth is the native application, backed by a supervised Go Runtime.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/fileicons"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/platform"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtimeclient"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"time"
)

type desktop struct {
	quitRequest                     *desktopQuitRequest
	closeOperations                 int
	providerHistoryDialog           nativeProviderHistoryDialog
	browser                         browserWorkspace
	fileClose                       fileCloseState
	queuedFileCloses                map[workspaceTabTarget]bool
	workspaceWrites                 []workspaceWrite
	workspaceWriting                bool
	workspaceToolsWidth             map[string]*int
	workspaceTabSelection           map[string]*string
	workspaceInFlight               map[string]bool
	otherWorkspaceWritesInFlight    int
	runtimeRecoveryPending          bool
	explorer                        explorerState
	sourceControl                   sourceControlState
	terminals                       map[string]*desktopTerminal
	appIcon                         applicationIcon
	terminalClose                   terminalCloseState
	terminalLink                    *c.NativeTerminalLink
	sidebarTerminal                 *c.NativeTerminalTarget
	terminalLinkGeneration          uint64
	terminalShutdownStarted         bool
	terminalShutdownDone            bool
	updates                         desktopApplicationUpdates
	power                           desktopPower
	notificationAudio               func([]byte, int) error
	preferences                     *app.PreferenceStore
	settings                        settingsView
	archived                        archivedSettings
	notifications                   notificationState
	toasts                          *u.ToastStore
	toaster                         u.ToasterState
	chat                            chatWorkspaceState
	sshAuth                         sshAuthenticationView
	sshProject                      *sshProjectState
	removal                         *projectRemovalState
	client                          *runtimeclient.Client
	projectMenu                     projectMenuState
	workspaceMenus                  map[string]*u.ContextMenuState
	workspaceRename                 workspaceRenameState
	workspaceRemoval                *sidebarWorkspaceRemoval
	workspaceCreate                 *sidebarWorkspaceCreate
	sidebarWorkspaceFocus           string
	sidebarNavigating               bool
	navigationID                    atomic.Uint64
	navigationFallback              *app.ActivatedProjects
	navigationReadVersion           uint64
	workspacePublicationVersion     uint64
	workspacePublications           map[string]workspacePublication
	retiredTerminalTabs             map[workspaceTabTarget]bool
	closingTerminals                map[workspaceTabTarget]bool
	terminatingTerminals            map[workspaceTabTarget]bool
	movingChatWorkspaces            map[string]bool
	closingChats                    map[workspaceTabTarget]bool
	runtimeRecovering               bool
	sidebarChats                    sidebarChatState
	quickOpen                       quickOpenState
	keymap                          shortcutState
	shortcutMenuItems               []*mygo.MenuItem
	sidebarProviders                sidebarProviderUpdatesState
	providerUsage                   providerUsageView
	resourceUsage                   resourceUsageView
	sidebarChatActions              sidebarChatActions
	scriptEditor                    *scriptEditorState
	sidebarState                    *c.SidebarState
	projectIcons                    map[string]*desktopProjectIcon
	projectRefreshing               bool
	projectCommandsView             projectCommandsView
	title                           workspaceTitleState
	window                          *mygo.Window
	owner                           *app.ProjectActivation
	data                            *app.ActivatedProjects
	theme                           *u.Theme
	tr                              i18n.Translator
	layout                          *app.ShellLayout
	shell                           u.WorkbenchState
	logo                            assets.LogoState
	tabs                            map[string]*u.MorphingTabsView
	collapsed                       map[string]bool
	collapsedWorkspaces             map[string]bool
	palette, confirmation           bool
	projectAdding                   bool
	paletteState, confirmationState u.DialogState
	projectCommands                 u.CommandState
	projectAdd                      *projectAddState
	query, pendingPath, failure     string
	external                        externalApplicationState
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

func runtimeStartupNotice(err error) (title, message string) {
	var failure *c.RuntimeError
	if !errors.As(err, &failure) || failure == nil {
		return "", ""
	}
	switch failure.Code {
	case "STORAGE_VERSION":
		return "Hearth could not open its data directory", "This database uses an unsupported version. Hearth kept the original files. Use --data-root with a new directory to start fresh."
	case "STORAGE_CORRUPT", "STORAGE_UNAVAILABLE":
		return "Hearth could not open its data directory", failure.Message
	case "RUNTIME_STARTUP_TIMEOUT":
		return "Hearth could not start its local Runtime", failure.Message
	default:
		return "", ""
	}
}

func main() {

	root := flag.String("data-root", "", "absolute native data directory")
	workRoot := flag.String("work-root", "", "absolute managed Workspace directory")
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
		data, work, err := defaultNativePaths()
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
	client, err := runtimeclient.StartSupervisedWithMcpHost(*runtimePath, platform.NewMcpVault(*root, mygo.Shell.OpenExternal), "--data-root", *root, "--work-root", *workRoot, "--desktop-pid", fmt.Sprint(os.Getpid()))
	if err != nil {
		if title, message := runtimeStartupNotice(err); title != "" {
			showStartupNotice(title, message, *root)
			return
		}
		log.Fatal(err)
	}
	defer client.Close()
	d := &desktop{client: client, owner: app.NewProjectActivation(client), theme: u.NewTheme(true, nil), tr: i18n.Translator{Locale: "zh-CN"}, tabs: map[string]*u.MorphingTabsView{}, collapsed: map[string]bool{}}
	d.preferences = app.OpenPreferences(filepath.Join(*root, "preferences.json"), func(err error) { log.Print(err) })
	for id := range d.preferences.Current.SidebarCollapsedProjects {
		d.collapsed[id] = true
	}
	d.collapsedWorkspaces = map[string]bool{}
	for id := range d.preferences.Current.SidebarCollapsedWorkspaces {
		d.collapsedWorkspaces[id] = true
	}
	if os.Getenv("HEARTH_RUN_WINDOW_TESTS") == "1" && os.Getenv("HEARTH_VALIDATE_SETTINGS") == "1" {
		d.settings.layoutEvidencePath = filepath.Join(*root, "validation-settings-layout.json")
	}
	d.toasts = u.NewToastStore(func() {
		mygo.RunOnMain(func() {
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	})
	defer d.toasts.Close()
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
	d.mountPower(*root)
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
			d.resetResourceUsage()
			d.providerUsage.loaded, d.providerUsage.lastOpenRefresh, d.providerUsage.values = false, time.Time{}, nil
			d.settings.providers.accounts.values, d.settings.providers.accounts.err = nil, nil
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	})()
	mygo.App.WhenReady(func() {
		d.window = mygo.NewWindow(mygo.WindowOptions{Title: "Hearth", ForceSRGB: runtime.GOOS == "darwin", Width: 1100, Height: 780, Maximized: true, MinWidth: 840, MinHeight: 620, TitleBarStyle: mygo.TitleBarHiddenInset, TrafficLightPosition: &mygo.Point{X: 16, Y: 19}, Content: n.View(d.render)})
		d.mountBrowser(filepath.Join(*root, "browser"))
		d.mountResourceUsage()
		d.mountHostActivity(*root)
		d.mountApplicationUpdates(*root)
		d.applyPreferences()
		d.installFileMenu()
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
		d.requestInitialNotificationPermission()
		d.refreshProjects()
		d.window.OnFocus(func() {
			d.refreshProjects()
			if v := d.explorer.views[d.explorer.activeWorkspace]; v != nil {
				d.scheduleExplorerGit(v)
			}
			if d.settings.open && d.settings.section == "notifications" {
				d.refreshNotificationPermission(false)
			}
		})
		d.window.OnClose(d.handleApplicationClose)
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
}

func (d *desktop) handleApplicationClose(e *mygo.CloseEvent) {
	if d.quitRequest == nil {
		d.quitRequest = &desktopQuitRequest{}
		if d.window != nil {
			d.window.Invalidate()
		}
	}
	if d.closeOperations > 0 || d.sourceControl.writes > 0 || d.resourceUsage.action.busy || d.explorer.autoSave.busy ||
		d.otherWorkspaceWritesInFlight > 0 || slices.ContainsFunc(d.workspaceWrites, func(write workspaceWrite) bool { return !write.browserSave }) ||
		len(d.explorer.mutations) > 0 || d.fileClose.open || d.fileClose.pending || d.fileClose.finishing || d.chat.closing || d.explorer.closing {
		e.PreventDefault()
		return
	}
	if d.flushFilesBeforeClose() || d.inspectFilesBeforeClose() || d.flushChatsBeforeClose() {
		e.PreventDefault()
		return
	}
	d.browser.quitRequested = true
	if d.flushBrowserBeforeClose() || !d.finishTerminalsBeforeClose() || !d.drainBrowser() {
		e.PreventDefault()
		return
	}
	for _, view := range d.terminals {
		if view.window != nil {
			view.window.Close()
		}
	}
	d.quitRequest.approved = true
}

// A request is also the identity of any continuation posted to the UI thread.
type desktopQuitRequest struct{ scheduled, approved bool }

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
		workspace := data.Session.WorkspaceID
		if latest := d.workspacePublications[workspace]; latest.version > 0 && latest.session == nil {
			if latest.version > d.navigationReadVersion {
				data = nil
			} else {
				// A fresh successful activation can reopen a previously removed Workspace.
				delete(d.workspacePublications, workspace)
			}
		}
	}
	if data != nil {
		data.Session = d.withoutRetiredTerminals(d.workspaceSessionAfterRead(data.Session, d.navigationReadVersion))
		d.navigationFallback = data
	}
	nav := &d.explorer.autoSave
	if nav.pendingNavigation != nil || nav.nextWorkspace != "" || nav.nextSidebarChat != nil || d.navigationFallback == nil {
		return false
	}
	next := d.navigationFallback
	d.navigationFallback = nil
	// Selection reads a project list too. Keep the current projection when
	// it already knows the target, since project edits can finish meanwhile.
	if d.data != nil && next.Session != nil && d.projectForWorkspace(next.Session.WorkspaceID) != nil {
		next.Projects = d.data.Projects
	}
	d.mergeCurrentFileDrafts(next.Session)
	d.data = next
	if next.Session != nil {
		d.recordWorkspacePublication(next.Session.WorkspaceID, next.Session)
	}
	d.updateSSHAuthenticationScope()
	return data != nil
}

func (d *desktop) workspaceUnavailable(id string) bool {
	if d.runtimeRecovering || d.movingChatWorkspaces[id] || d.fileClose.application && (d.fileClose.pending || d.fileClose.finishing || d.fileClose.open) || d.terminalShutdownStarted {
		return true
	}
	if state := d.workspaceRemoval; state != nil && state.busy && state.inspection != nil && state.workspace.ID == id {
		return true
	}
	if state := d.removal; state != nil && state.busy {
		return slices.ContainsFunc(state.project.Workspaces, func(workspace c.Workspace) bool { return workspace.ID == id })
	}
	return false
}

func (d *desktop) beginWorkspaceNavigation() func() bool {
	d.sidebarNavigating = true
	return d.newWorkspaceNavigationIntent()
}

func (d *desktop) newWorkspaceNavigationIntent() func() bool {
	d.navigationReadVersion = d.workspacePublicationVersion
	token := d.navigationID.Add(1)
	return func() bool { return d.navigationID.Load() == token }
}

func (d *desktop) clearDeferredWorkspaceNavigation() {
	nav := &d.explorer.autoSave
	nav.pendingNavigation, nav.nextWorkspace, nav.nextSidebarChat = nil, "", nil
	d.terminalLink, d.sidebarTerminal = nil, nil
	d.notifications.pendingChat = chatNotificationTarget{}
}

func (d *desktop) completeWorkspaceSelection(id string) {
	current := d.beginWorkspaceNavigation()
	link, terminal := d.terminalLink, d.sidebarTerminal
	d.terminalLink, d.sidebarTerminal = nil, nil
	var data *app.ActivatedProjects
	d.enqueueWorkspaceOperation(id, func(ctx context.Context) (*c.WorkspaceSession, error) {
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
			d.reportWorkspaceError(err, "userErrors.project")
		}
		if !d.applyNavigation(data) || err != nil || d.data.Session == nil {
			return
		}
		if link != nil && d.data.Session.WorkspaceID == link.WorkspaceID {
			d.openTerminalWorkspaceTarget(*link)
		}
		// The pending target may be any tab kind when the recent-tab switcher navigates.
		if terminal != nil && d.data.Session.WorkspaceID == terminal.WorkspaceID && workspaceHasTab(d.presentedWorkspaceSession(), terminal.TabID) {
			d.activateSidebarTerminal(terminal.TabID)
		}
	})
}

func (d *desktop) add(path, mode string) {
	if d.projectAddBlocked() {
		return
	}
	d.projectAdding = true
	d.failure = ""
	current := d.beginProjectNavigation()
	d.runCloseWork(func() {
		ctx := context.Background()
		result, data, err := d.owner.AddWhileCurrent(ctx, c.ProjectAddInput{Path: path, Mode: mode}, current)
		data = d.projectNavigationResult(ctx, current, data)
		mygo.RunOnMain(func() {
			d.projectAdding = false
			var project *c.ProjectWithWorkspaces
			if result != nil {
				project = result.Project
			}
			d.finishProjectNavigation(current, data, project)
			if err != nil {
				d.failure = err.Error()
			} else if result.Status == "confirmation-required" {
				d.pendingPath = result.Path
				d.confirmation = true
			} else {
				d.palette = false
				d.confirmation = false
				d.pendingPath = ""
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
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: d.tr.ProjectAddSelectDirectory(), Directory: true})
		mygo.RunOnMain(func() {
			d.projectAdding = false
			if err != nil {
				d.failure = err.Error()
			} else if len(paths) > 0 {
				d.add(paths[0], "detect")
			}
			d.window.Invalidate()
		})
	})
}
func workspaceName(w c.Workspace) string {
	if w.DisplayName != nil && *w.DisplayName != nil {
		return **w.DisplayName
	}
	if w.Branch != nil {
		return *w.Branch
	}
	return filepath.Base(w.Path)
}
func (d *desktop) render(ctx *n.Context) {
	d.processBrowserEvents()
	if d.runtimeRecoveryPending && !d.applicationWorkPending() && !d.explorer.autoSave.busy {
		d.runtimeRecoveryPending = false
		d.recoverWorkspaceRuntime()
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
		d.observeTabVisit()
		d.dispatchWindowShortcuts(ctx)
		toggleSidebar := d.quickOpen.toggleSidebar
		d.quickOpen.toggleSidebar = false
		workbenchVisible := !d.settings.open
		n.Box(ctx).Key("retained-workbench").Fill().Hidden(d.settings.open).ObserveInput(func(ev n.InputEvent) { d.tabSwitcherReleased(ev) }).Children(func() {
			t.Workbench(ctx, &d.shell, u.WorkbenchOptions{Layout: d.layout, Translate: tr, ToolsVisible: d.explorerVisible(), ToolsWidth: d.explorerWidth(), Mac: true, FullScreen: d.window != nil && d.window.IsFullScreen(), ToggleRequested: toggleSidebar}, u.WorkbenchSlots{
				Sidebar: func() { d.sidebar(ctx) }, Main: func(widths app.ShellWidths) { d.main(ctx, widths) }, Status: func() { d.workbenchStatus(ctx) },
			})
			d.dialogs(ctx)
			d.projectDialogs(ctx)
			d.workspaceRenameDialog(ctx)
			d.workspaceRemovalDialog(ctx)
			d.workspaceCreateDialog(ctx)
			d.sidebarChatDialogs(ctx)
			d.sidebarChatDepartureLayer(ctx)
			d.projectRemovalDialog(ctx)
			d.projectCommandsDialog(ctx)
			d.scriptDialog(ctx)
			d.sshProjectDialog(ctx)
			d.chatDialogs(ctx)
			d.renderProviderHistoryDialog(ctx.Key("provider-history"))
			d.chatContextDialog(ctx.Key("chat-context"))
		})
		n.Box(ctx).Key("retained-settings").Absolute().Fill().Hidden(!d.settings.open).Children(func() {
			if d.preferences != nil {
				d.settingsPage(ctx)
			}
		})
		d.explorerDialogs(ctx)
		if d.quitRequest != nil && !d.fileClose.open {
			n.Overlay(ctx, func() {
				t.Modal(n.Box(ctx).Absolute().Fill().Center()).Children(func() {
					n.Text(ctx, tr.CommonPleaseWait())
				})
			})
		}
		d.fileCloseDialog(ctx)
		d.terminalCloseDialog(ctx)
		d.sshAuthenticationDialog(ctx)
		d.updateFileAutoSave()
		if workbenchVisible && !d.settings.open && d.settings.returnFocus {
			d.settings.focus.Restore(ctx)
			d.settings.returnFocus = false
		}
		d.quickOpenDialog(ctx)
		d.tabSwitcherOverlay(ctx)
		t.Toaster(ctx, d.toasts, &d.toaster, u.ToasterOptions{Label: tr.SettingsSectionsNotifications(), CloseLabel: tr.CommonClose(), SafeTop: 52})
	})
}
func (d *desktop) sidebar(ctx *n.Context) {
	ctx.After(time.Minute - time.Duration(ctx.Now().UnixNano())%time.Minute)
	t, tr := d.theme, d.tr
	root := n.Column(ctx).Fill()
	d.sidebarChatActions.root = root.Bounds()
	root.Children(func() {
		n.Box(ctx).Height(52).Shrink(0).FillWidth().DragWindow()
		n.Column(ctx).Padding(0, 8, 8, 8).FillWidth().Children(func() {
			if t.SidebarMenuButton(ctx, tr.NavigationSearch(), false, false, func() {
				n.Icon(ctx, icons.Get("Search01Icon", false)).Size(16, 16)
				n.Text(ctx, tr.NavigationSearch()).Grow(1)
				t.Kbd(ctx, "⌘P", false)
			}).Clicked() {
				d.openQuickOpen()
			}
		})
		scroll := n.Scroll(ctx).Grow(1).MinHeight(0).FillWidth().Scrollbars(false).TrackScroll(&d.sidebarChats.scroll)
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
			n.Row(ctx).Gap(4).FillWidth().Children(func() {
				if t.Button(ctx, u.ButtonOptions{Label: tr.NavigationSettings(), Variant: u.ButtonGhost, Children: func() {
					n.Icon(ctx, icons.Get("Settings02Icon", false)).Size(16, 16)
					n.Text(ctx, tr.NavigationSettings())
				}}).Grow(1).MinWidth(0).Radius(u.RadiusMD).FontWeight(400).Justify(n.Start).Clicked() {
					d.showSettings(ctx)
				}
				d.applicationUpdateButton(ctx)
			})
		})
	})
}
func (d *desktop) workspaceContent(ctx *n.Context) {
	if d.data.Application.CurrentView == "standalone-chat" {
		t := d.theme
		n.Column(ctx).Fill().Padding(24).Center().Unselectable().Children(func() {
			t.Empty(ctx).Unselectable().Children(func() {
				t.EmptyHeader(ctx).Children(func() {
					t.EmptyMedia(ctx, true).Children(func() { n.Icon(ctx, icons.Get("Chat01Icon", false)).Size(16, 16) })
					t.EmptyTitle(ctx, d.tr.NavigationStandaloneChat())
					t.EmptyDescription(ctx, d.tr.WorkspaceStandaloneDescription())
				})
			})
		})
		return
	}

	if d.data.Session == nil {
		n.Column(ctx).Fill().Children(func() {
			d.theme.WorkspaceEmpty(ctx, &d.logo, u.WorkspaceEmptyOptions{Translate: d.tr, OnAddProject: d.openProject})
			n.Box(ctx).Key("empty-workspace-header-drag").Absolute().Left(0).Right(0).Top(0).Height(36).DragWindow()
		})
		return
	}
	d.mergeCurrentFileDrafts(d.data.Session)
	session := d.presentedWorkspaceSession()
	rail := d.tabs[session.WorkspaceID]
	if rail == nil {
		rail = &u.MorphingTabsView{}
		d.tabs[session.WorkspaceID] = rail
	}
	// A new workspace's rail is genuinely empty. Never fabricate resources to
	// make an unimplemented feature look connected, or overwrite restored tabs.
	items := make([]u.MorphingTabsItem, 0, len(session.Tabs))
	for _, tab := range workspaceMainTabs(session) {
		item := d.workspaceResourceTab(session.WorkspaceID, tab)
		if chat, ok := tab.(*c.ChatTab); ok {
			if view := d.chat.views[chat.ThreadID]; view != nil && view.snapshot != nil {
				item.Label = view.snapshot.Thread.Title
			}
			if item.Label == "New Chat" {
				item.Label = d.tr.TabsNewChat()
			}
			item.Disabled = false
			item.Unclosable = false
			item.KeepPreviousPanel = true
			item.Content = func(ctx *n.Context) { d.chatContent(ctx, chat) }
			item.Icon = func(ctx *n.Context) { d.chatTabStatusIcon(ctx, chat) }
		}
		items = append(items, item)
	}
	// Match the source's macTitlebarStartContentClass when navigation collapses,
	// keeping resource/tab controls clear of traffic lights and the Sidebar toggle.
	var startContent func(*n.Context)
	if runtime.GOOS == "darwin" && !d.layout.Open {
		startContent = func(ctx *n.Context) {
			width := float32(112)
			if d.window != nil && d.window.IsFullScreen() {
				width = 40
			}
			n.Box(ctx).Width(width).Height(36).Shrink(0).AccessHidden(true)
		}
	}
	d.theme.MorphingTabs(ctx, rail, u.MorphingTabsOptions{Items: items, Value: mainWorkspaceActiveTab(session), AriaLabel: d.tr.WorkspaceTabs(), StartContent: startContent, EndContent: func(ctx *n.Context, budget float32) {
		d.explorerToggle(ctx, budget, session)
	},
		Callbacks: u.MorphingTabsCallbacks{
			OnValueChange: d.activateChatTab,
			OnClose:       d.closeChatTab,
			OnOrderChange: func(ids []string, moved string) {
				if d.workspaceUnavailable(session.WorkspaceID) {
					return
				}
				requested := slices.Clone(ids)
				d.changeWorkspaceSession(session.WorkspaceID, func(current *c.WorkspaceSession) (*c.WorkspaceSession, error) {
					for _, group := range current.TabGroups {
						if slices.Contains(group.TabIDs, moved) {
							order := rebaseTabOrder(group.TabIDs, requested)
							return core.ReorderWorkspaceGroupTabs(current, group.ID, order, moved)
						}
					}
					return current, nil
				})
			},
		},
		TabEndContent: func(ctx *n.Context) {
			trigger := d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.WorkspaceCreateResource(), Variant: u.ButtonGhost, Size: "icon-sm", Children: func() { n.Icon(ctx, icons.Get("Add01Icon", false)).Size(16, 16) }})
			d.createResourceMenu(ctx, trigger, session)
		},
		// The workspace panel already clips its corners. A radius here would
		// cut a notch where the rail meets the tools sidebar.
		EmptyContent: func(ctx *n.Context) {
			d.theme.WorkspaceEmpty(ctx, &d.logo, u.WorkspaceEmptyOptions{Translate: d.tr, OnAddProject: d.openProject, ShowWorkspaceActions: true, OnCreateChat: d.createChat, WorkspaceTitle: func() { d.workspaceTitle(ctx) }})
		},
	})
}

// The ordinary Shell and Browser actions always use the sidebar. Only Chat
// and Provider Terminal take a main tab group as their destination.
func (d *desktop) createResourceMenu(ctx *n.Context, trigger n.Element, session *c.WorkspaceSession) {
	commands := map[string]func(){}
	itemsFor := func(groupID string) []u.ContextMenuAction {
		chatID := "chat:" + groupID
		commands[chatID] = func() { d.createChatInGroup(groupID) }
		items := []u.ContextMenuAction{{ID: chatID, Label: d.tr.TabsNewChat(), Icon: "Chat01Icon"}}
		for _, entry := range d.sidebarProviders.entries {
			if !d.canCreateTerminal() || !d.chatWorkspaceIsLocal(session.WorkspaceID) || !entry.TerminalLaunchable {
				continue
			}
			config := entry.Config
			id := fmt.Sprintf("provider:%d:%s%s", len(groupID), groupID, config.InstanceID)
			commands[id] = func() { d.createProviderTerminalInGroup(config.InstanceID, config.DisplayName, groupID) }
			items = append(items, u.ContextMenuAction{ID: id, Label: config.DisplayName, RenderIcon: func(ctx *n.Context) {
				assets.ProviderLogo(ctx, config.Kind, d.theme.Tokens.Dark).Size(16, 16)
			}})
		}
		if d.canBrowseProviderHistory(session) {
			id := "provider-history:" + groupID
			commands[id] = func() { d.openProviderHistory(groupID) }
			items = append(items, u.ContextMenuAction{}, u.ContextMenuAction{ID: id, Label: d.tr.ProviderHistoryOpenMenu(), Icon: "Chat01Icon"})
		}
		return items
	}
	actions := itemsFor(session.FocusedGroupID)
	for index, group := range session.TabGroups {
		if group.ID == session.FocusedGroupID {
			continue
		}
		label := fmt.Sprint(index + 1)
		if group.ActiveTabID != nil {
			for _, tab := range session.Tabs {
				if identity := tab.TabIdentity(); identity.ID == *group.ActiveTabID {
					title := d.workspaceResourceTab(session.WorkspaceID, tab).Label
					if title == "New Chat" {
						title = d.tr.TabsNewChat()
					}
					label = fmt.Sprintf("%d · %s", index+1, title)
					break
				}
			}
		}
		actions = append(actions, u.ContextMenuAction{
			ID: "group:" + group.ID, Label: label, Icon: "Folder01Icon", Children: itemsFor(group.ID),
		})
	}
	if run := commands[d.theme.ContextMenu(ctx, &d.chat.createMenu, trigger, actions)]; run != nil {
		run()
	}
}

// The focused main group keeps its selection while a sidebar resource owns focus.
func mainWorkspaceActiveTab(session *c.WorkspaceSession) *string {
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

// Group membership and order are persisted independently of resource storage.
func workspaceMainTabs(session *c.WorkspaceSession) []c.WorkspaceTab {
	byID := make(map[string]c.WorkspaceTab, len(session.Tabs))
	for _, tab := range session.Tabs {
		byID[tab.TabIdentity().ID] = tab
	}
	tabs := make([]c.WorkspaceTab, 0, len(session.Tabs))
	for _, group := range session.TabGroups {
		for _, id := range group.TabIDs {
			if tab := byID[id]; tab != nil {
				tabs = append(tabs, tab)
			}
		}
	}
	return tabs
}

func (d *desktop) workspaceResourceTab(workspace string, tab c.WorkspaceTab) u.MorphingTabsItem {
	id := tab.TabIdentity()
	item := u.MorphingTabsItem{MorphingTab: u.MorphingTab{ID: id.ID, Label: id.Title, Disabled: true, Unclosable: true}}
	if agent, ok := tab.(*c.SubagentTab); ok {
		item.Disabled, item.Unclosable = false, false
		item.Content = func(ctx *n.Context) { d.agentContent(ctx, agent) }
	}
	if paste, ok := tab.(*c.PastedTextTab); ok {
		item.Disabled, item.Unclosable = false, false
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
		item.Content = func(ctx *n.Context) { d.sourceDiff(ctx, diff) }
		item.Icon = func(ctx *n.Context) { n.Icon(ctx, icons.Get("GitBranchIcon", false)).Size(16, 16) }
	}
	if browser, ok := tab.(*c.BrowserTab); ok {
		item.Disabled, item.Unclosable = false, false
		if page := d.browser.pages[browserKey{browser.WorkspaceID, browser.ID}]; page != nil {
			item.Label = page.tab.Title
		}
		if item.Label == "New Browser" {
			item.Label = d.tr.TabsNewBrowser()
		}
		item.Content = func(ctx *n.Context) { d.browserContent(ctx, browser) }
		item.Icon = func(ctx *n.Context) {
			if page := d.browser.pages[browserKey{browser.WorkspaceID, browser.ID}]; page != nil && page.icon != nil {
				n.Image(ctx, page.icon).Size(16, 16).Radius(u.RadiusXS)
			} else {
				n.Icon(ctx, icons.Get("Globe02Icon", false)).Size(16, 16)
			}
		}
	}
	if terminal, ok := tab.(*c.TerminalTab); ok && d.terminalWorkspaceAvailable() {
		item.Disabled, item.Unclosable = false, false
		item.Label = d.terminalDisplayTitle(terminal)
		item.Content = func(ctx *n.Context) { d.terminalContent(ctx, workspace, terminal) }
		item.Icon = func(ctx *n.Context) { d.terminalAgentTabIcon(ctx, terminal) }
	}
	return item
}

func (d *desktop) dialogs(ctx *n.Context) {
	t, tr := d.theme, d.tr
	d.projectPalette(ctx)
	t.ContextMenuExit(ctx, &d.explorer.toolbarMenu)
	t.DialogContent(ctx, &d.confirmationState, &d.confirmation, u.DialogOptions{Title: tr.ProjectAddConfirmTitle(), Width: 448, HideCloseButton: true, AllowDismiss: func(u.DialogDismissReason) bool { return !d.projectAdding }}, func(n.Element) {
		t.DialogTitle(ctx, tr.ProjectAddConfirmTitle())
		t.DialogDescription(ctx, tr.ProjectAddConfirmDescription())
		if d.failure != "" {
			n.Text(ctx, d.failure).TextColor(t.Tokens.Color("destructive"))
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: d.projectAdding}).Clicked() {
				d.confirmation = false
				d.failure = ""
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddInitialize(), Variant: u.ButtonSecondary, Disabled: d.projectAddBlocked()}).Clicked() {
				d.add(d.pendingPath, "initialize-git")
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddOpenAsFolder(), Disabled: d.projectAddBlocked()}).Clicked() {
				d.add(d.pendingPath, "folder")
			}
		})
	})
}

// applicationWorkPending protects Runtime ownership during shutdown and recovery.
func (d *desktop) applicationWorkPending() bool {
	return d.workspaceWriting || len(d.workspaceWrites) != 0 || d.nonWorkspaceWorkPending()
}

func (d *desktop) nonWorkspaceWorkPending() bool {
	return d.projectAdding || d.sidebarNavigating || d.runtimeRecovering || d.fileClose.pending ||
		d.projectMenu.editBusy || d.projectMenu.ordering ||
		d.workspaceRename.saving || d.terminalClose.inventoryBusy ||
		d.workspaceCreate != nil && d.workspaceCreate.busy ||
		d.workspaceRemoval != nil && d.workspaceRemoval.busy ||
		d.removal != nil && d.removal.busy ||
		len(d.archived.pending) != 0 || len(d.settings.mcp.toggling) != 0
}
