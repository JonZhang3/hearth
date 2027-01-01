package main

import (
	"context"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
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
	epoch                      uint64 // The connection of its host when it was last asked for.
	// reselected records the one retry that gives a page created before any
	// Provider was ready the model a new Chat would get.
	reselected bool
	// defaulted reports that the model asked for was gone.
	defaulted bool
	// prepared learns once whether the page being loaded is ready.
	prepared func(bool)
	// cleared is the Chat that a Clear replaced with this page, until the user
	// asks for a new Chat instead.
	cleared string
}

func (l *chatLanding) settle(ok bool) {
	if prepared := l.prepared; prepared != nil {
		l.prepared = nil
		prepared(ok)
	}
}

// chatLandingText is what the user chose elsewhere to say in a new Chat.
type chatLandingText struct{ worktree, text string }

// fillChatLanding puts the waiting text into the page's Composer, below what
// the user already wrote there.
func (d *desktop) fillChatLanding(worktree string, view *chatView) {
	pending := d.chat.landingText
	if pending.text == "" || pending.worktree != worktree || view == nil || view.draft == nil || view.sending || view.composerHeld {
		return
	}
	d.chat.landingText = chatLandingText{}
	draft := view.draft.Snapshot()
	text := pending.text
	if draft.Text != "" {
		text = draft.Text + "\n" + text
	}
	d.saveComposerDocument(view, text, draft.Document)
	view.focusComposer = true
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
func (d *desktop) chatLandingVisible(session *c.ChatView) bool {
	if session == nil {
		return false
	}
	if len(viewMainTabs(session)) == 0 {
		return true
	}
	shown, ok := d.chat.landingShown[session.WorktreeID]
	return ok && shown == chatLandingActiveKey(session)
}

func chatLandingActiveKey(session *c.ChatView) string {
	if active := mainViewActiveTab(session); active != nil {
		return *active
	}
	return ""
}

func (d *desktop) showChatLanding() {
	if session := d.presentedChatView(); session != nil {
		d.showChatLandingIn(session.WorktreeID)
	}
}

// showChatLandingIn opens worktree's new-chat page, navigating there first
// when another Worktree is presented.
func (d *desktop) showChatLandingIn(worktree string) { d.showChatLandingFrom(worktree, "") }

// showChatLandingFrom also keeps the right Sidebar of the view named by from,
// so replacing that view with the page leaves the window's layout alone.
func (d *desktop) showChatLandingFrom(worktree, from string) {
	worktree = d.newChatWorktree(worktree)
	session := d.presentedChatView()
	if session == nil || session.WorktreeID != worktree {
		d.pendingNewChat = worktree
		d.selectWorktree(worktree)
		return
	}
	current := d.newWorktreeNavigationIntent()
	// An earlier Chat open can already be changing Runtime's view, even if
	// the blank view is still on screen. Queue activation behind that write.
	if !session.IsBlankView() || d.chatViewNavigations[worktree] != 0 {
		d.enqueueChatViewNavigation(worktree, func(ctx context.Context) (*c.ChatView, error) {
			if !current() {
				return nil, nil
			}
			return d.client.ActivateBlankChatView(ctx, worktree, from)
		}, func(err error) {
			if !current() {
				return
			}
			if err != nil {
				d.toastError(d.tr.ErrorTitlesCreateChat(), err, "userErrors.chat")
				return
			}
			if current := d.presentedChatView(); current != nil && current.WorktreeID == worktree && current.IsBlankView() {
				d.presentChatLanding(current)
			}
		})
		return
	}
	d.presentChatLanding(session)
}

func (d *desktop) presentChatLanding(session *c.ChatView) {
	d.revealChat(session)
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
// Worktree's Chat is the usual way here. The folder of a Chat without a
// Project starts no other Chat either. It runs on state changes, never during
// a build.
func (d *desktop) redirectUnavailableLanding() {
	session := d.presentedChatView()
	if session == nil || d.sidebarNavigating || len(viewMainTabs(session)) > 0 {
		return
	}
	if home := d.newChatWorktree(session.WorktreeID); home != session.WorktreeID {
		d.showChatLandingIn(home)
		return
	}
	if d.worktreeAvailable(session.WorktreeID) {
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
// the page now belongs to the target, and the source starts a fresh page when
// next needed. show opens it there, unless the person went elsewhere.
func (d *desktop) moveChatLanding(source, target string, show bool) {
	l := d.chat.landing[source]
	if l == nil {
		return
	}
	delete(d.chat.landing, source)
	d.releaseViewTabs(source, source)
	l.tab.WorktreeID = target
	d.chat.landing[target] = l
	if view := d.chat.views[l.tab.ThreadID]; view != nil {
		view.worktreeID = target
	}
	if show {
		d.showChatLandingIn(target)
	}
}

// dismissChatLanding hands the main area back to the Tab being activated.
func (d *desktop) dismissChatLanding(worktree string) {
	delete(d.chat.landingShown, worktree)
}

func (d *desktop) chatLandingContent(ctx *n.Context, worktree string) {
	if d.newChatWorktree(worktree) != worktree {
		// The page opens where a new Chat starts; nothing is drafted here.
		return
	}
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
		if l.failed && !l.loading && l.epoch != d.worktreeConnectionEpoch(worktree) {
			l.failed = false
		}
		if d.remoteHostOffline(ctx, worktree, l.failed) {
			return
		}
		if !l.loading && !l.failed && !d.worktreeBusy(worktree) && !d.chatCheckingOut() {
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
		!l.reselected && !l.loading && !view.sending && view.configuration.desired == nil && d.chatProvidersReady() {
		l.reselected = true
		d.loadChatLanding(worktree, l)
	}
	d.fillChatLanding(worktree, d.chat.views[l.tab.ThreadID])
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
	l.epoch = d.worktreeConnectionEpoch(worktree)
	intent := d.navigationID.Load()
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
	d.requestChatLanding(worktree, l, func(ctx context.Context) (c.ChatTabCreateInput, error) {
		pick := <-ready
		input := c.ChatTabCreateInput{WorktreeID: worktree, Landing: true}
		if pick.provider != "" {
			if len(pick.catalog) == 0 {
				pick.catalog, _ = d.client.ChatConfigurationCatalog(ctx)
			}
			applyNewChatSelection(&input, pick.catalog, pick.provider, pick.saved)
		}
		return input, nil
	}, func() bool { return d.navigationID.Load() == intent })
}

// bringChatLanding moves the draft, the one new-chat page, here from another
// Worktree, closing the files of the page it leaves. It waits its turn among
// both Worktrees' view changes, so neither view it reports is out of date. The
// draft stays where it is when the person went elsewhere meanwhile.
func (d *desktop) bringChatLanding(worktree string, l *chatLanding, thread string, current func() bool) {
	var moved *c.ChatEmptyTabMoveResult
	d.enqueueWorktreeOperation(worktree, func(ctx context.Context) (*c.ChatView, error) {
		target, err := d.client.GetChatView(ctx, worktree)
		if err != nil || !current() {
			return nil, err
		}
		moved, err = d.client.MoveEmptyChat(ctx, c.ChatEmptyTabMoveInput{ThreadID: thread, TargetWorktreeID: worktree, TargetGroupID: target.FocusedGroupID})
		if err != nil {
			return nil, err
		}
		return moved.TargetView, nil
	}, func(err error) {
		if err != nil {
			d.finishChatLanding(worktree, l, nil, err)
			return
		}
		if moved == nil {
			// The page asks again when it is next shown.
			l.loading = false
			l.settle(false)
			return
		}
		// The draft may have moved again since Runtime said where it was.
		source := moved.SourceView.WorktreeID
		delete(d.chat.landing, source)
		d.releaseViewTabs(source, source)
		d.enqueueWorktreeOperation(source, func(ctx context.Context) (*c.ChatView, error) {
			return d.client.GetChatView(ctx, source)
		}, nil)
		d.finishChatLanding(worktree, l, &c.ChatTabCreateResult{ChatView: moved.TargetView, Snapshot: moved.Snapshot}, nil)
	})
}

// finishChatLanding presents the new-chat page Runtime returned.
func (d *desktop) finishChatLanding(worktree string, l *chatLanding, result *c.ChatTabCreateResult, err error) {
	l.loading = false
	ready := false
	defer func() { l.settle(ready) }()
	if d.chat.landing[worktree] != l {
		return
	}
	if err != nil || result == nil || result.Snapshot == nil {
		l.failed = true
		if err != nil {
			d.toastError(d.tr.ErrorTitlesCreateChat(), err, "userErrors.chat")
		}
		d.window.Invalidate()
		return
	}
	if result.Snapshot.Thread.WorktreeID != worktree {
		l.failed = true
		d.window.Invalidate()
		return
	}
	thread := result.Snapshot.Thread
	// A draft that came alone from another host left its page there.
	for id, other := range d.chat.landing {
		if other != l && other.tab.ThreadID == thread.ID {
			delete(d.chat.landing, id)
		}
	}
	l.tab = c.ChatTab{ViewTabBase: c.ViewTabBase{ID: chatLandingTabPrefix + thread.ID, Kind: "chat", Title: thread.Title, Status: "ready", CreatedAt: thread.CreatedAt}, WorktreeID: worktree, ThreadID: thread.ID}
	view := d.chat.views[thread.ID]
	if view == nil {
		view = &chatView{worktreeID: worktree}
		d.chat.views[thread.ID] = view
	}
	view.worktreeID = worktree
	d.acceptChat(view, result.Snapshot)
	view.focusComposer = true
	ready = true
	d.window.Invalidate()
}

// promoteChatLanding gives the new-chat page's Chat a Tab once its first
// message is accepted. The page keeps presenting it until the Tab is active,
// then the Worktree's next new-chat page is a fresh Chat. runs is where
// Runtime runs the Chat now, another one when the message gave it a folder.
func (d *desktop) promoteChatLanding(thread, runs string) {
	if runs != "" && runs != c.HomeWorktreeID && d.startedAtHome(thread) {
		d.enterChatFolder(thread, runs)
		return
	}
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
	d.enqueueWorktreeOperation(worktree, func(ctx context.Context) (*c.ChatView, error) {
		saved, _, err := openWorktreeChatTab(ctx, d.client, thread, worktree, "pinned", func() bool { return true })
		return saved, err
	}, func(err error) {
		if d.chat.landing[worktree] == l {
			delete(d.chat.landing, worktree)
		}
		d.dismissChatLanding(worktree)
		if err != nil {
			d.toastError(d.tr.ErrorTitlesOpenChat(), err, "userErrors.chat")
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
	t.Tokens.Elevate(composer, "raised")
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
			d.chatModelPicker(ctx, view, composerNarrow(width))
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
	var preferred []c.ModelSelection
	if d.chat.unboundDefault != nil {
		preferred = append(preferred, *d.chat.unboundDefault)
	}
	applyFirstChatSelection(&input, d.chat.catalog, preferred...)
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

// draftLeave is the draft's move to another Worktree, waiting for its page's
// files to close.
type draftLeave struct {
	worktree string
	then     func()
}

// leaveDraftPage closes the File and Diff Tabs of the presented draft page in
// worktree, which show the Worktree the draft is leaving, then runs then.
// A file with unsaved changes asks to save or discard them first; cancelling
// keeps the draft where it is.
func (d *desktop) leaveDraftPage(worktree string, then func()) {
	d.chat.leavingDraft = nil
	session := d.presentedChatView()
	if l := d.chat.landing[worktree]; l == nil || !l.ready() || session == nil || session.WorktreeID != worktree || !session.IsBlankView() {
		then()
		return
	}
	var files []*c.FileTab
	var diffs []string
	for _, item := range session.Tabs {
		switch tab := item.(type) {
		case *c.FileTab:
			files = append(files, tab)
		case *c.GitDiffTab:
			diffs = append(diffs, tab.ID)
		}
	}
	if len(files) == 0 && len(diffs) == 0 {
		then()
		return
	}
	d.chat.leavingDraft = &draftLeave{worktree: worktree, then: then}
	if len(diffs) > 0 {
		d.changeChatView(worktree, func(current *c.ChatView) (*c.ChatView, error) {
			next := current
			for _, id := range diffs {
				if viewHasTab(next, id) {
					var err error
					if next, err = core.RemoveViewTab(next, id); err != nil {
						return nil, err
					}
				}
			}
			return next, nil
		})
	}
	for _, file := range files {
		d.closeFileTab(file)
	}
	d.continueDraftLeave()
}

// continueDraftLeave moves the draft once its page has no files left open,
// and waits while a file asks to save or discard its changes. It runs again
// as each of the Worktree's writes finishes, since the move waits for them.
func (d *desktop) continueDraftLeave() {
	leave := d.chat.leavingDraft
	if leave == nil || d.fileClose.open || d.fileClose.pending || d.worktreeWritePending(leave.worktree) {
		return
	}
	session := d.presentedChatView()
	if session == nil || session.WorktreeID != leave.worktree || !session.IsBlankView() {
		d.chat.leavingDraft = nil
		return
	}
	var open []*c.FileTab
	for _, item := range session.Tabs {
		switch tab := item.(type) {
		case *c.FileTab:
			open = append(open, tab)
		case *c.GitDiffTab:
			return
		}
	}
	if len(open) == 0 {
		d.chat.leavingDraft = nil
		leave.then()
		return
	}
	// The dialog asks about one file at a time; the next changed file asks
	// once it is closed. A file that failed to close stops the move.
	for _, file := range open {
		if d.fileCloseQueued(file) {
			return
		}
	}
	for _, file := range open {
		if d.fileHasDraft(file) {
			d.closeFileTab(file)
			return
		}
	}
	d.chat.leavingDraft = nil
}
