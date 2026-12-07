package main

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// chatLanding is a Worktree's new-chat page: an unsent Chat that has no Tab
// and no Sidebar row until its first message, as in Codex.
type chatLanding struct {
	// tab only presents the Chat through the ordinary Chat view; it is never
	// persisted, so the tab bar does not list it.
	tab                        c.ChatTab
	loading, failed, promoting bool
	// reselected records the one retry that gives a page created before any
	// Provider was ready the model a new Chat would get.
	reselected bool
}

const chatLandingTabPrefix = "landing:"

// ready reports a page Runtime has created, which then has its Tab.
func (l *chatLanding) ready() bool { return l.tab.ID != "" }

func (d *desktop) isChatLanding(tab *c.ChatTab) bool {
	l := d.chat.landing[tab.WorktreeID]
	return l != nil && l.ready() && l.tab.ID == tab.ID
}

// chatLandingVisible reports whether the main area shows the new-chat page:
// always when it has no Tabs, otherwise until another Tab is activated.
func (d *desktop) chatLandingVisible(session *c.WorktreeSession) bool {
	if session == nil {
		return false
	}
	if len(worktreeMainTabs(session)) == 0 {
		return true
	}
	shown, ok := d.chat.landingShown[session.WorktreeID]
	return ok && shown == chatLandingActiveKey(session)
}

func chatLandingActiveKey(session *c.WorktreeSession) string {
	if active := mainWorktreeActiveTab(session); active != nil {
		return *active
	}
	return ""
}

func (d *desktop) showChatLanding() {
	if session := d.presentedWorktreeSession(); session != nil {
		d.showChatLandingIn(session.WorktreeID)
	}
}

// showChatLandingIn opens worktree's new-chat page, navigating there first
// when another Worktree is presented.
func (d *desktop) showChatLandingIn(worktree string) {
	session := d.presentedWorktreeSession()
	if session == nil || session.WorktreeID != worktree {
		d.pendingNewChat = worktree
		d.selectWorktree(worktree)
		return
	}
	current := d.newWorktreeNavigationIntent()
	// An earlier Chat open can already be changing Runtime's view, even if
	// the blank view is still on screen. Queue activation behind that write.
	if !session.IsBlankView() || d.worktreeViewNavigations[worktree] != 0 {
		d.enqueueWorktreeViewNavigation(worktree, func(ctx context.Context) (*c.WorktreeSession, error) {
			if !current() {
				return nil, nil
			}
			return d.client.ActivateWorktreeView(ctx, worktree, worktree)
		}, func(err error) {
			if !current() {
				return
			}
			if err != nil {
				d.reportWorktreeError(err, "userErrors.chat")
				return
			}
			if current := d.presentedWorktreeSession(); current != nil && current.WorktreeID == worktree && current.IsBlankView() {
				d.presentChatLanding(current)
			}
		})
		return
	}
	d.presentChatLanding(session)
}

func (d *desktop) presentChatLanding(session *c.WorktreeSession) {
	worktree := session.WorktreeID
	if d.chat.landingShown == nil {
		d.chat.landingShown = map[string]string{}
	}
	d.chat.landingShown[worktree] = chatLandingActiveKey(session)
	if l := d.chat.landing[worktree]; l != nil && l.ready() {
		if view := d.chat.views[l.tab.ThreadID]; view != nil {
			view.focusComposer = true
		}
	}
	if d.window != nil {
		d.window.Invalidate()
	}
}

// redirectUnavailableLanding moves an emptied, unavailable Worktree's main area
// to the new-chat page of its Project's preferred Worktree, since no Chat can
// start where the checkout is gone. Closing the last Tab of a removed
// Worktree's Chat is the usual way here. It runs on state changes, never
// during a build.
func (d *desktop) redirectUnavailableLanding() {
	session := d.presentedWorktreeSession()
	if session == nil || d.sidebarNavigating || d.worktreeAvailable(session.WorktreeID) || len(worktreeMainTabs(session)) > 0 {
		return
	}
	project := d.projectForWorktree(session.WorktreeID)
	if project == nil {
		return
	}
	if target := d.projectChatWorktree(*project); target != nil && target.ID != session.WorktreeID {
		d.showChatLandingIn(target.ID)
	}
}

// moveChatLanding follows Runtime moving a new-chat page to another Worktree:
// the page now belongs to the target, which shows it, and the source starts a
// fresh page when next needed.
func (d *desktop) moveChatLanding(source, target string) {
	l := d.chat.landing[source]
	if l == nil {
		return
	}
	delete(d.chat.landing, source)
	l.tab.WorktreeID = target
	d.chat.landing[target] = l
	if view := d.chat.views[l.tab.ThreadID]; view != nil {
		view.worktreeID = target
	}
	d.showChatLandingIn(target)
}

// dismissChatLanding hands the main area back to the Tab being activated.
func (d *desktop) dismissChatLanding(worktree string) {
	delete(d.chat.landingShown, worktree)
}

func (d *desktop) chatLandingContent(ctx *n.Context, worktree string) {
	if !d.worktreeAvailable(worktree) {
		d.chatLandingPlaceholder(ctx, d.tr.ChatLandingUnavailable())
		return
	}
	if d.chat.landing == nil {
		d.chat.landing = map[string]*chatLanding{}
	}
	l := d.chat.landing[worktree]
	if l == nil {
		l = &chatLanding{}
		d.chat.landing[worktree] = l
	}
	if !l.ready() {
		if !l.loading && !l.failed && !d.worktreeBusy(worktree) {
			d.loadChatLanding(worktree, l)
		}
		t, tr := d.theme, d.tr
		n.Column(ctx).Fill().Center().Gap(8).Children(func() {
			if l.failed {
				if t.Button(ctx, u.ButtonOptions{Label: tr.ChatRetryEarlier(), Variant: u.ButtonGhost}).Clicked() {
					l.failed = false
				}
				return
			}
			t.Spinner(ctx, tr.ChatLoading())
		})
		return
	}
	if view := d.chat.views[l.tab.ThreadID]; view != nil && view.snapshot != nil && view.snapshot.Thread.ProviderInstanceID == nil &&
		!l.reselected && !l.loading && !view.sending && d.chatProvidersReady() {
		l.reselected = true
		d.loadChatLanding(worktree, l)
	}
	d.chatContent(ctx, &l.tab)
}

// chatProvidersReady reports a loaded catalog with a Provider a new Chat can
// select, so asking Runtime again can resolve a model.
func (d *desktop) chatProvidersReady() bool {
	for _, entry := range d.chat.catalog {
		if entry.Enabled && entry.Snapshot != nil && entry.Snapshot.Status == "ready" {
			return true
		}
	}
	return false
}

// loadChatLanding asks Runtime for the Worktree's reusable new-chat page,
// with the same Provider selection a new Chat would start with.
func (d *desktop) loadChatLanding(worktree string, l *chatLanding) {
	l.loading = true
	type selection struct {
		provider string
		saved    app.ChatSelectionPreference
		catalog  []c.ChatConfigurationProvider
	}
	ready := make(chan selection, 1)
	d.chat.afterConfiguration(func() {
		pick := selection{catalog: d.chat.catalog}
		if d.preferences != nil && d.chatWorktreeIsLocal(worktree) {
			pick.provider = d.preferences.Current.LastChatProvider
			pick.saved = d.preferences.Current.ChatSelections[pick.provider]
		}
		ready <- pick
	})
	go func() {
		pick := <-ready
		ctx := context.Background()
		input := c.ChatTabCreateInput{WorktreeID: worktree, Landing: true}
		fallback := input
		if pick.provider != "" {
			if len(pick.catalog) == 0 {
				pick.catalog, _ = d.client.ChatConfigurationCatalog(ctx)
			}
			applyNewChatSelection(&input, pick.catalog, pick.provider, pick.saved)
		}
		result, err := d.client.CreateChatTab(ctx, input)
		var failure *c.RuntimeError
		if input.ModelID != nil && errors.As(err, &failure) && failure.Code == "PROVIDER_MODEL_UNAVAILABLE" {
			result, err = d.client.CreateChatTab(ctx, fallback)
		}
		mygo.RunOnMain(func() {
			l.loading = false
			if d.chat.landing[worktree] != l {
				return
			}
			if err != nil || result == nil || result.Snapshot == nil {
				l.failed = true
				if err != nil {
					d.reportWorktreeError(err, "userErrors.chat")
				}
				d.window.Invalidate()
				return
			}
			thread := result.Snapshot.Thread
			l.tab = c.ChatTab{WorktreeTabBase: c.WorktreeTabBase{ID: chatLandingTabPrefix + thread.ID, Kind: "chat", Title: thread.Title, Status: "ready", CreatedAt: thread.CreatedAt}, WorktreeID: worktree, ThreadID: thread.ID}
			view := d.chat.views[thread.ID]
			if view == nil {
				view = &chatView{worktreeID: worktree}
				d.chat.views[thread.ID] = view
			}
			d.acceptChat(view, result.Snapshot)
			view.focusComposer = true
			d.window.Invalidate()
		})
	}()
}

// promoteChatLanding gives the new-chat page's Chat a Tab once its first
// message is accepted. The page keeps presenting it until the Tab is active,
// then the Worktree's next new-chat page is a fresh Chat.
func (d *desktop) promoteChatLanding(thread string) {
	var worktree string
	var l *chatLanding
	for id, candidate := range d.chat.landing {
		if candidate.ready() && candidate.tab.ThreadID == thread {
			worktree, l = id, candidate
		}
	}
	if l == nil || l.promoting {
		return
	}
	l.promoting = true
	d.enqueueWorktreeOperation(worktree, func(ctx context.Context) (*c.WorktreeSession, error) {
		saved, _, err := openWorktreeChatTab(ctx, d.client, thread, worktree, "pinned", func() bool { return true })
		return saved, err
	}, func(err error) {
		if d.chat.landing[worktree] == l {
			delete(d.chat.landing, worktree)
		}
		d.dismissChatLanding(worktree)
		if err != nil {
			d.reportWorktreeError(err, "userErrors.chat")
		}
		d.window.Invalidate()
	})
}

func (d *desktop) chatLandingLogo(ctx *n.Context) {
	if ctx.Preferences().ReduceMotion {
		d.logo.Render(ctx, 72, time.Time{})
		return
	}
	button := d.theme.ButtonBase(ctx.Key("landing-logo"), false).FocusRing(true).FocusRingColor(d.theme.Tokens.Color("ring"))
	started := n.Local(button, "started", ctx.Now)
	if button.Clicked() {
		if started.IsZero() {
			*started = ctx.Now()
		} else {
			*started = time.Time{}
		}
	}
	if started.IsZero() {
		button.Label(d.tr.ChatPlayLogoAnimation())
	} else {
		button.Label(d.tr.ChatStopLogoAnimation())
	}
	button.Children(func() { d.logo.Render(ctx, 72, *started) })
}

// chatLandingPlaceholder is the new-chat page where no Chat can start yet:
// no Project, or a Worktree whose checkout is unavailable. It keeps the
// Composer where it always is, inert, and offers adding a Project where the
// Composer names the Chat's Project.
func (d *desktop) chatLandingPlaceholder(ctx *n.Context, hint string) {
	t, tr := d.theme, d.tr
	width, _ := ctx.Size()
	gutter := float32(20)
	if width > 0 && width < 560 {
		gutter = 12
	}
	n.Column(ctx).Key("chat-landing-placeholder").Fill().MinHeight(0).Children(func() {
		n.Column(ctx).Grow(1).MinHeight(0).Center().Gap(24).Padding(24).Children(func() {
			d.chatLandingLogo(ctx)
			n.Text(ctx, tr.ChatLandingTitle()).FontSize(t.UIFontSize * 30 / 14).FontWeight(400).Role(n.RoleHeading).Level(1)
		})
		n.Column(ctx).FillWidth().AlignItems(n.Center).Padding(40, gutter, 2, gutter).Children(func() {
			n.Column(ctx).FillWidth().MaxWidth(768).Children(func() {
				d.chatComposerShell(ctx, hint)
			})
		})
	})
}

// chatComposerShell draws the Composer with nothing to send to: the same
// field and buttons, disabled, with an Add Project control below its left edge.
func (d *desktop) chatComposerShell(ctx *n.Context, hint string) {
	t, tr := d.theme, d.tr
	line := t.UIFontSize * 1.5
	const pad, button = float32(6), float32(32)
	inset := (button - line) / 2
	composer := n.Column(ctx).Key("composer").FillWidth().MinWidth(0).Radius(u.Radius2XL).
		Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("raised"))
	t.Tokens.Elevate(composer, "whisper")
	composer.Children(func() {
		n.Row(ctx.Key("composer-row")).FillWidth().MinWidth(0).Padding(pad).Gap(pad).AlignItems(n.Center).Children(func() {
			t.Button(ctx, u.ButtonOptions{Label: tr.ChatComposerOpenActions(), Variant: u.ButtonGhost, Size: "icon-sm", Disabled: true, Children: func() {
				n.Icon(ctx, icons.Get("Add01Icon", false)).Size(16, 16)
			}}).Size(button, button).Shrink(0)
			n.Text(ctx, hint).Grow(1).MinWidth(0).PaddingY(inset).SingleLine().
				FontSize(t.UIFontSize).TextColor(t.Tokens.Color("faint-foreground"))
			t.MotionButton(ctx, u.MotionButtonOptions{Label: tr.ChatSend(), Size: "icon", Disabled: true, Children: func() {
				chatComposerActionGlyph(ctx, false)
			}}).Size(button, button).Radius(button / 2).Shrink(0)
		})
	})
	view := d.unboundChatView()
	width := composer.LayoutBounds().W
	n.Row(ctx.Key("composer-footer")).FillWidth().MinWidth(0).Padding(2, 4, 0, 4).Gap(4).AlignItems(n.Center).Children(func() {
		label := tr.NavigationAddProject()
		add := d.composerChip(ctx, "add-project", label, true, false)
		add.Children(func() {
			n.Icon(ctx, icons.Get("FolderAddIcon", false)).Size(16, 16).Shrink(0)
			n.Text(ctx, label).SingleLine()
		})
		if add.Clicked() {
			d.openProject()
		}
		n.Box(ctx).Grow(1).MinWidth(8)
		// The model and permissions chosen here are what the first Chat
		// starts with once a Project is added.
		if d.chatConfigurationLoading(view) {
			d.chatConfigurationSkeletons(ctx)
		} else {
			d.chatModelPicker(ctx, view)
			d.chatModePicker(ctx, view, composerNarrow(width))
		}
	})
}

// unboundChatView is the configuration behind the Composer shown before any
// Project exists. It starts from the selection Runtime gives a new Chat: the
// remembered choice, else the default Chat model in Settings, else the first
// ready Provider's default model, with that Provider's default permissions.
func (d *desktop) unboundChatView() *chatView {
	if !d.chat.catalogLoaded && d.chat.catalogFailure == nil {
		d.loadChatCatalog()
	}
	if !d.chat.unboundDefaultsRequested {
		d.chat.unboundDefaultsRequested = true
		go func() {
			settings, err := d.client.GetProviderApplicationSettings(context.Background())
			mygo.RunOnMain(func() {
				if err == nil && settings != nil {
					d.chat.unboundDefault = settings.DefaultChatModel
				}
				d.chat.unboundDefaultsLoaded = true
				if d.window != nil {
					d.window.Invalidate()
				}
			})
		}()
	}
	view := d.chat.unbound
	if view == nil {
		view = &chatView{unbound: true, snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{Title: c.DefaultChatTitle, ModelOptions: map[string]any{}, InteractionMode: "default", Status: "idle"}}}
		d.chat.unbound = view
	}
	thread := &view.snapshot.Thread
	if thread.ProviderInstanceID != nil || !d.chat.catalogLoaded || !d.chat.unboundDefaultsLoaded {
		return view
	}
	input := c.ChatTabCreateInput{}
	if d.preferences != nil {
		provider := d.preferences.Current.LastChatProvider
		applyNewChatSelection(&input, d.chat.catalog, provider, d.preferences.Current.ChatSelections[provider])
	}
	if input.ProviderInstanceID == nil && d.chat.unboundDefault != nil {
		preferred := d.chat.unboundDefault
		applyNewChatSelection(&input, d.chat.catalog, preferred.InstanceID, app.ChatSelectionPreference{ModelID: preferred.Model, ModelOptions: preferred.Options})
	}
	for _, entry := range d.chat.catalog {
		if input.ProviderInstanceID != nil {
			break
		}
		if entry.Snapshot == nil {
			continue
		}
		model := ""
		for _, candidate := range entry.Snapshot.Models {
			if candidate.Availability != "unavailable" && (model == "" || candidate.IsDefault) {
				model = candidate.ID
				if candidate.IsDefault {
					break
				}
			}
		}
		applyNewChatSelection(&input, d.chat.catalog, entry.InstanceID, app.ChatSelectionPreference{ModelID: model})
	}
	if input.ProviderInstanceID == nil {
		return view
	}
	thread.ProviderInstanceID, thread.ModelID, thread.ModelOptions = input.ProviderInstanceID, input.ModelID, input.ModelOptions
	thread.RuntimeMode, thread.AutoAcceptPermissions = input.RuntimeMode, input.AutoAcceptPermissions
	// A mode the Provider does not offer falls back to its default, as Runtime does.
	for _, entry := range d.chat.catalog {
		if entry.InstanceID != *thread.ProviderInstanceID || entry.Snapshot == nil {
			continue
		}
		snapshot := entry.Snapshot
		if snapshot.RuntimeModes == nil || !slices.Contains(*snapshot.RuntimeModes, thread.RuntimeMode) || thread.RuntimeMode == "provider-default" {
			thread.RuntimeMode = "provider-default"
			if snapshot.DefaultRuntimeMode != nil {
				thread.RuntimeMode = *snapshot.DefaultRuntimeMode
			}
		}
	}
	return view
}
