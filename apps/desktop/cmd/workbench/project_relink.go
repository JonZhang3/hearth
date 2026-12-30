package main

import (
	"context"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// relinkQuestion is what the relink dialog asks.
type relinkQuestion int

const (
	// relinkOffered asks whether a folder being added is a Project that moved.
	relinkOffered relinkQuestion = iota
	// relinkUnknown asks about a repository that has none of the Project's commits.
	relinkUnknown
	// relinkOthers asks about the Projects that moved along with a relinked one.
	relinkOthers
)

// projectRelinkState is one attempt to point Projects at the folders they moved
// to. The dialog opens only when there is something to ask.
type projectRelinkState struct {
	question   relinkQuestion
	open, busy bool
	projects   []c.ProjectRelinkCandidate
	// activate opens the Project once it is relinked, as adding one does.
	activate bool
	// declined goes on with the folder as one of a new Project.
	declined func()
	failure  i18n.UserMessage
	dialog   u.DialogState
}

// folderMissing tells whether a Project's folder on this computer is gone, so that the
// person may say where it is now.
func (d *desktop) folderMissing(project c.ProjectWithWorktrees, folder c.ProjectHostBinding) bool {
	return !project.Standalone() && slices.ContainsFunc(project.Worktrees, func(w c.Worktree) bool {
		return w.IsMainWorktree && w.BindingID != nil && *w.BindingID == folder.ID && d.worktreeDirectoryMissing(w.ID)
	})
}

// missingFolder is the first of a Project's folders that is gone, or nil.
func (d *desktop) missingFolder(project c.ProjectWithWorktrees) *c.ProjectHostBinding {
	for _, folder := range localFolders(project) {
		if d.folderMissing(project, folder) {
			return &folder
		}
	}
	return nil
}

// relinkAsked tells whether the relink dialog waits for an answer.
func (d *desktop) relinkAsked() bool {
	return d.projectRelink != nil && d.projectRelink.open
}

// chatMissingFolder is the folder of a Chat's Project that is gone and so keeps the Chat
// from going on, or nil.
func (d *desktop) chatMissingFolder(view *chatView) (*c.ProjectWithWorktrees, *c.ProjectHostBinding) {
	project, worktree := d.worktreeByID(view.worktreeID)
	if worktree == nil || view.snapshot.Execution != c.ChatExecutionWorktreeMissing {
		return project, nil
	}
	folder := worktreeBinding(*project, *worktree)
	if folder == nil || !d.folderMissing(*project, *folder) {
		return project, nil
	}
	return project, folder
}

// chooseMovedFolder asks where a folder of a Project is now, and relinks it.
func (d *desktop) chooseMovedFolder(project c.ProjectWithWorktrees, folder c.ProjectHostBinding) {
	if d.projectMutationPending(project.Project.ID) {
		return
	}
	s := &projectRelinkState{busy: true}
	d.projectRelink = s
	title := d.tr.ProjectRelinkChoose()
	if len(localFolders(project)) > 1 { // Say which of them is looked for.
		title = d.tr.ProjectFoldersMissing(homeRelativePath(folder.RootPath))
	}
	d.runCloseWork(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: title, Directory: true})
		mygo.RunOnMain(func() {
			s.busy = false
			if err != nil {
				d.toastError(d.tr.ErrorTitlesRelinkProject(), err, "userErrors.project")
			} else if len(paths) > 0 {
				s.projects = []c.ProjectRelinkCandidate{{ProjectID: project.Project.ID, BindingID: folder.ID, Name: project.Project.Name, OldPath: folder.RootPath, Path: paths[0]}}
				d.relinkProjects(s, false)
			}
			d.window.Invalidate()
		})
	})
}

// relinkProjects points the Projects of s to their new folders, one after
// another. confirmed accepts a repository without any known commit.
func (d *desktop) relinkProjects(s *projectRelinkState, confirmed bool) {
	if s.busy || d.runtimeRecovering {
		return
	}
	s.busy, s.failure = true, i18n.UserMessage{}
	projects := slices.Clone(s.projects)
	d.runCloseWork(func() {
		ctx := context.Background()
		var done, others []c.ProjectRelinkCandidate
		unknown := false
		var failed error
		for _, project := range projects {
			result, err := d.client.RelinkProject(ctx, c.ProjectRelinkInput{ProjectID: project.ProjectID, BindingID: project.BindingID, Path: project.Path, Confirmed: confirmed})
			if err != nil {
				failed = err
				break
			}
			if result.Status == "confirmation-required" {
				unknown = true
				break
			}
			done, others = append(done, project), result.Others
		}
		var next *projectReading
		var refresh error
		if len(done) > 0 {
			next, refresh = d.readProjects(ctx)
		}
		mygo.RunOnMain(func() {
			s.busy = false
			if next != nil {
				d.adoptRelinked(next, done, s.activate)
			}
			d.settleRelink(s, done, others, unknown, failed)
			if refresh != nil {
				d.toastError(d.tr.ErrorTitlesOpenProject(), refresh, "userErrors.project")
			}
			d.window.Invalidate()
		})
	})
}

// projectReading is every Project with the order they are shown in.
type projectReading struct {
	projects []c.ProjectWithWorktrees
	sidebar  *c.SidebarState
}

func (d *desktop) readProjects(ctx context.Context) (*projectReading, error) {
	projects, err := d.client.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	sidebar, err := d.client.GetSidebarState(ctx)
	return &projectReading{projects, sidebar}, err
}

// adoptProjects shows the Projects as they are after some gave up folders or took some
// over. A Project that is gone may have passed its Worktrees on. closed tells that the
// one on screen is gone with them.
func (d *desktop) adoptProjects(next *projectReading) (closed bool) {
	before := d.data.Projects
	d.data.Projects = next.projects
	if next.sidebar != nil {
		d.sidebarState = next.sidebar
	}
	for _, project := range before {
		if d.settingsProject(project.Project.ID) != nil {
			continue
		}
		for _, worktree := range project.Worktrees {
			if d.projectForWorktree(worktree.ID) == nil {
				d.releaseRemovedChatViews(worktree.ID)
			}
		}
		delete(d.collapsed, project.Project.ID)
		delete(d.projectIcons, project.Project.ID)
		d.forgetProjectScripts(project.Project.ID)
	}
	if open := d.data.Application; open.CurrentWorktreeID != nil {
		if project := d.projectForWorktree(*open.CurrentWorktreeID); project != nil {
			open.CurrentProjectID = &project.Project.ID
		} else {
			closed = true
		}
	}
	return closed
}

// adoptRelinked shows the Projects after some were relinked: at their new folders, and
// without those they replaced. activate opens the first, as does the loss of the one on
// screen, which is then the unused one that gave up its folder.
func (d *desktop) adoptRelinked(next *projectReading, done []c.ProjectRelinkCandidate, activate bool) {
	if d.adoptProjects(next) {
		activate = true
	}
	for _, project := range done {
		if icon := d.projectIcons[project.ProjectID]; icon != nil {
			d.projectIcons[project.ProjectID] = &desktopProjectIcon{source: icon.source}
		}
	}
	d.rereadChatsOfChangedCheckouts()
	if project := d.settingsProject(done[0].ProjectID); activate && project != nil {
		if main := d.projectChatWorktree(*project); main != nil {
			d.selectWorktree(main.ID)
		}
	}
}

// settleRelink says how an attempt ended, or asks what is still open.
func (d *desktop) settleRelink(s *projectRelinkState, done, others []c.ProjectRelinkCandidate, unknown bool, failed error) {
	if d.projectRelink != s {
		return
	}
	tr := d.tr
	s.projects = s.projects[len(done):]
	if len(done) > 0 {
		d.closeProjectAdd()
		title := tr.ProjectRelinkDone(done[0].Name)
		if len(done) > 1 {
			title = tr.ProjectRelinkDoneMany(len(done))
		}
		// It takes the place of the failure of an earlier attempt.
		d.toasts.Show(u.ToastSuccess, title, u.ToastOptions{ID: "project-relink", Description: tr.ProjectRelinkDoneHint()})
	}
	switch {
	case failed != nil && s.open:
		s.failure = tr.ExplainError(failed, "userErrors.project")
	case failed != nil:
		d.toastFailure("project-relink", tr.ErrorTitlesRelinkProject(), tr.ExplainError(failed, "userErrors.project"))
	case unknown:
		s.question, s.open = relinkUnknown, true
	case s.question != relinkOthers && len(others) > 0:
		d.projectRelink = &projectRelinkState{question: relinkOthers, open: true, projects: others}
	default:
		s.open = false
	}
}

// projectRelinkDialog asks what relinking can't know by itself.
func (d *desktop) projectRelinkDialog(ctx *n.Context) {
	s := d.projectRelink
	if s == nil || len(s.projects) == 0 {
		return
	}
	t, tr := d.theme, d.tr
	first := s.projects[0]
	action := tr.ProjectRelinkAction()
	var title, description string
	switch s.question {
	case relinkOffered:
		title, description = tr.ProjectRelinkOfferTitle(first.Name), tr.ProjectRelinkOfferDescription(homeRelativePath(first.OldPath))
	case relinkUnknown:
		title, description, action = tr.ProjectRelinkUnknownTitle(), tr.ProjectRelinkUnknownDescription(first.Name), tr.ProjectRelinkUnknownAction()
	case relinkOthers:
		title, description = tr.ProjectRelinkOthersTitle(len(s.projects)), tr.ProjectRelinkOthersDescription()
	}
	busy := s.busy || d.projectAdding
	options := u.AlertDialogOptions{Title: title, Description: description, AllowDismiss: func(u.DialogDismissReason) bool { return !busy }}
	t.AlertDialogContent(ctx, &s.dialog, &s.open, options, func(n.Element) {
		t.AlertDialogHeader(ctx, options, nil, func() { t.AlertDialogTitle(ctx, title); t.AlertDialogDescription(ctx, description) })
		if s.question == relinkOthers {
			rows := make([]runningRow, len(s.projects))
			for i, project := range s.projects {
				rows[i] = runningRow{icon: "Folder01Icon", name: project.Name}
			}
			d.runningList(ctx, rows)
		}
		if s.failure.Text != "" {
			d.failureNotice(ctx, "", s.failure)
		}
		t.AlertDialogFooter(ctx, options).Children(func() {
			t.AlertDialogCancel(ctx, &s.open, options, u.ButtonOptions{Label: tr.CommonCancel(), Disabled: busy})
			if s.question == relinkOffered && t.Button(ctx, u.ButtonOptions{Label: tr.ProjectRelinkAddNew(), Variant: u.ButtonOutline, Disabled: busy}).Clicked() {
				s.open = false
				s.declined()
			}
			if t.AlertDialogAction(ctx, &s.open, options, u.ButtonOptions{Label: action, Disabled: busy}, true).Clicked() {
				d.relinkProjects(s, s.question == relinkUnknown)
			}
		})
	})
}
