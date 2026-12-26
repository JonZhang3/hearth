package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/plugins"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
)

// servicePluginSignInTimeout is how long the user has in the browser.
const servicePluginSignInTimeout = 10 * time.Minute

// ServicePlugins adds online services to every local agent: the official Skills
// for them, downloaded when the user connects one, and an MCP server that Hearth
// signs in to. Nothing about a plugin may keep a Chat from starting.
type ServicePlugins struct {
	services []plugins.Service
	storage  *SQLiteStorage
	skills   *SkillCatalog
	mcp      *McpSettings
	root     string // Holds a directory for each downloaded version.
	changed  func()

	// writes runs one change to a plugin at a time. mu only guards the fields
	// below, and is never held during a call to mcp, whose events come back here.
	writes  KeyedOperationQueue
	links   sync.Mutex // Held while the links in a Codex home change.
	workers sync.WaitGroup
	mu      sync.Mutex
	closed  bool
	added   map[string]servicePluginRecord
	jobs    map[string]*servicePluginJob
	// failures are the reasons shown until the user tries again.
	failures map[string]string
	checks   map[string]servicePluginCheck
	damaged  map[string]bool
	// found are the user's own servers for the services, by where the last scan
	// found them and then by service.
	found map[string]map[string][]c.ServiceDuplicate
	scans sync.Mutex // Held during a scan.
	// asks are the calls of tools that wait for the user outside a Chat, oldest
	// first. asked tells that they changed.
	asks  []*servicePluginAsk
	asked func()
}

// servicePluginJob is a connection the user is making.
type servicePluginJob struct {
	state  string
	cancel context.CancelFunc
}

// servicePluginCheck is what is known about the newest version.
type servicePluginCheck struct {
	at     time.Time
	failed bool
	latest servicePluginVersion
	// permissions are what the user has to accept before latest is used. Its
	// files are downloaded by then.
	permissions []c.ServicePluginPermission
}

func servicePluginError(code, message string) error {
	return &c.RuntimeError{Code: code, Message: message}
}

// NewServicePlugins loads the plugins the user added and gives them to the
// agents through skills and mcp.
func NewServicePlugins(ctx context.Context, services []plugins.Service, storage *SQLiteStorage, skills *SkillCatalog, mcp *McpSettings, root string, changed, asked func()) (*ServicePlugins, error) {
	p := &ServicePlugins{services: services, storage: storage, skills: skills, mcp: mcp, root: root, changed: changed, asked: asked,
		added: map[string]servicePluginRecord{}, jobs: map[string]*servicePluginJob{}, failures: map[string]string{}, checks: map[string]servicePluginCheck{}, damaged: map[string]bool{}, found: map[string]map[string][]c.ServiceDuplicate{}}
	records, err := storage.ListServicePlugins(ctx)
	if err != nil {
		return nil, err
	}
	var connections []mcpManagedRecord
	for _, record := range records {
		service, ok := p.service(record.id)
		if !ok {
			continue // A newer Hearth added it.
		}
		p.added[record.id] = record
		connections = append(connections, connectionServer(service, record))
	}
	mcp.AttachConnections(connections)
	mcp.askTool = p.ask
	p.removeUnusedFolders()
	skills.services = p
	return p, nil
}

// Close ends connections the user has not finished.
func (p *ServicePlugins) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	for _, job := range p.jobs {
		job.cancel()
	}
	p.mu.Unlock()
	p.workers.Wait()
}

func (p *ServicePlugins) service(id string) (plugins.Service, bool) {
	i := slices.IndexFunc(p.services, func(service plugins.Service) bool { return service.ID == id })
	if i < 0 {
		return plugins.Service{}, false
	}
	return p.services[i], true
}

// connectionServer is the MCP server of a plugin, with what the user allows.
func connectionServer(service plugins.Service, record servicePluginRecord) mcpManagedRecord {
	server := mcpManagedRecord{ID: record.connection.id, Name: service.Name, Plugin: service.ID, Service: service, Own: record.own, Tools: record.tools,
		Config: c.McpConfig{Type: "http", URL: service.Endpoint}}
	if record.connection.access != c.ServiceAccessWrite {
		server.ReadOnly = service.ReadOnlyQuery
	}
	return server
}

// Handle answers the "plugins." requests.
func (p *ServicePlugins) Handle(ctx context.Context, request c.Request) (any, error) {
	if p == nil {
		return nil, servicePluginError("PLUGINS_UNAVAILABLE", "Plugins could not be loaded.")
	}
	switch request.Method {
	case "plugins.approvals":
		return p.approvals(), nil
	case "plugins.answer":
		return nil, p.answer(request.Params)
	}
	var in c.ServicePluginRequest
	if err := json.Unmarshal(request.Params, &in); err != nil {
		return nil, servicePluginError("INVALID_REQUEST", "Invalid plugin request.")
	}
	if request.Method == "plugins.list" {
		return p.List(ctx), nil
	}
	if request.Method == "plugins.checkUpdates" {
		p.CheckUpdates(ctx)
		return p.List(ctx), nil
	}
	if request.Method == "plugins.scan" {
		p.scan(ctx)
		return p.List(ctx), nil
	}
	service, ok := p.service(in.ID)
	if !ok {
		return nil, servicePluginError("PLUGIN_NOT_FOUND", "This plugin is not available.")
	}
	var err error
	switch request.Method {
	case "plugins.connect":
		p.connect(service)
	case "plugins.cancel":
		p.cancel(service)
	default:
		_, err = p.writes.Run(service.ID, func() (any, error) {
			p.mu.Lock()
			record, added := p.added[service.ID]
			p.mu.Unlock()
			if !added {
				return nil, servicePluginError("PLUGIN_NOT_FOUND", "This plugin was not added.")
			}
			return nil, p.change(ctx, request.Method, service, record, in)
		})
	}
	if err != nil {
		return nil, err
	}
	return p.view(ctx, service), nil
}

// change edits a plugin the user added. It runs one at a time for each plugin.
func (p *ServicePlugins) change(ctx context.Context, method string, service plugins.Service, record servicePluginRecord, in c.ServicePluginRequest) error {
	switch method {
	case "plugins.update":
		return p.update(ctx, service, record, in.Confirmed)
	case "plugins.restore":
		return p.restore(ctx, service, record)
	case "plugins.repair":
		version, err := p.skills.downloadPlugin(ctx, service, record.version.Commit, p.folder(service.ID))
		if err != nil {
			return pluginDownloadError(err)
		}
		record.version = version
		return p.save(ctx, service, record)
	case "plugins.setSkillEnabled":
		if !slices.Contains(record.version.skills(), in.Skill) {
			return servicePluginError("INVALID_REQUEST", "Unknown Skill.")
		}
		record.disabled = slices.DeleteFunc(slices.Clone(record.disabled), func(name string) bool { return name == in.Skill })
		if !in.Enabled {
			record.disabled = append(record.disabled, in.Skill)
			slices.Sort(record.disabled)
		}
		return p.save(ctx, service, record)
	case "plugins.setAccess":
		return p.setAccess(ctx, service, record, in.Access)
	case "plugins.setToolPermission":
		tools, err := record.tools.withPermission(in.Tool, in.Group, in.Permission)
		if err != nil {
			return err
		}
		record.tools = tools
		return p.saveServer(ctx, service, record)
	case "plugins.setOwn":
		record.own = in.Own
		return p.saveServer(ctx, service, record)
	case "plugins.disconnect":
		return p.mcp.signOutConnection(ctx, record.connection.id)
	case "plugins.remove":
		return p.remove(ctx, service, record)
	}
	return servicePluginError("METHOD_NOT_FOUND", "Unknown plugin operation.")
}

// connect adds the plugin and signs in to its service, or only signs in again
// if it is there already. The plugin is not added unless both succeed.
func (p *ServicePlugins) connect(service plugins.Service) {
	p.mu.Lock()
	if p.jobs[service.ID] != nil || p.closed {
		p.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &servicePluginJob{state: c.ServicePluginDownloading, cancel: cancel}
	record, added := p.added[service.ID]
	if added {
		job.state = c.ServicePluginSigningIn
	}
	p.jobs[service.ID] = job
	delete(p.failures, service.ID)
	p.workers.Go(func() {
		defer cancel()
		failure := p.runConnect(ctx, job, service, record, added)
		p.mu.Lock()
		if p.jobs[service.ID] == job { // Otherwise the user canceled it.
			delete(p.jobs, service.ID)
			if failure != "" {
				p.failures[service.ID] = failure
			}
		}
		p.mu.Unlock()
		p.changed()
	})
	p.mu.Unlock()
	p.changed()
}

// runConnect returns why connecting did not finish.
func (p *ServicePlugins) runConnect(ctx context.Context, job *servicePluginJob, service plugins.Service, record servicePluginRecord, added bool) string {
	if !added {
		version, err := p.skills.downloadPlugin(ctx, service, "", p.folder(service.ID))
		if err != nil {
			return skillUpdateReason(err)
		}
		access := c.ServiceAccessWrite
		if len(service.ReadOnlyQuery) > 0 {
			access = c.ServiceAccessRead
		}
		record = servicePluginRecord{id: service.ID, version: version, addedAt: time.Now().UTC().Format(time.RFC3339),
			connection: serviceConnection{id: uuid.NewString(), service: service.ID, host: service.Host(), access: access}}
		p.mu.Lock()
		job.state = c.ServicePluginSigningIn
		p.mu.Unlock()
		p.changed()
	}
	signInCtx, cancel := context.WithTimeout(ctx, servicePluginSignInTimeout)
	defer cancel()
	server := connectionServer(service, record)
	session, err := p.mcp.signIn(signInCtx, server)
	if err != nil {
		log.Printf("Connect %s: %v", service.Name, err)
		return c.ServicePluginSignInFailed
	}
	p.mu.Lock()
	current := p.jobs[service.ID] == job
	job.cancel = func() {} // It is too late to cancel.
	p.mu.Unlock()
	if !current {
		return ""
	}
	_, err = p.writes.Run(service.ID, func() (any, error) {
		// The user can change or remove the plugin while the browser is open.
		p.mu.Lock()
		latest, present := p.added[service.ID]
		p.mu.Unlock()
		if added && !present {
			return nil, nil
		}
		if added {
			record = latest
		}
		server = connectionServer(service, record)
		server.OAuth = session
		if !added {
			if err := p.save(ctx, service, record); err != nil {
				return nil, err
			}
		}
		if err := p.mcp.saveConnection(ctx, server); err != nil {
			if !added {
				_ = p.remove(ctx, service, record)
			}
			return nil, err
		}
		return nil, nil
	})
	if err != nil {
		log.Printf("Connect %s: %v", service.Name, err)
		return c.ServicePluginStorageFailed
	}
	return ""
}

// cancel ends the connection the user is making.
func (p *ServicePlugins) cancel(service plugins.Service) {
	p.mu.Lock()
	if job := p.jobs[service.ID]; job != nil {
		job.cancel()
		delete(p.jobs, service.ID)
	}
	p.mu.Unlock()
	p.changed()
}

// save stores record, puts the files its agents read in place, and tells
// everyone.
func (p *ServicePlugins) save(ctx context.Context, service plugins.Service, record servicePluginRecord) error {
	if err := p.prepare(service, record); err != nil {
		return err
	}
	if err := p.storage.SaveServicePlugin(ctx, record); err != nil {
		return err
	}
	p.mu.Lock()
	p.added[service.ID] = record
	delete(p.damaged, service.ID)
	p.mu.Unlock()
	p.linkCodexSkills()
	p.changed()
	return nil
}

// remove signs out, takes the plugin from every agent and forgets it. Its files
// go with the next start, as a running Chat may still read them.
func (p *ServicePlugins) remove(ctx context.Context, service plugins.Service, record servicePluginRecord) error {
	p.mcp.removeConnection(ctx, record.connection.id)
	if err := p.storage.DeleteServicePlugin(ctx, record); err != nil {
		return err
	}
	p.mu.Lock()
	delete(p.added, service.ID)
	delete(p.checks, service.ID)
	delete(p.failures, service.ID)
	delete(p.damaged, service.ID)
	p.mu.Unlock()
	p.linkCodexSkills()
	p.changed()
	return nil
}

func pluginDownloadError(err error) error {
	return servicePluginError("PLUGIN_DOWNLOAD_FAILED", skillUpdateReason(err))
}

// update moves the plugin to the newest version. If that one may do more than
// the present one, nothing changes until the user confirms its commit.
func (p *ServicePlugins) update(ctx context.Context, service plugins.Service, record servicePluginRecord, confirmed string) error {
	p.mu.Lock()
	check := p.checks[service.ID]
	p.mu.Unlock()
	if confirmed == "" || check.latest.Commit != confirmed || len(check.permissions) == 0 {
		latest, err := p.skills.downloadPlugin(ctx, service, "", p.folder(service.ID))
		if err != nil {
			return pluginDownloadError(err)
		}
		permissions, err := addedPluginPermissions(p.versionFolder(service.ID, record.version), record.version, p.versionFolder(service.ID, latest), latest)
		if err != nil {
			return err
		}
		check = servicePluginCheck{at: time.Now(), latest: latest, permissions: permissions}
		if len(permissions) > 0 && latest.Commit != confirmed {
			p.mu.Lock()
			p.checks[service.ID] = check
			p.mu.Unlock()
			p.changed()
			return nil
		}
	}
	if check.latest.Tree != record.version.Tree {
		previous := record.version
		record.previous, record.version = &previous, check.latest
		if err := p.save(ctx, service, record); err != nil {
			return err
		}
	}
	p.mu.Lock()
	p.checks[service.ID] = servicePluginCheck{at: check.at, latest: check.latest}
	p.mu.Unlock()
	return nil
}

// restore goes back to the version before the last update, which is still on
// disk. The version it leaves is offered as an update again.
func (p *ServicePlugins) restore(ctx context.Context, service plugins.Service, record servicePluginRecord) error {
	if record.previous == nil {
		return servicePluginError("INVALID_REQUEST", "There is no previous version.")
	}
	left := record.version
	record.version, record.previous = *record.previous, nil
	if verifyPluginFolder(p.versionFolder(service.ID, record.version), service, record.version) != nil {
		if _, err := p.skills.downloadPlugin(ctx, service, record.version.Commit, p.folder(service.ID)); err != nil {
			return pluginDownloadError(err)
		}
	}
	if err := p.save(ctx, service, record); err != nil {
		return err
	}
	p.mu.Lock()
	if p.checks[service.ID].latest.Commit == "" {
		p.checks[service.ID] = servicePluginCheck{latest: left}
	}
	p.mu.Unlock()
	return nil
}

// CheckUpdates asks each service for its tools, and for the newest version of
// its plugin at most every few hours. It downloads no files.
func (p *ServicePlugins) CheckUpdates(ctx context.Context) {
	if p == nil {
		return
	}
	var wg sync.WaitGroup
	for _, service := range p.services {
		p.mu.Lock()
		_, added := p.added[service.ID]
		check := p.checks[service.ID]
		p.mu.Unlock()
		wg.Go(func() { p.refreshTools(ctx, service) })
		lifetime := skillUpdateLifetime
		if check.failed {
			lifetime = skillUpdateRetry
		}
		if !added || time.Since(check.at) < lifetime {
			continue
		}
		wg.Go(func() {
			latest, err := p.latestVersion(ctx, service)
			p.mu.Lock()
			defer p.mu.Unlock()
			check := p.checks[service.ID]
			check.at, check.failed = time.Now(), err != nil
			if err != nil {
				log.Printf("Check %s for updates: %v", service.Name, err)
			} else if check.latest.Tree != latest.Tree {
				check.latest, check.permissions = latest, nil
			}
			if _, added := p.added[service.ID]; added {
				p.checks[service.ID] = check
			}
		})
	}
	wg.Wait()
	p.changed()
}

func (p *ServicePlugins) latestVersion(ctx context.Context, service plugins.Service) (servicePluginVersion, error) {
	ctx, cancel := context.WithTimeout(ctx, skillUpdateTimeout)
	defer cancel()
	repo, err := p.skills.openSkillRepository(ctx, skillLockEntry{Source: service.Repository})
	if err != nil {
		return servicePluginVersion{}, err
	}
	defer repo.close()
	return repo.pluginVersion(ctx)
}

// folder holds the plugin's versions.
func (p *ServicePlugins) folder(id string) string { return filepath.Join(p.root, id) }

func (p *ServicePlugins) versionFolder(id string, version servicePluginVersion) string {
	return filepath.Join(p.folder(id), version.folder())
}

// prepare writes the directory the agents read, which leaves out the Skills
// turned off.
func (p *ServicePlugins) prepare(service plugins.Service, record servicePluginRecord) error {
	source := p.versionFolder(service.ID, record.version)
	return writePluginFolder(p.folder(service.ID), service, record.version.without(record.disabled), func(file servicePluginFile) ([]byte, error) {
		return os.ReadFile(filepath.Join(source, filepath.FromSlash(file.Path)))
	})
}

// removeUnusedFolders deletes the versions nothing refers to. It runs before
// any agent can start.
func (p *ServicePlugins) removeUnusedFolders() {
	used := map[string]bool{}
	for id, record := range p.added {
		used[p.versionFolder(id, record.version)] = true
		used[p.versionFolder(id, record.version.without(record.disabled))] = true
		if record.previous != nil {
			used[p.versionFolder(id, *record.previous)] = true
		}
	}
	for _, service := range p.services {
		entries, _ := os.ReadDir(p.folder(service.ID))
		for _, entry := range entries {
			if folder := filepath.Join(p.folder(service.ID), entry.Name()); !used[folder] {
				if err := os.RemoveAll(folder); err != nil {
					log.Printf("Remove an old plugin version: %v", err)
				}
			}
		}
	}
}

// AuthorizationChanged follows the sign-ins of the plugins' servers. It is
// called with the MCP settings locked.
func (p *ServicePlugins) AuthorizationChanged(state c.McpAuthorizationResult) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, record := range p.added {
		if record.connection.id != state.ManagedID || p.closed {
			continue
		}
		p.workers.Go(func() {
			if state.State == "authorized" {
				service, _ := p.service(id)
				ctx, cancel := context.WithTimeout(context.Background(), 2*servicePluginToolsTimeout)
				defer cancel()
				p.refreshAccount(ctx, service)
				p.refreshTools(ctx, service)
			}
			p.changed()
		})
	}
}

// refreshAccount asks the service whose sign-in it is. The plugin works without
// the name, so a failure only leaves it out.
func (p *ServicePlugins) refreshAccount(ctx context.Context, service plugins.Service) {
	if service.AccountURL == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	_, _ = p.writes.Run(service.ID, func() (any, error) {
		p.mu.Lock()
		record, added := p.added[service.ID]
		p.mu.Unlock()
		if !added {
			return nil, nil
		}
		server, _ := p.mcp.connection(ctx, record.connection.id)
		if server.OAuth == nil {
			return nil, nil
		}
		account, name, err := readServiceAccount(ctx, service.AccountURL, server.OAuth.Token)
		if err != nil {
			log.Printf("Read the %s account: %v", service.Name, err)
			return nil, nil
		}
		if account == record.connection.accountID && name == record.connection.accountName {
			return nil, nil
		}
		record.connection.accountID, record.connection.accountName = account, name
		return nil, p.save(ctx, service, record)
	})
}

// readServiceAccount lists the organizations the token is for.
func readServiceAccount(ctx context.Context, address string, token *oauth2.Token) (id, name string, err error) {
	target, err := url.Parse(address)
	if err != nil {
		return "", "", err
	}
	client := mcpOAuthHTTPClient(mcpIsLoopback(target.Hostname()))
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", "", err
	}
	token.SetAuthHeader(request)
	response, err := client.Do(request)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return "", "", errors.New(response.Status)
	}
	var organizations []struct{ ID, Name string }
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&organizations); err != nil {
		return "", "", err
	}
	var ids, names []string
	for _, organization := range organizations {
		ids, names = append(ids, organization.ID), append(names, organization.Name)
	}
	return strings.Join(ids, ","), strings.Join(names, ", "), nil
}

// List describes every plugin Hearth offers.
func (p *ServicePlugins) List(ctx context.Context) []c.ServicePlugin {
	list := []c.ServicePlugin{}
	for _, service := range p.services {
		list = append(list, p.view(ctx, service))
	}
	return list
}

// view describes one plugin.
func (p *ServicePlugins) view(ctx context.Context, service plugins.Service) c.ServicePlugin {
	p.mu.Lock()
	record, added := p.added[service.ID]
	check := p.checks[service.ID]
	view := c.ServicePlugin{ID: service.ID, Name: service.Name, Category: service.Category, Developer: service.Developer, License: service.License,
		Repository: service.Repository, Endpoint: service.Endpoint, State: c.ServicePluginAvailable, Failure: p.failures[service.ID], ReadOnlyOption: len(service.ReadOnlyQuery) > 0, Own: p.ownServers(service.ID, record.own), Skills: []c.ServicePluginSkill{}}
	job := ""
	if p.jobs[service.ID] != nil {
		job = p.jobs[service.ID].state
	}
	p.mu.Unlock()
	if !added {
		for _, name := range service.Skills {
			view.Skills = append(view.Skills, c.ServicePluginSkill{Name: name, Enabled: true})
		}
	} else {
		view.Account, view.Access = record.connection.accountName, record.connection.access
		view.Tools = record.tools.views()
		version := record.version.ServicePluginVersion
		view.Version = &version
		if record.previous != nil {
			previous := record.previous.ServicePluginVersion
			view.Previous = &previous
		}
		if check.latest.Commit != "" && check.latest.Tree != record.version.Tree {
			view.Update = &c.ServicePluginUpdate{ServicePluginVersion: check.latest.ServicePluginVersion, Permissions: check.permissions}
		}
		view.State = c.ServicePluginSignInRequired
		if server, state := p.mcp.connection(ctx, record.connection.id); state == "unauthorized" {
			view.State = c.ServicePluginDisconnected
		} else if state == "authorizing" {
			view.State = c.ServicePluginSigningIn
		} else if server.OAuth != nil && state == "authorized" {
			view.State = c.ServicePluginConnected
		}
		view.Damaged = p.verify(service, record) != nil
		view.Skills = p.skillViews(ctx, service, record)
	}
	if job != "" {
		view.State = job
	}
	return view
}

func (p *ServicePlugins) skillViews(ctx context.Context, service plugins.Service, record servicePluginRecord) []c.ServicePluginSkill {
	descriptions := map[string]discoveredSkill{}
	for _, skill := range scanSkillRoot(ctx, skillRoot{path: filepath.Join(p.versionFolder(service.ID, record.version), pluginSkillsFolder)}) {
		descriptions[skill.folder] = skill
	}
	owners := p.skills.userSkillOwners(ctx)
	views := []c.ServicePluginSkill{}
	for _, name := range record.version.skills() {
		view := c.ServicePluginSkill{Name: name, Description: descriptions[name].description, Enabled: !slices.Contains(record.disabled, name)}
		if view.Enabled {
			view.Shadowed = owners[strings.ToLower(mcpFirst(descriptions[name].name, name))]
		}
		views = append(views, view)
	}
	return views
}

// verify checks the files the agents read.
func (p *ServicePlugins) verify(service plugins.Service, record servicePluginRecord) error {
	version := record.version.without(record.disabled)
	err := verifyPluginFolder(p.versionFolder(service.ID, version), service, version)
	p.mu.Lock()
	defer p.mu.Unlock()
	if err == nil {
		delete(p.damaged, service.ID)
	} else {
		p.damaged[service.ID] = true
	}
	return err
}

// servicePluginSkills is what an agent gets of one plugin.
type servicePluginSkills struct {
	plugin string
	dir    string // The plugin's directory, with a manifest and "skills".
	skills []discoveredSkill
}

// launchSkills returns the Skills for a new launch. A plugin whose files changed
// is left out, and the plugin page offers to download it again.
func (p *ServicePlugins) launchSkills(ctx context.Context) []servicePluginSkills {
	if p == nil {
		return nil
	}
	var sets []servicePluginSkills
	for _, service := range p.services {
		p.mu.Lock()
		record, added := p.added[service.ID]
		known := p.damaged[service.ID]
		p.mu.Unlock()
		if !added {
			continue
		}
		if err := p.verify(service, record); err != nil {
			log.Printf("Leave out the Skills of %s: %v", service.Name, err)
			if !known {
				p.changed()
			}
			continue
		}
		set := servicePluginSkills{plugin: service.ID, dir: p.versionFolder(service.ID, record.version.without(record.disabled))}
		set.skills = scanSkillRoot(ctx, skillRoot{filepath.Join(set.dir, pluginSkillsFolder), "plugin", service.Name})
		if len(set.skills) > 0 {
			sets = append(sets, set)
		}
	}
	return sets
}

// revision identifies what plugins give a launch, so that a Provider kept from
// before a change is started again.
func (p *ServicePlugins) revision() string {
	if p == nil {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var parts []string
	for id, record := range p.added {
		if !p.damaged[id] {
			parts = append(parts, path.Join(id, record.version.without(record.disabled).folder()))
		}
		for _, entry := range record.own {
			parts = append(parts, path.Join(id, "own", entry.ProviderInstanceID))
		}
		for _, tool := range record.tools.unprompted() {
			parts = append(parts, path.Join(id, "unprompted", tool))
		}
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

// owns reports whether file belongs to a plugin.
func (p *ServicePlugins) owns(file string) bool {
	if p == nil || file == "" {
		return false
	}
	root, err := filepath.EvalSymlinks(p.root)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, file)
	return err == nil && filepath.IsLocal(rel)
}
