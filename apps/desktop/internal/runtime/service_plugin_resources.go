package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/JonZhang3/hearth/apps/desktop/internal/plugins"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/plugincatalog"
)

// serviceResourceLimit is how many resources are read for one account. Their
// number is known beyond it.
const serviceResourceLimit = 1000

// checkResources reads again what every account can reach, which the user
// changes on the service's own page.
func (p *ServicePlugins) checkResources(ctx context.Context) {
	var wg sync.WaitGroup
	for _, service := range p.offered() {
		p.mu.Lock()
		record := p.added[service.ID]
		p.mu.Unlock()
		for _, connection := range record.connections {
			wg.Go(func() { p.refreshResources(ctx, service, connection.id) })
		}
	}
	wg.Wait()
}

// refreshResources reads what one account can reach. A failure keeps what is
// known.
func (p *ServicePlugins) refreshResources(ctx context.Context, service plugins.Service, id string) {
	if service.Resources == nil {
		return
	}
	server, _ := p.mcp.connection(ctx, id)
	if server.OAuth == nil {
		return
	}
	resources := &c.ServiceResources{}
	token, err := p.mcp.managedMcpToken(ctx, server, "")
	if err == nil {
		resources.Groups, err = readServiceResources(ctx, service, token)
	}
	if err != nil {
		log.Printf("Read what %s lets an account reach: %v", service.Name, err)
		resources = &c.ServiceResources{Failed: true}
	}
	p.mu.Lock()
	known := p.resources[id]
	changed := known == nil || err == nil && !reflect.DeepEqual(known, resources)
	if changed {
		p.resources[id] = resources
	}
	p.mu.Unlock()
	if changed {
		p.changed()
	}
}

// nothingChosen reports whether the user still has to choose what an account
// can reach.
func nothingChosen(resources *c.ServiceResources) bool {
	return resources != nil && !resources.Failed && !slices.ContainsFunc(resources.Groups, func(group c.ServiceResourceGroup) bool { return !group.Suspended })
}

// readServiceResources reads what the owner of token can reach with it.
func readServiceResources(ctx context.Context, service plugins.Service, token string) ([]c.ServiceResourceGroup, error) {
	switch service.Resources.Type {
	case plugincatalog.GitHubRepositories:
		return readGitHubRepositories(ctx, service.AccountURL, token)
	}
	return nil, errors.New("unknown type of resources: " + service.Resources.Type)
}

// readGitHubRepositories lists the repositories that the user and their
// organizations chose for Hearth's GitHub App. user is the address of the
// signed-in user, below which GitHub has the installations.
func readGitHubRepositories(ctx context.Context, user, token string) ([]c.ServiceResourceGroup, error) {
	target, err := url.Parse(user)
	if err != nil {
		return nil, err
	}
	client := mcpOAuthHTTPClient(mcpIsLoopback(target.Hostname()))
	defer client.CloseIdleConnections()
	// The most GitHub gives in one answer.
	const pageSize = 100
	read := func(path string, page int, into any) error {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s%s?per_page=%d&page=%d", user, path, pageSize, page), nil)
		if err != nil {
			return err
		}
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Accept", "application/vnd.github+json")
		response, err := client.Do(request)
		if err != nil {
			return err
		}
		defer func() { _ = response.Body.Close() }()
		if response.StatusCode != http.StatusOK {
			return errors.New(response.Status)
		}
		return json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(into)
	}

	// An installation is the App with one user or organization.
	type installation struct {
		ID      int64
		Account struct{ Login, Type string }
		// Selection is "all" or "selected".
		Selection   string `json:"repository_selection"`
		SuspendedAt string `json:"suspended_at"`
	}
	var installations []installation
	for page := 1; ; page++ {
		var list struct{ Installations []installation }
		if err := read("/installations", page, &list); err != nil {
			return nil, err
		}
		installations = append(installations, list.Installations...)
		if len(list.Installations) < pageSize || len(installations) >= serviceResourceLimit {
			break
		}
	}
	// The user's own come first.
	slices.SortFunc(installations, func(a, b installation) int {
		return cmp.Or(-cmp.Compare(a.Account.Type, b.Account.Type), cmp.Compare(strings.ToLower(a.Account.Login), strings.ToLower(b.Account.Login)))
	})

	var groups []c.ServiceResourceGroup
	left := serviceResourceLimit
	for _, installation := range installations {
		group := c.ServiceResourceGroup{Owner: installation.Account.Login, All: installation.Selection == "all", Suspended: installation.SuspendedAt != ""}
		for page := 1; !group.Suspended; page++ {
			var list struct {
				Total        int `json:"total_count"`
				Repositories []struct {
					Name        string
					Description string
					URL         string `json:"html_url"`
					Private     bool
				}
			}
			if err := read(fmt.Sprintf("/installations/%d/repositories", installation.ID), page, &list); err != nil {
				return nil, err
			}
			group.Total = list.Total
			for _, repository := range list.Repositories[:min(left, len(list.Repositories))] {
				item := c.ServiceResource{Name: repository.Name, Description: repository.Description, Private: repository.Private}
				if address, err := url.Parse(repository.URL); err == nil && mcpSecureURL(address) {
					item.URL = repository.URL
				}
				group.Items = append(group.Items, item)
				left--
			}
			if len(list.Repositories) < pageSize || left == 0 {
				break
			}
		}
		slices.SortFunc(group.Items, func(a, b c.ServiceResource) int {
			return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
		groups = append(groups, group)
	}
	return groups, nil
}
