package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/plugins"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/plugincatalog"
)

const (
	// pluginCatalogLifetime is how long the server's list counts as current.
	pluginCatalogLifetime = time.Hour
	// pluginCatalogPages and pluginCatalogBytes bound what the server can send.
	pluginCatalogPages = 100
	pluginCatalogBytes = 4 << 20
)

var (
	errPluginNotOnServer = errors.New("the server does not have this plugin")
	errPluginNeedsUpdate = errors.New("the plugin needs a newer version of Hearth")
)

// savedPluginCatalog is what Hearth last learned about the plugins, kept in a
// file so that they stay usable without a connection.
type savedPluginCatalog struct {
	// Language is the user's, in which the plugins are asked for.
	Language string `json:"language"`
	// Read tells that the server's list was read. Until then the plugins that are
	// part of the app are offered.
	Read    bool                         `json:"read"`
	Plugins []savedPlugin                `json:"plugins,omitempty"`
	Infos   map[string]servicePluginInfo `json:"infos,omitempty"` // By plugin.
}

// savedPlugin is a plugin as the server sent it. Its signature is checked again
// whenever it is loaded.
type savedPlugin struct {
	ID       string `json:"id"`
	Language string `json:"language"`
	// Listed is false for one the server no longer offers, which stays for those
	// who added it.
	Listed    bool   `json:"listed"`
	Data      []byte `json:"data"`
	Signature []byte `json:"signature"`

	plugin plugincatalog.Plugin
}

func findSavedPlugin(saved []savedPlugin, id string) (savedPlugin, bool) {
	i := slices.IndexFunc(saved, func(item savedPlugin) bool { return item.ID == id })
	if i < 0 {
		return savedPlugin{}, false
	}
	return saved[i], true
}

// loadCatalog reads the file. A plugin whose signature does not hold is left out
// and read from the server again.
func (p *ServicePlugins) loadCatalog() {
	p.catalog.Language = plugincatalog.DefaultLanguage
	if p.server == nil {
		return
	}
	raw, err := os.ReadFile(p.catalogFile)
	if err != nil {
		return // It does not exist before the first answer.
	}
	var saved savedPluginCatalog
	if err := json.Unmarshal(raw, &saved); err != nil {
		log.Printf("Read the saved plugins: %v", err)
		return
	}
	saved.Language = plugincatalog.Language(saved.Language)
	valid := saved.Plugins[:0]
	for _, item := range saved.Plugins {
		if item.plugin, err = plugincatalog.Open(item.ID, item.Data, item.Signature, p.server.Keys...); err != nil {
			log.Printf("Load the plugin %q: %v", item.ID, err)
			continue
		}
		valid = append(valid, item)
	}
	saved.Plugins = valid
	p.catalog = saved
}

// saveCatalog writes the file. What it holds can be read again, so a failure
// only costs that.
func (p *ServicePlugins) saveCatalog() {
	p.catalogWrites.Lock()
	defer p.catalogWrites.Unlock()
	p.mu.Lock()
	raw, err := json.Marshal(p.catalog)
	p.mu.Unlock()
	if err == nil {
		err = writeFileAtomically(p.catalogFile, raw)
	}
	if err != nil {
		log.Printf("Save the plugins: %v", err)
	}
}

// offered returns the plugins that Hearth offers, and those the user added that
// are no longer offered. The list is replaced, never changed.
func (p *ServicePlugins) offered() []plugins.Service {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.services
}

// offer builds that list from the catalog. It is called with mu held.
func (p *ServicePlugins) offer() []plugins.Service {
	builtin := p.builtin(p.catalog.Language)
	if !p.catalog.Read {
		return builtin
	}
	var services []plugins.Service
	for _, item := range p.catalog.Plugins {
		if _, added := p.added[item.ID]; added || item.Listed {
			services = append(services, plugins.Service{Plugin: item.plugin})
		}
	}
	for _, service := range builtin {
		if _, added := p.added[service.ID]; added {
			if _, known := findSavedPlugin(p.catalog.Plugins, service.ID); !known {
				services = append(services, service)
			}
		}
	}
	return services
}

// setLanguage chooses the language of the plugins' texts. Those of the server
// change with the next refresh.
func (p *ServicePlugins) setLanguage(language string) {
	if language == "" || p.server == nil {
		return
	}
	language = plugincatalog.Language(language)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.catalog.Language != language {
		p.catalog.Language = language
		p.services = p.offer()
	}
}

// refreshCatalog reads the plugins from the server unless that was done lately.
// What cannot be read stays as it is, and the plugin page tells so.
func (p *ServicePlugins) refreshCatalog(ctx context.Context) {
	if p == nil || p.server == nil {
		return
	}
	p.refreshing.Lock()
	defer p.refreshing.Unlock()
	p.mu.Lock()
	language, known := p.catalog.Language, p.catalog.Plugins
	current := !p.server.Development && p.catalogFailure == "" && p.catalogLanguage == language && time.Since(p.catalogAt) < pluginCatalogLifetime
	var added []string
	for id := range p.added {
		added = append(added, id)
	}
	p.mu.Unlock()
	if current || ctx.Err() != nil {
		return
	}
	read, err := p.readCatalog(ctx, language, known, added)
	failure := ""
	if err != nil {
		log.Printf("Read the plugins from %s: %v", p.server.Address, err)
		failure = c.PluginServerUnreachable
		if errors.Is(err, plugincatalog.ErrSignature) {
			failure = c.PluginServerUntrusted
		}
	}
	offered := p.offered()
	for i, item := range read {
		before, ok := p.service(item.ID)
		if !ok || reflect.DeepEqual(before.Plugin, item.plugin) {
			continue
		}
		if err := p.adopt(ctx, before, plugins.Service{Plugin: item.plugin}); err != nil {
			log.Printf("Change the plugin %s: %v", before.Name, err)
			read[i], _ = findSavedPlugin(known, item.ID)
		}
	}
	p.mu.Lock()
	changed := p.catalogFailure != failure
	p.catalogAt, p.catalogLanguage, p.catalogFailure = time.Now(), language, failure
	if read != nil {
		read = slices.DeleteFunc(read, func(item savedPlugin) bool { return item.ID == "" })
		p.catalog.Read, p.catalog.Plugins = true, read
		p.services = p.offer()
		changed = changed || !reflect.DeepEqual(offered, p.services)
	}
	p.mu.Unlock()
	if read != nil {
		p.saveCatalog()
	}
	if changed {
		p.changed()
	}
}

// adopt replaces a plugin with what the server has for it now, also where the
// user added it.
func (p *ServicePlugins) adopt(ctx context.Context, before, after plugins.Service) error {
	_, err := p.writes.Run(after.ID, func() (any, error) {
		p.mu.Lock()
		record, added := p.added[after.ID]
		p.mu.Unlock()
		if before.Endpoint != after.Endpoint {
			// A sign-in belongs to the server it was made for. Another one must
			// never get it.
			for _, connection := range record.connections {
				session, err := p.mcp.signOutConnection(ctx, connection.id)
				if err != nil {
					return nil, err
				}
				p.revoke(before, session)
				connection.host = after.Host()
				record = record.withConnection(connection)
			}
		}
		p.mu.Lock()
		p.services = slices.Clone(p.services)
		if i := slices.IndexFunc(p.services, func(service plugins.Service) bool { return service.ID == after.ID }); i >= 0 {
			p.services[i] = after
		}
		p.mu.Unlock()
		if !added {
			return nil, nil
		}
		if err := p.prepare(after, record); err != nil {
			// The plugin page offers to download the Skills again.
			log.Printf("Prepare the Skills of %s: %v", after.Name, err)
		}
		if err := p.store(ctx, record); err != nil {
			return nil, err
		}
		p.mcp.configureConnections(ctx, connectionServers(after, record))
		return nil, nil
	})
	return err
}

// readCatalog returns the plugins as the server has them now. Those that did not
// change are taken from known. It returns no plugins if the list could not be
// read; an error with plugins tells that some of them are not current.
func (p *ServicePlugins) readCatalog(ctx context.Context, language string, known []savedPlugin, added []string) ([]savedPlugin, error) {
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	var listed []plugincatalog.Summary
	next := ""
	for range pluginCatalogPages {
		body, _, err := p.readServer(ctx, client, "/v1/plugins", url.Values{"language": {language}, "after": {next}})
		if err != nil {
			return nil, err
		}
		var page plugincatalog.Page
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, err
		}
		for _, summary := range page.Plugins {
			if p.supports(summary) {
				listed = append(listed, summary)
			}
		}
		if next = page.Next; next == "" {
			break
		}
	}
	ids := make([]string, 0, len(listed))
	for _, summary := range listed {
		ids = append(ids, summary.ID)
	}
	for _, id := range added {
		if !slices.Contains(ids, id) { // Its details stay available.
			ids = append(ids, id)
		}
	}
	read, errs := make([]savedPlugin, len(ids)), make([]error, len(ids))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 6)
	for i, id := range ids {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			old, have := findSavedPlugin(known, id)
			if i < len(listed) && have && !p.server.Development && old.Language == language && old.plugin.Revision >= listed[i].Revision {
				read[i] = old
			} else if item, err := p.readPlugin(ctx, client, language, id); err == nil && (p.server.Development || item.plugin.Revision >= old.plugin.Revision) {
				read[i] = item
			} else {
				read[i] = old
				if err != nil && !errors.Is(err, errPluginNeedsUpdate) && (i < len(listed) || !errors.Is(err, errPluginNotOnServer)) {
					errs[i] = fmt.Errorf("plugin %q: %w", id, err)
				}
			}
			read[i].Listed = i < len(listed)
		})
	}
	wg.Wait()
	return slices.DeleteFunc(read, func(item savedPlugin) bool { return item.ID == "" }), errors.Join(errs...)
}

// readPlugin reads the details of one plugin, and accepts only what a trusted
// key signed.
func (p *ServicePlugins) readPlugin(ctx context.Context, client *http.Client, language, id string) (savedPlugin, error) {
	if !plugincatalog.ValidID(id) {
		return savedPlugin{}, errors.New("invalid ID")
	}
	body, signature, err := p.readServer(ctx, client, "/v1/plugins/"+id, url.Values{"language": {language}})
	if err != nil {
		return savedPlugin{}, err
	}
	plugin, err := plugincatalog.Open(id, body, signature, p.server.Keys...)
	if err != nil {
		return savedPlugin{}, err
	}
	if !p.supports(plugin.Summary) {
		return savedPlugin{}, errPluginNeedsUpdate
	}
	return savedPlugin{ID: id, Language: language, Data: body, Signature: signature, plugin: plugin}, nil
}

// supports reports whether this version of the app can use a plugin.
func (p *ServicePlugins) supports(plugin plugincatalog.Summary) bool {
	return p.server.AppVersion == "" || compareMaintenanceVersions(p.server.AppVersion, plugin.MinAppVersion) >= 0
}

// readServer sends one request to the server. It tells the server nothing but the
// language.
func (p *ServicePlugins) readServer(ctx context.Context, client *http.Client, path string, query url.Values) (body, signature []byte, err error) {
	for name, values := range query {
		if values[0] == "" {
			delete(query, name)
		}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, p.server.Address+path+"?"+query.Encode(), nil)
	if err != nil {
		return nil, nil, err
	}
	request.Header.Set("User-Agent", "Hearth")
	response, err := client.Do(request)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNotFound {
		return nil, nil, errPluginNotOnServer
	}
	if response.StatusCode != http.StatusOK {
		return nil, nil, errors.New(response.Status)
	}
	if body, err = io.ReadAll(io.LimitReader(response.Body, pluginCatalogBytes)); err != nil {
		return nil, nil, err
	}
	signature, _ = base64.StdEncoding.DecodeString(response.Header.Get(plugincatalog.SignatureHeader))
	return body, signature, nil
}
