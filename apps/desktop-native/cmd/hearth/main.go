// Command hearth is the native application, backed by a supervised Go Runtime.
package main

import (
	"context"
	"encoding/json"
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
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

type desktop struct {
	providerHistoryDialog           nativeProviderHistoryDialog
	browser                         browserWorkspace
	fileClose                       fileCloseState
	workspaceWrites                 []workspaceWrite
	workspaceWriting                bool
	runtimeRecoveryPending          bool
	explorer                        explorerState
	sourceControl                   sourceControlState
	terminals                       map[string]*desktopTerminal
	terminalClose                   terminalCloseState
	terminalLink                    *c.NativeTerminalLink
	sidebarTerminal                 *c.NativeTerminalTarget
	terminalLinkGeneration          uint64
	terminalShutdownStarted         bool
	terminalShutdownDone            bool
	updates                         desktopApplicationUpdates
	power                           desktopPower
	sampleScreenColor               func(func(string, error))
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
	sidebarChats                    sidebarChatState
	quickOpen                       quickOpenState
	sidebarProviders                sidebarProviderUpdatesState
	providerUsage                   providerUsageView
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
	palette, confirmation, busy     bool
	paletteState, confirmationState u.DialogState
	projectCommands                 u.CommandState
	projectAdd                      *projectAddState
	query, pendingPath, failure     string
	external                        externalApplicationState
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
	client, err := runtimeclient.StartSupervisedWithMcpHost(*runtimePath, platform.NewMcpVault(*root, mygo.Shell.OpenExternal), "--data-root", *root, "--work-root", *workRoot)
	if err != nil {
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
			d.providerUsage.loaded, d.providerUsage.lastOpenRefresh, d.providerUsage.values = false, time.Time{}, nil
			d.settings.providers.accounts.values, d.settings.providers.accounts.err = nil, nil
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	})()
	mygo.App.WhenReady(func() {
		d.window = mygo.NewWindow(mygo.WindowOptions{Title: "Hearth", Width: 1100, Height: 780, MinWidth: 840, MinHeight: 620, TitleBarStyle: mygo.TitleBarHiddenInset, TrafficLightPosition: &mygo.Point{X: 16, Y: 19}, Content: n.View(d.render)})
		d.mountBrowser(filepath.Join(*root, "browser"))
		d.mountHostActivity(*root)
		d.mountApplicationUpdates(*root)
		d.applyPreferences()
		d.installFileMenu()
		d.installSettingsValidationMenu()
		d.window.OnBlur(func() {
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
		d.window.OnClose(func(e *mygo.CloseEvent) {
			if d.busy || d.sidebarProviders.updating || d.workspaceWriting || d.explorer.autoSave.busy || len(d.explorer.mutations) > 0 || d.flushFilesBeforeClose() || d.inspectFilesBeforeClose() || d.flushChatsBeforeClose() {
				e.PreventDefault()
				if !d.chat.closing && d.updates.owner != nil {
					d.updates.requested = false
					d.updates.owner.AbortInstall(nil)
				}
				return
			}
			if d.flushBrowserBeforeClose() || !d.finishTerminalsBeforeClose() {
				e.PreventDefault()
				if d.workspaceWriting {
					d.retryBrowserWindowClose()
				}
				return
			}
			if !d.drainBrowser() {
				e.PreventDefault()
				if d.workspaceWriting {
					d.retryBrowserWindowClose()
				}
				return
			}
			for _, view := range d.terminals {
				if view.window != nil {
					view.window.Close()
				}
			}
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Print(err)
	}
	client.Close()
	// CEF tears down process-wide resources on its initialization thread.
	// The window close callback only drains guests while AppKit still runs.
	if d.browser.engine != nil {
		d.browser.engine.Shutdown()
	}
}

func (d *desktop) complete(fn func() (*app.ActivatedProjects, error)) {
	if d.busy {
		return
	}
	d.busy = true
	d.failure = ""
	go func() {
		data, err := fn()
		mygo.RunOnMain(func() {
			selecting := d.sidebarNavigating
			d.busy, d.sidebarNavigating = false, false
			if err != nil {
				if selecting {
					d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.project"), u.ToastOptions{})
				} else {
					d.failure = err.Error()
				}
			} else if data != nil {
				d.data = data
				d.updateSSHAuthenticationScope()
			}
			if target := d.terminalLink; target != nil && selecting {
				d.terminalLink = nil
				if err == nil && d.data != nil && d.data.Session != nil && d.data.Session.WorkspaceID == target.WorkspaceID {
					d.openTerminalWorkspaceTarget(*target)
				}
			}
			if target := d.sidebarTerminal; target != nil && selecting {
				d.sidebarTerminal = nil
				if err == nil && d.terminalTab(target.WorkspaceID, target.TabID) != nil &&
					d.data.Session != nil && d.data.Session.WorkspaceID == target.WorkspaceID {
					d.activateSidebarTerminal(target.TabID)
				}
			}
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) add(path, mode string) {
	if d.busy {
		return
	}
	d.busy = true
	d.failure = ""
	go func() {
		result, data, err := d.owner.Add(context.Background(), c.ProjectAddInput{Path: path, Mode: mode})
		mygo.RunOnMain(func() {
			d.busy = false
			if err != nil {
				d.failure = err.Error()
			} else if result.Status == "confirmation-required" {
				d.pendingPath = result.Path
				d.confirmation = true
			} else {
				d.data = data
				d.updateSSHAuthenticationScope()
				d.palette = false
				d.confirmation = false
				d.pendingPath = ""
			}
			d.window.Invalidate()
		})
	}()
}
func (d *desktop) choose() {
	if d.busy {
		return
	}
	d.busy = true
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: d.tr.ProjectAddSelectDirectory(), Directory: true})
		mygo.RunOnMain(func() {
			d.busy = false
			if err != nil {
				d.failure = err.Error()
			} else if len(paths) > 0 {
				d.add(paths[0], "detect")
			}
			d.window.Invalidate()
		})
	}()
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
	if d.runtimeRecoveryPending && !d.busy && !d.workspaceWriting && !d.explorer.autoSave.busy {
		d.runtimeRecoveryPending = false
		d.recoverWorkspaceRuntime()
	}
	if !d.busy && d.notifications.pendingThread != "" {
		id := d.notifications.pendingThread
		d.notifications.pendingThread = ""
		d.openNotificationChat(id)
	}
	d.clearVisibleChatNotifications()
	d.applyPreferences()
	t, tr := d.theme, d.tr
	t.Apply(ctx)
	t.InputObserver = d.power.observeActivity
	t.TransientOverlayProvider(ctx, func() {
		if !d.quickOpen.open && !d.palette && ctx.Shortcut(n.Super, n.KeyP) {
			d.openQuickOpen()
		}
		toggleSidebar := d.quickOpen.toggleSidebar
		d.quickOpen.toggleSidebar = false
		workbenchVisible := !d.settings.open
		n.Box(ctx).Key("retained-workbench").Fill().Hidden(d.settings.open).Children(func() {
			t.Workbench(ctx, &d.shell, u.WorkbenchOptions{Layout: d.layout, Translate: tr, ToolsVisible: d.explorerVisible(), ToolsWidth: d.explorerWidth(), Mac: true, FullScreen: d.window != nil && d.window.IsFullScreen(), ToggleRequested: toggleSidebar || !d.settings.open && !d.palette && !d.quickOpen.open && ctx.Shortcut(n.Super, n.KeyB)}, u.WorkbenchSlots{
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
		})
		n.Box(ctx).Key("retained-settings").Absolute().Fill().Hidden(!d.settings.open).Children(func() {
			if d.preferences != nil {
				d.settingsPage(ctx)
			}
		})
		d.explorerDialogs(ctx)
		d.fileCloseDialog(ctx)
		d.terminalCloseDialog(ctx)
		d.sshAuthenticationDialog(ctx)
		d.updateFileAutoSave()
		if workbenchVisible && !d.settings.open && d.settings.returnFocus {
			d.settings.focus.Restore(ctx)
			d.settings.returnFocus = false
		}
		if d.preferences != nil && !d.palette && ctx.Shortcut(n.Super, n.KeyComma) {
			if d.settings.open {
				d.closeSettings(ctx)
			} else {
				d.showSettings(ctx)
			}
		}
		d.quickOpenDialog(ctx)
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
				}}).Grow(1).MinWidth(0).Radius(8).FontWeight(400).Justify(n.Start).Clicked() {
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
	session := d.data.Session
	d.mergeCurrentFileDrafts(session)
	rail := d.tabs[session.WorkspaceID]
	if rail == nil {
		rail = &u.MorphingTabsView{}
		d.tabs[session.WorkspaceID] = rail
	}
	// A new workspace's rail is genuinely empty. Never fabricate resources to
	// make an unimplemented feature look connected, or overwrite restored tabs.
	items := make([]u.MorphingTabsItem, 0, len(session.Tabs))
	for _, tab := range session.Tabs {
		id := tab.TabIdentity()
		if containsTool(session.Sidebar.TabIDs, id.ID) {
			continue
		}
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
	d.theme.MorphingTabs(ctx, rail, u.MorphingTabsOptions{Items: items, Value: mainWorkspaceActiveTab(session), AriaLabel: d.tr.WorkspaceTabs(), StartContent: startContent, EndContent: d.explorerToggle,
		Callbacks: u.MorphingTabsCallbacks{OnValueChange: func(id string) { d.activateChatTab(id) }, OnClose: func(id string) { d.closeChatTab(id) }},
		TabEndContent: func(ctx *n.Context) {
			trigger := d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.WorkspaceCreateResource(), Variant: u.ButtonGhost, Size: "icon-sm", Disabled: d.busy, Children: func() { n.Icon(ctx, icons.Get("Add01Icon", false)).Size(16, 16) }})
			d.createResourceMenu(ctx, trigger, session)
		},
		StyleRoot: func(e n.Element) { e.Radius(18) },
		EmptyContent: func(ctx *n.Context) {
			d.theme.WorkspaceEmpty(ctx, &d.logo, u.WorkspaceEmptyOptions{Translate: d.tr, OnAddProject: d.openProject, ShowWorkspaceActions: true, CreateDisabled: d.busy, OnCreateChat: d.createChat, WorkspaceTitle: func() { d.workspaceTitle(ctx) }})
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
			if !d.canCreateTerminal() || !entry.TerminalLaunchable {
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

func (d *desktop) workspaceResourceTab(workspace string, tab c.WorkspaceTab) u.MorphingTabsItem {
	id := tab.TabIdentity()
	item := u.MorphingTabsItem{MorphingTab: u.MorphingTab{ID: id.ID, Label: id.Title, Disabled: true, Unclosable: true}}
	if file, ok := tab.(*c.FileTab); ok {
		item.Disabled = false
		item.Unclosable = false
		item.Content = func(ctx *n.Context) { d.fileContent(ctx, file) }
		item.Icon = func(ctx *n.Context) { fileicons.Draw(ctx, file.RelativePath, d.theme.Tokens.Dark) }
		if file.DirtyDraftContent != nil {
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
				n.Image(ctx, page.icon).Size(16, 16).Radius(4)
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
	t.DialogContent(ctx, &d.confirmationState, &d.confirmation, u.DialogOptions{Title: tr.ProjectAddConfirmTitle(), Width: 448, HideCloseButton: true, AllowDismiss: func(u.DialogDismissReason) bool { return !d.busy }}, func(n.Element) {
		t.DialogTitle(ctx, tr.ProjectAddConfirmTitle())
		t.DialogDescription(ctx, tr.ProjectAddConfirmDescription())
		if d.failure != "" {
			n.Text(ctx, d.failure).TextColor(t.Tokens.Color("destructive"))
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline, Disabled: d.busy}).Clicked() {
				d.confirmation = false
				d.failure = ""
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddInitialize(), Variant: u.ButtonSecondary, Disabled: d.busy}).Clicked() {
				d.add(d.pendingPath, "initialize-git")
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ProjectAddOpenAsFolder(), Disabled: d.busy}).Clicked() {
				d.add(d.pendingPath, "folder")
			}
		})
	})
}
