package main

import (
	"context"
	"log"
	"reflect"
	"slices"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

// rereadChatsOfChangedCheckouts rereads each open Chat whose local checkout
// went missing or came back, so it turns read-only or runnable again.
func (d *desktop) rereadChatsOfChangedCheckouts() {
	for id, view := range d.chat.views {
		if view.snapshot == nil || view.snapshot.Thread.Status == "running" || view.snapshot.Execution != "" && view.snapshot.Execution != c.ChatExecutionWorktreeMissing {
			continue
		}
		missing := view.snapshot.Execution == c.ChatExecutionWorktreeMissing
		if d.worktreeDirectoryMissing(view.worktreeID) != missing {
			d.reloadChat(id, view)
		}
	}
}

// rereadProjects takes over Worktrees that Runtime made or removed for a child
// agent.
func (d *desktop) rereadProjects() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		projects, err := d.client.ListProjects(ctx)
		if err != nil {
			log.Printf("Reread Projects: %v", err)
			return
		}
		mygo.RunOnMain(func() {
			if d.data == nil {
				return
			}
			for _, project := range projects {
				d.adoptProject(project)
			}
			d.closeMissingWorktreeResources()
			d.window.Invalidate()
		})
	}()
}

// Refresh in the background so Git or an unmounted project does not delay startup.
func (d *desktop) refreshProjects() {
	if d.quitRequest != nil || d.projectRefreshing {
		return
	}
	d.projectRefreshing = true
	projects := slices.Clone(d.data.Projects)
	go func() {
		defer mygo.RunOnMain(func() {
			d.projectRefreshing = false
			d.window.Invalidate()
		})
		for _, before := range projects {
			if !projectHasLocalBinding(before) {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			after, err := d.client.RefreshProject(ctx, before.Project.ID)
			cancel()
			mygo.RunOnMain(func() {
				index := slices.IndexFunc(d.data.Projects, func(current c.ProjectWithWorktrees) bool {
					return current.Project.ID == before.Project.ID
				})
				// Navigation and a concurrent project mutation own the newer projection.
				if index < 0 || !reflect.DeepEqual(before, d.data.Projects[index]) {
					return
				}
				if err != nil {
					d.toastError(d.projectName(before), err, "userErrors.project")
					return
				}
				if after != nil {
					d.data.Projects[index] = *after
					// A checkout deleted outside Hearth surfaces here first.
					d.closeMissingWorktreeResources()
					d.rereadChatsOfChangedCheckouts()
				}
				if icon := d.projectIcons[before.Project.ID]; icon != nil {
					d.projectIcons[before.Project.ID] = &desktopProjectIcon{source: icon.source}
				}
				d.window.Invalidate()
			})
		}
	}()
}
