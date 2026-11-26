package main

import (
	"context"
	"reflect"
	"slices"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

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
					d.toasts.Show(u.ToastError, before.Project.Name, u.ToastOptions{Description: d.tr.UserError(err, "userErrors.project")})
					return
				}
				if after != nil {
					d.data.Projects[index] = *after
					// A checkout deleted outside Hearth surfaces here first.
					d.closeMissingWorktreeResources()
				}
				if icon := d.projectIcons[before.Project.ID]; icon != nil {
					d.projectIcons[before.Project.ID] = &desktopProjectIcon{source: icon.source}
				}
				d.window.Invalidate()
			})
		}
	}()
}
