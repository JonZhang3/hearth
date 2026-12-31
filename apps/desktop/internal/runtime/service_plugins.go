package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/plugins"
	"github.com/JonZhang3/hearth/apps/desktop/internal/realpath"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"
)

// servicePluginSignInTimeout is how long the user has in the browser.
const servicePluginSignInTimeout = 10 * time.Minute

// ServicePlugins adds online services to every local agent: the official Skills
// for them, downloaded when the user connects one, and an MCP server that Hearth
// signs in to. Nothing about a plugin may keep a Chat from starting.
type ServicePlugins struct {
	server *plugins.Server // Nil in tests that need none.
	// builtin returns the plugins that are part of the app.
	builtin func(language string) []plugins.Service
	storage *SQLiteStorage
	skills  *SkillCatalog
	mcp     *McpSettings
	root    string // Holds a directory for each downloaded version.
	changed func()

	// writes runs one change to a plugin at a time. mu only guards the fields
	// below, and is never held during a call to mcp, whose events come back here.
	writes  KeyedOperationQueue
	reads   KeyedOperationQueue // One at a time for what readInfo reads.
	links   sync.Mutex          // Held while the links in a Codex home change.
	workers sync.WaitGroup
	mu      sync.Mutex
	closed  bool
	// services are what offered returns. catalog is what they come from.
	services []plugins.Service
	catalog  savedPluginCatalog
	// catalogAt, catalogLanguage and catalogFailure are of the last refresh, and
	// refreshing is held during one.
	catalogAt       time.Time
	catalogLanguage string
	catalogFailure  string
	refreshing      sync.Mutex
	catalogFile     string
	catalogWrites   sync.Mutex
	added           map[string]servicePluginRecord
	jobs            map[string]*servicePluginJob
	// downloads are the versions of plugins whose sign-in has not succeeded yet.
	// The next attempt uses them again.
	downloads map[string]servicePluginVersion
	// failures are the reasons shown until the user tries again.
	failures map[string]string
	checks   map[string]servicePluginCheck
	damaged  map[string]bool
	// resources are what the accounts can reach, as last read.
	resources map[string]*c.ServiceResources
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
	state   string
	account string // The one to sign in to again, or empty for a new one.
	// code is what the user has to type on the service's page.
	code   *c.ServicePluginCode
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
func NewServicePlugins(ctx context.Context, server *plugins.Server, builtin func(language string) []plugins.Service, storage *SQLiteStorage, skills *SkillCatalog, mcp *McpSettings, root string, changed, asked func()) (*ServicePlugins, error) {
	p := &ServicePlugins{server: server, builtin: builtin, catalogFile: filepath.Join(root, "catalog.json"), storage: storage, skills: skills, mcp: mcp, root: root, changed: changed, asked: asked,
		added: map[string]servicePluginRecord{}, jobs: map[string]*servicePluginJob{}, downloads: map[string]servicePluginVersion{}, failures: map[string]string{}, checks: map[string]servicePluginCheck{}, damaged: map[string]bool{}, resources: map[string]*c.ServiceResources{}, found: map[string]map[string][]c.ServiceDuplicate{}}
	records, err := storage.ListServicePlugins(ctx)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		p.added[record.id] = record
	}
	p.loadCatalog()
	p.services = p.offer()
	var connections []mcpManagedRecord
	for _, record := range records {
		service, ok := p.service(record.id)
		if !ok {
			delete(p.added, record.id) // Hearth knows it no more.
			continue
		}
		connections = append(connections, connectionServers(service, record)...)
	}
	mcp.AttachConnections(connections)
	mcp.askTool, mcp.usedTool = p.ask, p.noteUse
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
	services := p.offered()
	i := slices.IndexFunc(services, func(service plugins.Service) bool { return service.ID == id })
	if i < 0 {
		return plugins.Service{}, false
	}
	return services[i], true
}

// connectionServers are the MCP servers of a plugin, one for each account, with
// what the user allows. If there are several, each name tells the account.
func connectionServers(service plugins.Service, record servicePluginRecord) []mcpManagedRecord {
	var servers []mcpManagedRecord
	aliases := map[string]bool{}
	for i, connection := range record.connections {
		server := mcpManagedRecord{ID: connection.id, Name: service.Name, Plugin: service.ID, Alias: "hearth_" + service.ID, Service: service, Own: record.own, Tools: record.tools,
			Config: c.McpConfig{Type: "http", URL: service.Endpoint}}
		server.ReadOnly = service.ReadOnlyOption() && connection.access != c.ServiceAccessWrite
		if len(record.connections) > 1 {
			number := strconv.Itoa(i + 1)
			server.Account = mcpFirst(connection.accountName, number)
			server.Name += " (" + server.Account + ")"
			// Not every name can be written this way.
			alias := server.Alias + "_" + serviceAccountAlias(connection.accountName)
			if strings.HasSuffix(alias, "_") || aliases[alias] {
				alias = server.Alias + "_" + number
			}
			server.Alias, aliases[alias] = alias, true
		}
		servers = append(servers, server)
	}
	return servers
}

// connectionServer is the server of one account.
func connectionServer(service plugins.Service, record servicePluginRecord, id string) mcpManagedRecord {
	for _, server := range connectionServers(service, record) {
		if server.ID == id {
			return server
		}
	}
	return mcpManagedRecord{}
}

// servicePlugins are the plugins of this computer, or nil.
func (s *SkillCatalog) servicePlugins() *ServicePlugins {
	if s == nil {
		return nil
	}
	return s.services
}

// describe tells an agent how it reaches an account of a plugin that a message
// picks: by the name of its MCP server, and by the names of the plugin's Skills.
// The text continues the line that names the plugin.
func (p *ServicePlugins) describe(plugin, account string, agent c.ProviderInstanceConfig) string {
	const gone = ": no longer connected in Hearth"
	if p == nil {
		return gone
	}
	service, ok := p.service(plugin)
	if !ok {
		return gone
	}
	p.mu.Lock()
	server := connectionServer(service, p.added[plugin], account)
	p.mu.Unlock()
	if server.ID == "" {
		return gone
	}
	text := fmt.Sprintf("\n  - MCP server: %q", server.Alias)
	// The user can pick a plugin and then change to such an agent.
	if slices.ContainsFunc(server.Own, func(own c.ServiceDuplicate) bool { return own.ProviderInstanceID == agent.InstanceID }) {
		text = "\n  - MCP server: your own connection to this service"
	}
	for _, set := range p.launchSkills(context.Background()) {
		if set.plugin != plugin {
			continue
		}
		if agent.Kind == "codex" || agent.Kind == "claude" {
			// They put the plugin's name before the names of its Skills.
			return text + fmt.Sprintf("\n  - Skills: names starting with %q", plugin+":")
		}
		var names []string
		for _, skill := range set.skills {
			names = append(names, strconv.Quote(skill.name))
		}
		return text + "\n  - Skills: " + strings.Join(names, ", ")
	}
	return text
}

// serviceAccountAlias is the part of a server's alias that stands for the
// account. It is short, as models limit a tool's whole name to 64 characters,
// and "hearth_notion_" with Notion's longest one takes 57 of them.
func serviceAccountAlias(name string) string {
	words := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') })
	alias := strings.Join(words, "_")
	return strings.TrimRight(alias[:min(len(alias), 7)], "_")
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
	case "plugins.used":
		return p.used(ctx, request.Params)
	case "plugins.usable":
		return p.usable(ctx, request.Params)
	}
	var in c.ServicePluginRequest
	if err := json.Unmarshal(request.Params, &in); err != nil {
		return nil, servicePluginError("INVALID_REQUEST", "Invalid plugin request.")
	}
	if request.Method == "plugins.readSkill" {
		return p.readSkill(in)
	}
	p.setLanguage(in.Language)
	if request.Method == "plugins.marks" {
		return p.marks(), nil
	}
	if request.Method == "plugins.list" {
		return p.List(ctx), nil
	}
	if request.Method == "plugins.refresh" {
		p.refreshCatalog(ctx)
		return p.List(ctx), nil
	}
	if request.Method == "plugins.checkUpdates" {
		p.CheckUpdates(ctx)
		return p.List(ctx), nil
	}
	if request.Method == "plugins.checkResources" {
		p.checkResources(ctx)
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
	case "plugins.open":
		err = p.readInfo(ctx, service)
	case "plugins.connect":
		err = p.connect(service, in.Account)
	case "plugins.cancel":
		p.cancel(service)
	default:
		_, err = p.writes.Run(service.ID, func() (any, error) {
			p.mu.Lock()
			record, added := p.added[service.ID]
			delete(p.failures, service.ID) // The user moved on.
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
		return p.setAccess(ctx, service, record, in.Account, in.Access)
	case "plugins.setToolPermission":
		tools, err := record.tools.withPermission(in.Tool, in.Group, in.Permission)
		if err != nil {
			return err
		}
		record.tools = tools
		return p.saveServers(ctx, service, record)
	case "plugins.setOwn":
		record.own = in.Own
		return p.saveServers(ctx, service, record)
	case "plugins.disconnect":
		if _, ok := record.connection(in.Account); !ok {
			return errServiceAccountUnknown
		}
		session, err := p.mcp.signOutConnection(ctx, in.Account)
		p.revoke(service, session)
		return err
	case "plugins.removeAccount":
		return p.removeAccount(ctx, service, record, in.Account)
	case "plugins.remove":
		return p.remove(ctx, service, record)
	}
	return servicePluginError("METHOD_NOT_FOUND", "Unknown plugin operation.")
}

var errServiceAccountUnknown = servicePluginError("PLUGIN_ACCOUNT_NOT_FOUND", "This account was removed.")

// connect adds the plugin and signs in to its service. If the plugin is there
// already, it signs in to account again, or adds one more account if that is
// empty. Nothing is added unless the sign-in succeeds.
func (p *ServicePlugins) connect(service plugins.Service, account string) error {
	p.mu.Lock()
	if p.jobs[service.ID] != nil || p.closed {
		p.mu.Unlock()
		return nil
	}
	record, added := p.added[service.ID]
	if _, known := record.connection(account); account != "" && !known {
		p.mu.Unlock()
		return errServiceAccountUnknown
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &servicePluginJob{state: c.ServicePluginDownloading, account: account, cancel: cancel}
	if _, downloaded := p.downloads[service.ID]; added || downloaded || service.Repository() == "" {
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
	return nil
}

// runConnect returns why connecting did not finish.
func (p *ServicePlugins) runConnect(ctx context.Context, job *servicePluginJob, service plugins.Service, record servicePluginRecord, added bool) string {
	now := time.Now().UTC().Format(time.RFC3339)
	if !added {
		record = servicePluginRecord{id: service.ID, addedAt: now}
		if service.Repository() != "" {
			p.mu.Lock()
			version, downloaded := p.downloads[service.ID]
			p.mu.Unlock()
			if !downloaded || verifyPluginFolder(p.versionFolder(service.ID, version), service, version) != nil {
				var err error
				if version, err = p.skills.downloadPlugin(ctx, service, "", p.folder(service.ID)); err != nil {
					return skillUpdateReason(err)
				}
			}
			record.version = version
		}
		p.mu.Lock()
		p.downloads[service.ID] = record.version
		job.state = c.ServicePluginSigningIn
		p.mu.Unlock()
		p.changed()
	}
	connection, known := record.connection(job.account)
	if !known {
		connection = serviceConnection{id: uuid.NewString(), service: service.ID, host: service.Host(), access: c.ServiceAccessWrite, addedAt: now}
		if service.ReadOnlyOption() {
			connection.access = c.ServiceAccessRead
		}
	}
	signInCtx, cancel := context.WithTimeout(ctx, servicePluginSignInTimeout)
	defer cancel()
	server := connectionServer(service, record.withConnection(connection), connection.id)
	if known {
		if present, _ := p.mcp.connection(ctx, connection.id); present.needsPermission() {
			// It names what the user granted before and what was missing.
			server.OAuthChallenge = present.OAuthChallenge
		}
	}
	var session *mcpOAuthSession
	var err error
	if service.Code != nil {
		session, err = p.signInWithCode(signInCtx, job, service)
	} else {
		session, err = p.mcp.signIn(signInCtx, server)
	}
	if err != nil {
		log.Printf("Connect %s: %v", service.Name, err)
		return c.ServicePluginSignInFailed
	}
	// The plugin works without knowing the account.
	accountID, accountName, err := readServiceAccount(ctx, service, session.Token)
	if err != nil {
		log.Printf("Read the %s account: %v", service.Name, err)
	}
	p.mu.Lock()
	current := p.jobs[service.ID] == job
	job.cancel = func() {} // It is too late to cancel.
	p.mu.Unlock()
	if !current {
		return ""
	}
	failure := ""
	_, err = p.writes.Run(service.ID, func() (any, error) {
		now, ok := p.service(service.ID)
		if !ok || now.Endpoint != service.Endpoint {
			return nil, errors.New("the service moved to another address")
		}
		service = now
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
		if known {
			if connection, present = record.connection(job.account); !present {
				return nil, nil
			}
			if connection.otherAccount(accountID) {
				failure = c.ServicePluginOtherAccount
				return nil, nil
			}
		} else if i := slices.IndexFunc(record.connections, func(n serviceConnection) bool { return n.accountID == accountID }); i >= 0 && accountID != "" {
			// The browser was still signed in to it. The new sign-in serves as well.
			connection, known, failure = record.connections[i], true, c.ServicePluginSameAccount
		}
		if accountID != "" {
			connection.accountID, connection.accountName = accountID, accountName
		}
		before := record
		record = record.withConnection(connection)
		if err := p.saveServers(ctx, service, record); err != nil {
			return nil, err
		}
		server := connectionServer(service, record, connection.id)
		server.OAuth = session
		if err := p.mcp.saveConnection(ctx, server); err != nil {
			if !added {
				_ = p.remove(ctx, service, record)
			} else if !known {
				_ = p.saveServers(ctx, service, before)
			}
			return nil, err
		}
		return nil, nil
	})
	if err != nil {
		log.Printf("Connect %s: %v", service.Name, err)
		return c.ServicePluginStorageFailed
	}
	p.mu.Lock()
	delete(p.downloads, service.ID)
	p.mu.Unlock()
	return failure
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
	return p.store(ctx, record)
}

// store is save for a change that leaves the files as they are.
func (p *ServicePlugins) store(ctx context.Context, record servicePluginRecord) error {
	if err := p.storage.SaveServicePlugin(ctx, record); err != nil {
		return err
	}
	p.mu.Lock()
	p.added[record.id] = record
	delete(p.damaged, record.id)
	p.mu.Unlock()
	p.linkCodexSkills()
	p.changed()
	return nil
}

// removeAccount signs out of one of several accounts and forgets it. The last
// one goes with the plugin.
func (p *ServicePlugins) removeAccount(ctx context.Context, service plugins.Service, record servicePluginRecord, id string) error {
	if _, ok := record.connection(id); !ok {
		return errServiceAccountUnknown
	}
	if len(record.connections) == 1 {
		return servicePluginError("INVALID_REQUEST", "A plugin needs an account.")
	}
	defer p.revoke(service, p.mcp.removeConnection(ctx, id))
	return p.saveServers(ctx, service, record.withoutConnection(id))
}

// revoke asks the service to withdraw a sign-in that Hearth no longer has. It
// does not hold up the user, who hears only if that failed.
func (p *ServicePlugins) revoke(service plugins.Service, session *mcpOAuthSession) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if session == nil || session.Token == nil || p.closed {
		return
	}
	if info, _ := p.info(service); service.RevokeURL == "" {
		service.RevokeURL = info.RevokeURL
	}
	p.workers.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var err error
		if service.RevokeURL == "" {
			var authorization serviceAuthorization
			authorization, err = readServiceAuthorization(ctx, service)
			service.RevokeURL = authorization.Revoke
		}
		if err == nil && service.RevokeURL == "" {
			return // The user does that in the service's settings.
		}
		if err == nil {
			err = revokeSignIn(ctx, service, session)
		}
		if err != nil {
			log.Printf("Withdraw the %s authorization: %v", service.Name, err)
			p.mu.Lock()
			p.failures[service.ID] = c.ServicePluginRevokeFailed
			p.mu.Unlock()
			p.changed()
		}
	})
}

// revokeSignIn withdraws the refresh token, and with it every access token it
// was used for.
func revokeSignIn(ctx context.Context, service plugins.Service, session *mcpOAuthSession) error {
	target, err := url.Parse(service.RevokeURL)
	if err != nil {
		return err
	}
	form := url.Values{"token": {session.Token.RefreshToken}, "token_type_hint": {"refresh_token"}}
	if session.Token.RefreshToken == "" {
		form.Set("token", session.Token.AccessToken)
		form.Set("token_type_hint", "access_token")
	}
	inHeader := session.Client.ClientSecret != "" && session.Client.Endpoint.AuthStyle != oauth2.AuthStyleInParams
	if !inHeader { // Cloudflare refuses a client that names itself in both places.
		form.Set("client_id", session.Client.ClientID)
		if session.Client.ClientSecret != "" {
			form.Set("client_secret", session.Client.ClientSecret)
		}
	}
	body, contentType := form.Encode(), "application/x-www-form-urlencoded"
	if service.RevokeList {
		tokens := slices.DeleteFunc([]string{session.Token.AccessToken, session.Token.RefreshToken}, func(token string) bool { return token == "" })
		body, contentType = mcpJSON(map[string]any{"credentials": tokens}), "application/json"
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, service.RevokeURL, strings.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", contentType)
	if inHeader {
		request.SetBasicAuth(url.QueryEscape(session.Client.ClientID), url.QueryEscape(session.Client.ClientSecret))
	}
	client := mcpOAuthHTTPClient(mcpIsLoopback(target.Hostname()))
	defer client.CloseIdleConnections()
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusAccepted {
		return errors.New(response.Status)
	}
	return nil
}

// remove signs out, takes the plugin from every agent and forgets it. Its files
// go with the next start, as a running Chat may still read them.
func (p *ServicePlugins) remove(ctx context.Context, service plugins.Service, record servicePluginRecord) error {
	for _, connection := range record.connections {
		// After the plugin is gone, as that clears what the user was told.
		defer p.revoke(service, p.mcp.removeConnection(ctx, connection.id))
	}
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
		if record.version.Commit != "" {
			previous := record.version
			record.previous = &previous
		}
		record.version = check.latest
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

// CheckAccounts asks each service for the tools of every account, which also
// tells whether the sign-in is still accepted.
func (p *ServicePlugins) CheckAccounts(ctx context.Context) {
	if p == nil {
		return
	}
	var wg sync.WaitGroup
	for _, service := range p.offered() {
		p.mu.Lock()
		record := p.added[service.ID]
		p.mu.Unlock()
		for _, connection := range record.connections {
			wg.Go(func() { p.refreshTools(ctx, service, connection.id) })
		}
	}
	wg.Wait()
}

// CheckUpdates reads the server's plugins, checks the accounts, and looks for the newest version of each
// plugin at most every few hours. It downloads no files.
func (p *ServicePlugins) CheckUpdates(ctx context.Context) {
	if p == nil {
		return
	}
	var wg sync.WaitGroup
	wg.Go(func() { p.refreshCatalog(ctx) })
	wg.Go(func() { p.CheckAccounts(ctx) })
	for _, service := range p.offered() {
		p.mu.Lock()
		_, added := p.added[service.ID]
		check := p.checks[service.ID]
		p.mu.Unlock()
		lifetime := skillUpdateLifetime
		if check.failed {
			lifetime = skillUpdateRetry
		}
		if !added || service.Repository() == "" || time.Since(check.at) < lifetime {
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
	repo, err := p.skills.openSkillRepository(ctx, skillLockEntry{Source: service.Repository()})
	if err != nil {
		return servicePluginVersion{}, err
	}
	defer repo.close()
	return repo.pluginVersion(ctx, pluginSourceFolder(service))
}

// folder holds the plugin's versions.
func (p *ServicePlugins) folder(id string) string { return filepath.Join(p.root, id) }

func (p *ServicePlugins) versionFolder(id string, version servicePluginVersion) string {
	return filepath.Join(p.folder(id), version.folder())
}

// hasPluginSkills reports whether Skills were downloaded. A service can get them
// after the user added it, and then offers them as an update.
func hasPluginSkills(service plugins.Service, record servicePluginRecord) bool {
	return service.Repository() != "" && record.version.Commit != ""
}

// prepare writes the directory the agents read, which leaves out the Skills
// turned off.
func (p *ServicePlugins) prepare(service plugins.Service, record servicePluginRecord) error {
	if !hasPluginSkills(service, record) {
		return nil
	}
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
	for _, service := range p.offered() {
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
		if _, ok := record.connection(state.ManagedID); !ok || p.closed {
			continue
		}
		p.workers.Go(func() {
			if state.State == "authorized" {
				service, _ := p.service(id)
				ctx, cancel := context.WithTimeout(context.Background(), 2*servicePluginToolsTimeout)
				defer cancel()
				p.refreshAccount(ctx, service, state.ManagedID)
				p.refreshTools(ctx, service, state.ManagedID)
			}
			p.changed()
		})
	}
}

// refreshAccount asks the service whose sign-in it is, as the name can change.
// The plugin works without it, so a failure only leaves it out.
func (p *ServicePlugins) refreshAccount(ctx context.Context, service plugins.Service, id string) {
	_, _ = p.writes.Run(service.ID, func() (any, error) {
		p.mu.Lock()
		record := p.added[service.ID]
		p.mu.Unlock()
		connection, ok := record.connection(id)
		server, _ := p.mcp.connection(ctx, id)
		if !ok || server.OAuth == nil {
			return nil, nil
		}
		account, name, err := readServiceAccount(ctx, service, server.OAuth.Token)
		if err != nil {
			log.Printf("Read the %s account: %v", service.Name, err)
			return nil, nil
		}
		if account == "" || account == connection.accountID && name == connection.accountName {
			return nil, nil
		}
		connection.accountID, connection.accountName = account, name
		return nil, p.saveServers(ctx, service, record.withConnection(connection))
	})
}

// readServiceAccount tells whose sign-in it is: the organizations the token is
// for, or the user. It tells nothing if the service has no way to ask.
func readServiceAccount(ctx context.Context, service plugins.Service, token *oauth2.Token) (id, name string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if service.AccountTool != "" {
		return readServiceUser(ctx, service, token)
	}
	if service.AccountURL == "" {
		return "", "", nil
	}
	target, err := url.Parse(service.AccountURL)
	if err != nil {
		return "", "", err
	}
	client := mcpOAuthHTTPClient(mcpIsLoopback(target.Hostname()))
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, service.AccountURL, nil)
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
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return "", "", err
	}
	if user := (struct {
		ID    int64
		Login string
	}{}); json.Unmarshal(body, &user) == nil {
		return strconv.FormatInt(user.ID, 10), user.Login, nil
	}
	var organizations []struct{ ID, Name string }
	if err := json.Unmarshal(body, &organizations); err != nil {
		return "", "", err
	}
	var ids, names []string
	for _, organization := range organizations {
		ids, names = append(ids, organization.ID), append(names, organization.Name)
	}
	return strings.Join(ids, ","), strings.Join(names, ", "), nil
}

// readServiceUser asks the service's MCP server who signed in. The answer is an
// object with an ID and, if the service knows them, an email address and a name.
// Where a sign-in is for one workspace, as with Notion, the answer has the user
// and the workspace instead: the same person can add several of them, and each is
// an account named after the workspace.
func readServiceUser(ctx context.Context, service plugins.Service, token *oauth2.Token) (id, name string, err error) {
	session, stop, err := openServiceSession(ctx, service, false, token.AccessToken, &atomic.Bool{})
	if err != nil {
		return "", "", err
	}
	defer stop()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: service.AccountTool})
	if err != nil {
		return "", "", err
	}
	if result.IsError {
		return "", "", errors.New("the service did not tell the account")
	}
	// Some services answer the model in words, and programs in the structured part.
	var answers [][]byte
	if len(result.Content) > 0 {
		if text, ok := result.Content[0].(*mcp.TextContent); ok {
			answers = append(answers, []byte(text.Text))
		}
	}
	if structured, err := json.Marshal(result.StructuredContent); err == nil {
		answers = append(answers, structured)
	}
	for _, answer := range answers {
		if id, name := readServiceIdentity(answer); id != "" {
			return id, name, nil
		}
	}
	return "", "", errors.New("the service told the account in an unknown form")
}

// readServiceIdentity reads the account from an answer of readServiceUser's tool.
// The ID is empty if the answer has another form.
func readServiceIdentity(raw []byte) (id, name string) {
	type identity struct{ ID, Email, Name string }
	var answer struct {
		identity
		User, Workspace json.RawMessage
	}
	if json.Unmarshal(raw, &answer) != nil {
		return "", ""
	}
	// Only an object is the workspace of the sign-in. Railway answers with the user
	// and gives a plain text under the same name.
	var user, workspace identity
	_ = json.Unmarshal(answer.User, &user)
	if json.Unmarshal(answer.Workspace, &workspace) == nil && workspace.ID != "" {
		return workspace.ID + " " + user.ID, cmp.Or(workspace.Name, user.Email, user.Name)
	}
	if answer.ID != "" {
		user = answer.identity
	}
	// People can have the same name, or several accounts under one.
	return user.ID, mcpFirst(user.Email, user.Name)
}

// List describes every plugin Hearth offers.
func (p *ServicePlugins) List(ctx context.Context) c.ServicePluginList {
	list := c.ServicePluginList{Plugins: []c.ServicePlugin{}}
	if p.server != nil {
		list.Server = p.server.Address
	}
	p.mu.Lock()
	list.Failure = p.catalogFailure
	p.mu.Unlock()
	for _, service := range p.offered() {
		list.Plugins = append(list.Plugins, p.view(ctx, service))
	}
	return list
}

// marks returns the names and icons of all plugins, for the places that show
// only those.
func (p *ServicePlugins) marks() []c.ServicePluginMark {
	marks := []c.ServicePluginMark{}
	for _, service := range p.offered() {
		marks = append(marks, c.ServicePluginMark{ID: service.ID, Name: service.Name, Icon: service.Icon.SVG, Color: service.Icon.Color})
	}
	return marks
}

// view describes one plugin.
func (p *ServicePlugins) view(ctx context.Context, service plugins.Service) c.ServicePlugin {
	p.mu.Lock()
	record, added := p.added[service.ID]
	check := p.checks[service.ID]
	info, _ := p.info(service)
	view := c.ServicePlugin{ID: service.ID, Name: service.Name, Category: service.Category, Developer: service.Developer, License: info.License,
		Tagline: service.Tagline, About: service.About, Examples: service.Examples,
		Repository: service.Repository(), Endpoint: service.Endpoint, State: c.ServicePluginAvailable, Failure: p.failures[service.ID], ReadOnlyOption: service.ReadOnlyOption(), Revokes: service.RevokeURL != "" || info.RevokeURL != "", Own: p.ownServers(service.ID, record.own), Skills: []c.ServicePluginSkill{}}
	var job servicePluginJob
	if running := p.jobs[service.ID]; running != nil {
		job = *running
	}
	resources := maps.Clone(p.resources)
	p.mu.Unlock()
	view.Code = job.code
	if service.Resources != nil {
		view.ResourcesURL = service.Resources.ManageURL
	}
	if !added {
		view.State = mcpFirst(job.state, view.State)
		view.Skills = append(view.Skills, info.Skills...)
	} else {
		view.AddingAccount = job.state != "" && job.account == ""
		view.Tools = record.tools.views()
		if hasPluginSkills(service, record) {
			version := record.version.ServicePluginVersion
			view.Version = &version
			view.SkillsFolder = filepath.Join(p.versionFolder(service.ID, record.version), pluginSkillsFolder)
		}
		if record.previous != nil {
			previous := record.previous.ServicePluginVersion
			view.Previous = &previous
		}
		if check.latest.Commit != "" && check.latest.Tree != record.version.Tree {
			view.Update = &c.ServicePluginUpdate{ServicePluginVersion: check.latest.ServicePluginVersion, Permissions: check.permissions}
		}
		// One connected account is enough to use the plugin.
		view.State = c.ServicePluginDisconnected
		for _, connection := range record.connections {
			account, signIn := p.account(ctx, connection, job.account == connection.id, resources[connection.id])
			if signIn == c.ServicePluginConnected {
				account.Resources = resources[connection.id]
			}
			if signIn == c.ServicePluginConnected || signIn == c.ServicePluginSignInRequired && view.State != c.ServicePluginConnected {
				view.State = signIn
			}
			view.Accounts = append(view.Accounts, account)
		}
		view.Damaged = p.verify(service, record) != nil
		view.Skills = p.skillViews(ctx, service, record)
	}
	return view
}

// account describes one account. signIn is whether its sign-in holds, which its
// state does not tell while the user signs in again or has more to do.
func (p *ServicePlugins) account(ctx context.Context, connection serviceConnection, signingIn bool, resources *c.ServiceResources) (account c.ServicePluginAccount, signIn string) {
	server, state := p.mcp.connection(ctx, connection.id)
	signIn = c.ServicePluginSignInRequired
	if state == "unauthorized" {
		signIn = c.ServicePluginDisconnected
	} else if server.OAuth != nil && state == "authorized" {
		signIn = c.ServicePluginConnected
	}
	account = c.ServicePluginAccount{ID: connection.id, Name: connection.accountName, Access: connection.access, State: signIn}
	switch {
	case signingIn:
		account.State = c.ServicePluginSigningIn
	case signIn == c.ServicePluginConnected && server.needsPermission():
		account.State = c.ServicePluginLimited
	case signIn == c.ServicePluginConnected && nothingChosen(resources):
		account.State = c.ServicePluginNoRepositories
	}
	return account, signIn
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

// readSkill returns the SKILL.md of one of the plugin's Skills, also of one that
// is turned off.
func (p *ServicePlugins) readSkill(in c.ServicePluginRequest) (any, error) {
	p.mu.Lock()
	record := p.added[in.ID]
	p.mu.Unlock()
	if !slices.Contains(record.version.skills(), in.Skill) {
		return nil, skillError("SKILL_NOT_FOUND", "This Skill is no longer available.")
	}
	root, err := os.OpenRoot(filepath.Join(p.versionFolder(in.ID, record.version), pluginSkillsFolder, in.Skill))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	markdown, err := readSkillRootFile(root, "SKILL.md")
	if err != nil {
		return nil, err
	}
	return map[string]string{"markdown": string(markdown)}, nil
}

// verify checks the files the agents read.
func (p *ServicePlugins) verify(service plugins.Service, record servicePluginRecord) error {
	if !hasPluginSkills(service, record) {
		return nil
	}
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
	for _, service := range p.offered() {
		p.mu.Lock()
		record, added := p.added[service.ID]
		known := p.damaged[service.ID]
		p.mu.Unlock()
		if !added || !hasPluginSkills(service, record) {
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
		if !p.damaged[id] && len(record.version.Files) > 0 {
			parts = append(parts, path.Join(id, record.version.without(record.disabled).folder()))
		}
		for _, entry := range record.own {
			parts = append(parts, path.Join(id, "own", entry.ProviderInstanceID))
		}
		for _, tool := range record.tools.unprompted() {
			parts = append(parts, path.Join(id, "unprompted", tool))
		}
		// Each account is an MCP server, which an agent only gets at its start.
		for _, connection := range record.connections {
			parts = append(parts, path.Join(id, "account", connection.id))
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
	root, err := realpath.Resolve(p.root)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, file)
	return err == nil && filepath.IsLocal(rel)
}
