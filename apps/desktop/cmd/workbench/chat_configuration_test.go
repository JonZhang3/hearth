package main

import (
	"strings"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A new Chat on an SSH host starts with the model last used, but what an Agent
// may do without asking is decided for each host: permissions granted on this
// machine must not reach another one, nor a host's choices this machine.
func TestPermissionsChosenForOneHostStayThere(t *testing.T) {
	models := []c.ProviderModel{
		{ID: "large", IsDefault: true, Availability: "available"},
		{ID: "small", Availability: "available"},
	}
	catalog := []c.ChatConfigurationProvider{{InstanceID: "codex", Kind: "codex", Enabled: true, Snapshot: &c.ProviderSnapshot{Status: "ready", Models: models}}}
	root, report := t.TempDir(), func(err error) { t.Error(err) }
	d := &desktop{preferences: app.OpenPreferences(root, report), data: chatHostsFixture("server", "other")}
	d.preferences.Update(func(p *app.Preferences) {
		p.LastChatProvider = "codex"
		p.ChatSelections = map[string]app.ChatSelectionPreference{"codex": {ModelID: "small", RuntimeMode: "full-access", AutoAcceptPermissions: true}}
	})
	start := func(host string) c.ChatThreadConfigurationInput {
		view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: host, WorktreeID: "on-" + host}}}
		view.configuration.remoteCatalog = catalog
		view.configuration.busy = true // Keep the choice here instead of sending it.
		d.selectRemoteChatModel(view, host, nil)
		if view.configuration.desired == nil {
			t.Fatal("a new Chat on the host started without a model")
		}
		return *view.configuration.desired
	}
	first := start("server")
	if first.ModelID != "small" || *first.RuntimeMode != "provider-default" || *first.AutoAcceptPermissions {
		t.Fatalf("the host got this machine's permissions or lost its model: %+v", first)
	}

	server, provider, model := "server", "codex", "large"
	d.rememberChatSelection(c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &server}, c.ChatThread{},
		c.ChatThread{ProviderInstanceID: &provider, ModelID: &model, RuntimeMode: "auto"}, 1)
	if err := d.preferences.Flush(); err != nil {
		t.Fatal(err)
	}
	d.preferences = app.OpenPreferences(root, report) // Hearth restarts.
	if again := start("server"); again.ModelID != "large" || *again.RuntimeMode != "auto" {
		t.Fatalf("the host's own choice was not kept: %+v", again)
	}
	if other := start("other"); other.ModelID != "small" || *other.RuntimeMode != "provider-default" {
		t.Fatalf("another host got the choice made for the first: %+v", other)
	}
	if local := d.preferences.Current.ChatSelections["codex"]; local.ModelID != "small" || local.RuntimeMode != "full-access" {
		t.Fatalf("a choice made for a host changed this machine's: %+v", local)
	}
}

// chatHostsFixture is a Project with a Worktree "here" on this machine and one
// named "on-<host>" on each SSH host.
func chatHostsFixture(hosts ...string) *app.ActivatedProjects {
	var bindings []c.ProjectHostBinding
	worktrees := []c.Worktree{{ID: "here"}}
	for _, host := range hosts {
		id := "binding-" + host
		bindings = append(bindings, c.ProjectHostBinding{ID: id, Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &host}})
		worktrees = append(worktrees, c.Worktree{ID: "on-" + host, BindingID: &id})
	}
	return &app.ActivatedProjects{Projects: []c.ProjectWithWorktrees{{HostBindings: &bindings, Worktrees: worktrees}}}
}

// An unsent Chat can move while a host's models are still being read. That
// host's model and permissions must not reach the place it moved to, where it
// starts as a new Chat there would.
func TestMovedChatStartsLikeANewOneWhereItRuns(t *testing.T) {
	catalog := []c.ChatConfigurationProvider{{InstanceID: "codex", Kind: "codex", Enabled: true, Snapshot: &c.ProviderSnapshot{Status: "ready", Models: []c.ProviderModel{
		{ID: "large", IsDefault: true, Availability: "available"}, {ID: "small", Availability: "available"},
	}}}}
	d := &desktop{preferences: app.OpenPreferences(t.TempDir(), func(err error) { t.Error(err) }), data: chatHostsFixture("server", "other")}
	d.chat.catalog = catalog
	d.preferences.Update(func(p *app.Preferences) {
		p.LastChatProvider = "codex"
		p.ChatSelections = map[string]app.ChatSelectionPreference{"codex": {ModelID: "small", RuntimeMode: "auto"}}
		p.HostChatSelections = map[string]app.HostChatSelections{"server": {LastProvider: "codex", Selections: map[string]app.ChatSelectionPreference{"codex": {ModelID: "large", RuntimeMode: "full-access"}}}}
	})
	view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "thread", WorktreeID: "on-server"}}}
	view.configuration.remoteCatalog = catalog
	view.configuration.busy = true // Keep the choice here instead of sending it.
	for _, worktree := range []string{"on-other", "here"} {
		view.snapshot.Thread.WorktreeID = worktree
		if d.selectRemoteChatModel(view, "server", nil); view.configuration.desired != nil {
			t.Fatalf("a Chat moved to %q got the choice made for the host it left: %+v", worktree, view.configuration.desired)
		}
	}
	d.selectLocalChatModel(view)
	if chosen := view.configuration.desired; chosen == nil || chosen.ModelID != "small" || *chosen.RuntimeMode != "auto" {
		t.Fatalf("a Chat back on this machine did not start with its model: %+v", chosen)
	}
}

// Looking at another host in the Composer's picker must not connect to it,
// which can ask for a password. A Worktree or a base chosen there must belong
// to that host's repository, whichever Worktree the Chat is in.
func TestBrowsedHostIsNotConnectedAndKeepsItsOwnRepository(t *testing.T) {
	d := &desktop{data: chatHostsFixture("server", "other")}
	project := d.data.Projects[0]
	project.Project.VCS = "git"
	for i := range project.Worktrees {
		project.Worktrees[i].Availability = "available"
	}
	d.sshAuth.connections = map[string]c.SSHConnectionState{"server": {Status: "disconnected"}, "other": {Status: "error"}}
	thread := c.ChatThread{ID: "thread", WorktreeID: "here"}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: thread}, draft: app.NewChatDraftOwner(nil, thread)}
	places := d.composerPlaces(project)
	for _, host := range []string{"server", "other"} {
		picker := composerWorktreePicker{ready: true, place: "binding-" + host, fresh: true}
		// Without a client, any request made here ends the test.
		d.presentComposerWorktrees(&picker, view, project, project.Worktrees[0], places)
		if len(d.chat.composerBranches) != 0 || len(d.chat.composerBases) != 0 {
			t.Fatalf("browsing %s asked the host for its branches", host)
		}
		if len(picker.worktrees) != 1 || picker.worktrees[0].worktree.ID != "on-"+host || picker.anchor.ID != "on-"+host {
			t.Fatalf("%s offered another repository: %+v", host, picker.worktrees)
		}
	}
	// This computer is one place, however many of the Project's folders are on it.
	bindings := *project.HostBindings
	for _, folder := range []string{"web", "api"} {
		bindings = append(bindings, c.ProjectHostBinding{ID: folder, Host: c.ExecutionHost{Kind: "local"}, VCS: "git"})
		project.Worktrees = append(project.Worktrees, c.Worktree{ID: "in-" + folder, BindingID: &folder, Availability: "available", IsMainWorktree: true})
	}
	project.HostBindings = &bindings
	if places = d.composerPlaces(project); len(places) != 3 || places[0].host != "" {
		t.Fatalf("places: %+v", places)
	}
	for _, worktree := range project.Worktrees {
		if local := composerPlaceOf(project, worktree, places) == places[0].id; local == strings.HasPrefix(worktree.ID, "on-") {
			t.Fatalf("%s is at the wrong place", worktree.ID)
		}
	}
}
