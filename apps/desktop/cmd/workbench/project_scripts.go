package main

import (
	"context"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

// projectScriptList is the desktop's copy of a Project's saved commands. The
// commands menu, the Commands dialog, Project settings and the command editor
// all read it, so a change made in one shows in the others.
type projectScriptList struct {
	items   []c.ScriptDefinition
	loaded  bool
	loading bool
	// failure is the last read's error, cleared by the next successful one.
	failure error
	request uint64
}

// projectScripts returns a Project's list, starting its first read.
func (d *desktop) projectScripts(project string) *projectScriptList {
	if d.scriptLists == nil {
		d.scriptLists = map[string]*projectScriptList{}
	}
	list := d.scriptLists[project]
	if list == nil {
		list = &projectScriptList{}
		d.scriptLists[project] = list
		d.reloadProjectScripts(project)
	}
	return list
}

// reloadProjectScripts reads a Project's commands again, after they changed
// or when a view that shows them opens. An earlier read still in flight is
// superseded.
func (d *desktop) reloadProjectScripts(project string) {
	list := d.scriptLists[project]
	if list == nil {
		d.projectScripts(project)
		return
	}
	list.request++
	request := list.request
	list.loading = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		items, err := d.client.ListScripts(ctx, project)
		mygo.RunOnMain(func() {
			if d.scriptLists[project] != list || list.request != request {
				return
			}
			list.loading, list.failure = false, err
			if err == nil {
				list.items, list.loaded = items, true
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

// forgetProjectScripts drops a removed Project's list.
func (d *desktop) forgetProjectScripts(project string) {
	delete(d.scriptLists, project)
}
