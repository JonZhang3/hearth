package main

import (
	"context"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// namedProjects lists the Projects people added, without the hidden one that
// holds the Chats without a Project.
func (d *desktop) namedProjects() []c.ProjectWithWorktrees {
	if d.data == nil {
		return nil
	}
	i := slices.IndexFunc(d.data.Projects, c.ProjectWithWorktrees.Standalone)
	if i < 0 {
		return d.data.Projects
	}
	return slices.Delete(slices.Clone(d.data.Projects), i, i+1)
}

func (d *desktop) standaloneProject() *c.ProjectWithWorktrees {
	return d.projectForWorktree(c.HomeWorktreeID)
}

func (d *desktop) isStandaloneWorktree(worktree string) bool {
	project := d.projectForWorktree(worktree)
	return project != nil && project.Standalone()
}

// projectName is what the interface calls a Project.
func (d *desktop) projectName(project c.ProjectWithWorktrees) string {
	if project.Standalone() {
		return d.tr.NavigationChats()
	}
	return project.Project.Name
}

// newChatWorktree is where a new Chat beside one in worktree starts. Chats
// without a Project do not share a folder, so theirs start at home.
func (d *desktop) newChatWorktree(worktree string) string {
	if d.isStandaloneWorktree(worktree) {
		return c.HomeWorktreeID
	}
	return worktree
}

// worktreeBrowsable reports whether the file tools may read a Worktree. The
// home directory only hosts the new-chat page and Terminals: listing and
// watching it would read everything the person has.
func (d *desktop) worktreeBrowsable(worktree string) bool {
	return worktree != c.HomeWorktreeID && d.worktreeAvailable(worktree)
}

// standaloneChatRows lists the Chats without a Project once there are any.
func (d *desktop) standaloneChatRows(ctx *n.Context, selection sidebarAgentSelection) {
	project := d.standaloneProject()
	if project == nil {
		return
	}
	id := project.Project.ID
	history := d.sidebarChats.projects[id]
	if history == nil {
		history = &sidebarChatHistory{limit: sidebarHistoryPage}
		d.sidebarChats.projects[id] = history
	}
	if len(d.sidebarProjectRows(*project, history, true)) == 0 && history.err == nil && !history.moreSidebarHistory() {
		if !history.loading && (history.stale || !history.loaded) {
			d.loadSidebarHistory(id, history, false)
		}
		return
	}
	group := n.Column(ctx.Key("standalone-chats")).FillWidth().Padding(16, 0, 0, 0)
	group.Children(func() {
		d.sidebarGroupHeader(ctx, id, d.tr.NavigationChats(), func() {
			session := d.presentedChatView()
			disabled := session != nil && d.worktreeBusy(session.WorktreeID) || d.worktreeBusy(c.HomeWorktreeID) || !d.worktreeAvailable(c.HomeWorktreeID)
			button := d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.TabsNewChat(), Variant: u.ButtonGhost, Size: "icon-sm", Disabled: disabled, Children: func() { n.Icon(ctx, icons.Get("Add01Icon", false)).Size(16, 16) }})
			d.theme.Tooltip(ctx, button, d.tr.TabsNewChat())
			if button.Clicked() && !d.sidebarNavigating {
				d.createChatInWorktree(c.HomeWorktreeID)
			}
		})
		d.sidebarGroupContent(ctx, id, func() { d.projectChatRows(ctx, *project, true, selection, nil) })
	})
}

// startedAtHome reports whether the desktop last had a Chat on the page for
// Chats without a Project.
func (d *desktop) startedAtHome(thread string) bool {
	if l := d.chat.landing[c.HomeWorktreeID]; l != nil && l.tab.ThreadID == thread {
		return true
	}
	home := d.worktreePublications[c.HomeWorktreeID].session
	return home != nil && slices.ContainsFunc(home.Tabs, func(tab c.ViewTab) bool {
		chat, ok := tab.(*c.ChatTab)
		return ok && chat.ThreadID == thread
	})
}

// enterChatFolder follows a Chat without a Project into the folder its first
// message gave it. Runtime moved the whole page there, so its Terminals and
// browsers go along. The page keeps presenting the Chat until its Tab is open,
// and a person who already went elsewhere stays there.
func (d *desktop) enterChatFolder(thread, folder string) {
	if d.movingChatWorktrees[folder] {
		return
	}
	landing := d.chat.landing[c.HomeWorktreeID]
	if landing != nil && landing.tab.ThreadID != thread {
		landing = nil
	}
	if landing != nil {
		landing.promoting = true
	}
	d.movingChatWorktrees = map[string]bool{c.HomeWorktreeID: true, folder: true}
	current := func() bool { return false }
	if d.data.Session != nil && d.data.Session.WorktreeID == c.HomeWorktreeID && !d.sidebarNavigating {
		current = d.beginWorktreeNavigation()
	}
	d.runCloseWork(func() {
		ctx := context.Background()
		view, _, err := openWorktreeChatTab(ctx, d.client, thread, folder, "pinned", func() bool { return true })
		home, homeErr := d.client.GetChatView(ctx, c.HomeWorktreeID)
		projects, projectErr := d.client.ListProjects(ctx)
		var data *app.ActivatedProjects
		if current() {
			var selectErr error
			if data, selectErr = d.owner.SelectWhileCurrent(ctx, folder, current); err == nil {
				err = selectErr
			}
		}
		for _, other := range []error{homeErr, projectErr} {
			if err == nil {
				err = other
			}
		}
		mygo.RunOnMain(func() {
			d.movingChatWorktrees = nil
			if i := slices.IndexFunc(projects, c.ProjectWithWorktrees.Standalone); i >= 0 {
				d.adoptProject(projects[i])
			}
			if landing != nil && d.chat.landing[c.HomeWorktreeID] == landing {
				delete(d.chat.landing, c.HomeWorktreeID)
			}
			d.dismissChatLanding(c.HomeWorktreeID)
			if view != nil {
				d.moveBrowserPages(c.HomeWorktreeID, view)
				if rail := d.tabs[c.HomeWorktreeID]; rail != nil && current() {
					d.tabs[folder] = rail
					delete(d.tabs, c.HomeWorktreeID)
				}
			}
			if home != nil {
				// What went along keeps its state: home only no longer shows it.
				left := &c.ChatView{WorktreeID: home.WorktreeID, ViewID: home.ViewID}
				if view != nil {
					for _, tab := range view.Tabs {
						left.SharedTabIDs = append(left.SharedTabIDs, tab.TabIdentity().ID)
					}
				}
				d.publishChatView(left, home)
			}
			if view != nil {
				d.publishChatView(nil, view)
			}
			if current() {
				d.sidebarNavigating = false
				d.applyNavigation(data)
			}
			// Its Sidebar row arrived before the folder was known.
			d.loadSidebarChatSnapshot()
			d.invalidateSidebarProjectHistory(c.StandaloneProjectID)
			if err != nil {
				d.reportWorktreeError(err, "userErrors.chat")
			}
			d.window.Invalidate()
		})
	})
}

// adoptProject puts a newer reading of a known Project into the projection.
func (d *desktop) adoptProject(project c.ProjectWithWorktrees) {
	projects := slices.Clone(d.data.Projects)
	if i := slices.IndexFunc(projects, func(p c.ProjectWithWorktrees) bool { return p.Project.ID == project.Project.ID }); i >= 0 {
		projects[i] = project
		d.data.Projects = projects
	}
}

// moveBrowserPages hands the open pages of view's browsers over from the
// Worktree they started in, without reloading them.
func (d *desktop) moveBrowserPages(source string, view *c.ChatView) {
	for _, item := range view.Tabs {
		tab, ok := item.(*c.BrowserTab)
		if !ok {
			continue
		}
		from, to := browserKey{source, tab.ID}, browserKey{view.WorktreeID, tab.ID}
		page := d.browser.pages[from]
		if page == nil || d.browser.pages[to] != nil {
			continue
		}
		// A private profile is named after the Tab's first Worktree.
		if profile := d.privateTabProfile(from); profile != privateBrowserProfile(to) {
			if d.browser.popupProfiles == nil {
				d.browser.popupProfiles = map[browserKey]string{}
			}
			d.browser.popupProfiles[to] = profile
		}
		delete(d.browser.popupProfiles, from)
		delete(d.browser.pages, from)
		page.tab.WorktreeID = view.WorktreeID
		// An annotation being drawn goes on in the same page.
		if s := page.annotation; s != nil {
			s.key = to
			if s.canvas != nil {
				s.canvas.key = to
			}
		}
		d.browser.pages[to] = page
		for frame, usage := range page.rendererFrames {
			usage.WorktreeID = view.WorktreeID
			page.rendererFrames[frame] = usage
		}
		for i := range d.browser.events {
			if d.browser.events[i].key == from {
				d.browser.events[i].key = to
			}
		}
	}
}
