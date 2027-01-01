package main

import (
	"context"
	"log"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/assets"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/platform"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	"github.com/JonZhang3/hearth/apps/runtime/runtimeclient"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// launchOptions are the folders and the Runtime this program was started with.
type launchOptions struct{ dataRoot, workRoot, runtime string }

// arguments start this program again, in the background or with its window.
func (l launchOptions) arguments(background bool) []string {
	arguments := []string{"--data-root", l.dataRoot, "--runtime", l.runtime}
	if l.workRoot != "" {
		arguments = append(arguments, "--work-root", l.workRoot)
	}
	if background {
		arguments = append(arguments, "--background")
	}
	return arguments
}

// runtimeOptions tell how to reach the Runtime, and how to start it.
func (l launchOptions) runtimeOptions() runtimeclient.Options {
	options := runtimeclient.Options{Executable: l.runtime, DataRoot: l.dataRoot, Version: mygo.App.Version()}
	if l.workRoot != "" {
		options.Arguments = append(options.Arguments, "--work-root", l.workRoot)
	}
	if developmentBuild == "1" {
		options.Arguments = append(options.Arguments, "--development")
	}
	return options
}

// runBackground shows a tray icon while the Runtime goes on without the window,
// and keeps the computer awake for its Chats. It ends with the Runtime, or when
// the window connects again. Started at login, the Runtime waits for work.
func runBackground(launch launchOptions, atLogin bool) {
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	preferences := app.OpenPreferences(launch.dataRoot, func(err error) { log.Print(err) })
	defer preferences.Close()
	client, err := runtimeclient.Watch(launch.runtimeOptions(), true)
	if err != nil {
		log.Printf("Connect to the Runtime in the background: %v", err)
		return
	}
	defer client.Detach()
	if client.Independent() {
		return // It needs no program that shows it.
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := client.SetKeepRunning(ctx, atLogin || preferences.Current.KeepRunning); err != nil {
		log.Printf("Keep the Runtime running: %v", err)
	}
	cancel()

	var power *app.PowerService
	lid := platform.NewLidInhibitor(func() { power.LidChanged() })
	power = app.NewPowerService(preferences.Current.Power, powerPlatform(), platform.NewSleepAssertion(), lid,
		func(c.PowerPreferences) error { return nil }, func() {})
	defer power.Close()

	mygo.App.WhenReady(func() {
		tr := i18n.Translator{Locale: app.ResolveLanguage(preferences.Current.Language, mygo.App.PreferredLanguages())}
		// Opening and stopping both end this program.
		open := sync.OnceFunc(func() { mygo.App.Relaunch(launch.arguments(false)...) })
		stop := sync.OnceFunc(func() {
			go func() {
				client.Close()
				mygo.App.Quit()
			}()
		})
		menu := func(chats []c.ChatSummary) *mygo.Menu { return backgroundMenu(tr, chats, open, stop) }
		tray, err := mygo.NewTray(mygo.TrayOptions{ID: "background", Icon: assets.TrayIcon, IconIsTemplate: true, ToolTip: mygo.App.Name(), Menu: menu(nil)})
		if err != nil {
			// The Runtime goes on; opening Hearth reaches it again.
			log.Printf("Show the tray icon: %v", err)
		}
		// Opening the app from the Dock or Finder activates this one.
		mygo.App.OnActivate(func(bool) { open() })
		_, stopObserving := client.ObserveLiveChats(func(chats []c.ChatSummary, failed bool) {
			power.SetWorkingCount(runtimeclient.WorkingChats(chats), failed)
			go mygo.RunOnMain(func() {
				if tray != nil {
					tray.SetMenu(menu(chats))
				}
			})
		})
		mygo.App.OnQuit(stopObserving)
		mygo.Power.OnResume(func() { go power.Reconcile() })
		if !atLogin && !preferences.Current.BackgroundNoticed {
			preferences.Update(func(p *app.Preferences) { p.BackgroundNoticed = true })
			showBackgroundNotice(tr, tray != nil)
		}
		go func() {
			<-client.Done()
			mygo.App.Quit()
		}()
	})
	if err := mygo.App.Run(); err != nil {
		log.Print(err)
	}
}

// backgroundMenu lists the Chats at work. A click on one opens Hearth.
func backgroundMenu(tr i18n.Translator, chats []c.ChatSummary, open, stop func()) *mygo.Menu {
	title := tr.TrayIdle()
	if len(chats) > 0 {
		title = tr.TrayRunning(len(chats))
	}
	items := []*mygo.MenuItem{{Label: title, Disabled: true}}
	for _, chat := range chats {
		item := &mygo.MenuItem{Label: chat.Title, Click: func(*mygo.MenuItem, *mygo.Window) { open() }}
		if chat.ProviderKind != nil {
			item.Icon = assets.ProviderMenuIcon(*chat.ProviderKind)
		}
		items = append(items, item)
	}
	return mygo.NewMenu(append(items,
		mygo.Separator(),
		&mygo.MenuItem{Label: tr.TrayOpen(), Click: func(*mygo.MenuItem, *mygo.Window) { open() }},
		&mygo.MenuItem{Label: tr.TrayStop(), Click: func(*mygo.MenuItem, *mygo.Window) { stop() }},
	))
}

// showBackgroundNotice tells once that Hearth goes on without its window, and
// how to return to it with and without an icon.
func showBackgroundNotice(tr i18n.Translator, icon bool) {
	if !mygo.NotificationsSupported() {
		return
	}
	body := tr.TrayNoticeNoIcon()
	switch {
	case icon && runtime.GOOS == "darwin":
		body = tr.TrayNoticeMenuBar()
	case icon:
		body = tr.TrayNoticeTray()
	}
	notice := mygo.NewNotification(mygo.NotificationOptions{ID: "background", Title: tr.TrayNoticeTitle(), Body: body, Silent: true})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := notice.ShowContext(ctx); err != nil {
			log.Printf("Tell that Hearth goes on in the background: %v", err)
		}
	}()
}

// sendKeepRunning tells the Runtime what the setting says. A Runtime that was
// started at login or by another setting may know something else.
func (d *desktop) sendKeepRunning() {
	keep := d.preferences.Current.KeepRunning
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := d.client.SetKeepRunning(ctx, keep); err != nil {
			log.Printf("Keep the Runtime running: %v", err)
		}
	}()
}

func (d *desktop) backgroundRows() []settingRow {
	tr := d.tr
	return []settingRow{
		{id: "general-keep-running", section: "general", group: tr.SettingsBackgroundGroup(), label: tr.SettingsBackgroundKeepTitle(), description: tr.SettingsBackgroundKeepDescription(), keywords: []string{"background", "quit", "tray"}, control: func(ctx *n.Context) {
			value := d.preferences.Current.KeepRunning
			before := value
			d.theme.Switch(ctx, &value, u.SwitchOptions{Label: tr.SettingsBackgroundKeepTitle()})
			if value != before {
				d.preferences.Update(func(p *app.Preferences) { p.KeepRunning = value })
				d.sendKeepRunning()
			}
		}},
		{id: "general-login-start", section: "general", group: tr.SettingsBackgroundGroup(), label: tr.SettingsBackgroundLoginTitle(), keywords: []string{"background", "login", "startup", "autostart"}, control: func(ctx *n.Context) {
			value := d.settings.openAtLogin
			d.theme.Switch(ctx, &value, u.SwitchOptions{Label: tr.SettingsBackgroundLoginTitle()})
			if value != d.settings.openAtLogin {
				if err := mygo.App.SetOpenAtLogin(value); err != nil {
					d.toastError(tr.ErrorTitlesLoginStart(), err, "userErrors.settings")
					return
				}
				d.settings.openAtLogin = value
			}
		}},
	}
}

// quitChoiceState asks what happens to the Chats at work when Hearth quits.
type quitChoiceState struct {
	open   bool
	dialog u.DialogState
	chats  []c.ChatSummary
}

// decideBackgroundBeforeClose settles whether the Runtime goes on without the
// desktop: as the setting says, else as the user answers if Chats are at work.
func (d *desktop) decideBackgroundBeforeClose() bool {
	request, state := d.quitRequest, &d.quitChoice
	switch {
	case request.decided:
		return true
	case d.client != nil && d.client.Independent():
		// It goes on by itself, whatever the setting says.
		request.decided, request.background = true, true
		return true
	case request.sessionEnding || d.updates.requested || d.client == nil:
		// The system stops everything, or an update replaces the Runtime.
		request.decided = true
		return true
	case d.preferences.Current.KeepRunning:
		request.decided, request.background = true, true
		return true
	case state.open:
		return false
	}
	state.chats = state.chats[:0]
	for _, chat := range d.sidebarChats.active {
		if chat.ExecutionLive != nil && *chat.ExecutionLive && slices.Contains([]string{"connecting", "working", "waiting-input", "waiting-permission"}, chat.Activity) {
			state.chats = append(state.chats, chat)
		}
	}
	if len(state.chats) == 0 {
		request.decided = true
		return true
	}
	slices.SortFunc(state.chats, func(a, b c.ChatSummary) int { return strings.Compare(a.CreatedAt, b.CreatedAt) })
	state.open = true
	return false
}

func (d *desktop) quitChoiceDialog(ctx *n.Context) {
	state, request := &d.quitChoice, d.quitRequest
	if state.open && request == nil {
		state.open = false
	}
	t, tr := d.theme, d.tr
	was := state.open
	t.DialogContent(ctx, &state.dialog, &state.open, u.DialogOptions{
		Title: tr.QuitTitle(), Description: tr.QuitDescription(), Width: 400, HideCloseButton: true,
	}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, tr.QuitTitle())
			t.DialogDescription(ctx, tr.QuitDescription())
		})
		n.Scroll(ctx).FillWidth().MaxHeight(40*6).Radius(u.RadiusLG).Border(1, t.Tokens.Color("border")).Children(func() {
			for i, chat := range state.chats {
				if i > 0 {
					n.Box(ctx).FillWidth().Height(1).Shrink(0).Background(t.Tokens.Color("border"))
				}
				n.Row(ctx.Key(chat.Key())).FillWidth().Height(39).Shrink(0).PaddingX(12).Gap(10).AlignItems(n.Center).Children(func() {
					d.sidebarChatMark(ctx, chat, false)
					n.Text(ctx, chat.Title).Grow(1).MinWidth(0).SingleLine()
					n.Text(ctx, tr.QuitRunning()).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground")).Shrink(0)
				})
			}
		})
		answer := func(background bool) {
			state.open = false
			request.decided, request.background = true, background
			d.resumeApplicationClose()
		}
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline}).Clicked() {
				state.open = false
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.QuitAll(), Variant: u.ButtonOutline}).TextColor(t.Tokens.Color("destructive")).Clicked() {
				answer(false)
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.QuitBackground()}).Clicked() {
				answer(true)
			}
		})
	})
	if was && !state.open && request != nil && !request.decided {
		d.cancelApplicationClose(nil)
	}
}
