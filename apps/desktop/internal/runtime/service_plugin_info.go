package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/plugins"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

// servicePluginInfo is what a plugin's page shows that neither the server nor
// the app knows: it is read from the plugin's repository and from the service.
type servicePluginInfo struct {
	Of      string    `json:"of"` // Where it was read, as by servicePluginOrigin.
	At      time.Time `json:"at"`
	License string    `json:"license,omitempty"`
	// Skills are those of the newest version, for a plugin that is not added.
	Skills []c.ServicePluginSkill `json:"skills,omitempty"`
	// RevokeURL is where the service withdraws a sign-in, if it told that.
	RevokeURL string `json:"revokeUrl,omitempty"`
}

func servicePluginOrigin(service plugins.Service) string {
	return mcpJSON([]any{service.Endpoint, service.Source})
}

// info returns what is known about a plugin. It is called with mu held.
func (p *ServicePlugins) info(service plugins.Service) (servicePluginInfo, bool) {
	info, ok := p.catalog.Infos[service.ID]
	return info, ok && info.Of == servicePluginOrigin(service)
}

// readInfo reads it again unless that was done lately. A failure keeps what is
// known.
func (p *ServicePlugins) readInfo(ctx context.Context, service plugins.Service) error {
	_, err := p.reads.Run(service.ID, func() (any, error) {
		p.mu.Lock()
		known, ok := p.info(service)
		p.mu.Unlock()
		lifetime := skillUpdateLifetime
		if p.server != nil && p.server.Development {
			lifetime = 0
		}
		if ok && time.Since(known.At) < lifetime {
			return nil, nil
		}
		info := servicePluginInfo{Of: servicePluginOrigin(service), At: time.Now().UTC()}
		if service.RevokeURL == "" {
			authorization, err := readServiceAuthorization(ctx, service)
			if err != nil {
				log.Printf("Read how %s signs in: %v", service.Name, err)
				info.RevokeURL = known.RevokeURL
			} else {
				info.RevokeURL = authorization.Revoke
			}
		}
		if service.Repository() != "" {
			var err error
			if info.License, info.Skills, err = p.skills.readPluginSource(ctx, service); err != nil {
				log.Printf("Read the Skills of %s: %v", service.Name, err)
				if ok {
					return nil, nil
				}
				return nil, pluginDownloadError(err)
			}
		}
		p.mu.Lock()
		infos := map[string]servicePluginInfo{service.ID: info}
		for id, other := range p.catalog.Infos {
			if id != service.ID {
				infos[id] = other
			}
		}
		p.catalog.Infos = infos
		p.mu.Unlock()
		p.saveCatalog()
		return nil, nil
	})
	return err
}

// readPluginSource reads the license and the Skills of a plugin's newest version
// without downloading the rest.
func (s *SkillCatalog) readPluginSource(ctx context.Context, service plugins.Service) (license string, skills []c.ServicePluginSkill, err error) {
	ctx, cancel := context.WithTimeout(ctx, skillUpdateTimeout)
	defer cancel()
	repo, err := s.openSkillRepository(ctx, skillLockEntry{Source: service.Repository()})
	if err != nil {
		return "", nil, err
	}
	defer repo.close()
	files, _, err := repo.files(ctx, repo.commit, pluginSourceFolder(service))
	if err != nil {
		return "", nil, err
	}
	files = slices.DeleteFunc(files, func(file skillTreeFile) bool {
		folder, name := path.Split(file.path)
		return name != "SKILL.md" || strings.Count(folder, "/") != 1
	})
	manifest := service.Source.Manifest
	if manifest != "" {
		dir, name := path.Split(manifest)
		entries, err := repo.list(ctx, repo.commit+":"+strings.TrimSuffix(dir, "/"), false)
		if err != nil {
			// The Skills are worth showing without the name of their license.
			log.Printf("Read the license of %s: %v", service.Name, err)
		}
		for _, entry := range entries {
			if entry.path == name {
				entry.path = manifest
				files = append(files, entry)
			}
		}
	}
	contents, err := repo.contents(ctx, files)
	if err != nil {
		return "", nil, err
	}
	for _, file := range files {
		if file.path == manifest {
			var content struct{ License string }
			if err := json.Unmarshal(contents[file.id], &content); err != nil {
				log.Printf("Read the license of %s: %v", service.Name, err)
			}
			license = content.License
			continue
		}
		skills = append(skills, c.ServicePluginSkill{Name: path.Dir(file.path), Description: skillFrontmatter(string(contents[file.id]))["description"], Enabled: true})
	}
	return license, skills, nil
}

// serviceAuthorization are the addresses that a service's OAuth metadata tells
// (RFC 8414). The others are found by the sign-in in the browser itself.
type serviceAuthorization struct {
	Issuer string `json:"issuer"`
	Token  string `json:"token_endpoint"`
	Code   string `json:"device_authorization_endpoint"`
	Revoke string `json:"revocation_endpoint"`
}

// readServiceAuthorization asks the service's MCP server where one signs in, and
// that place for its addresses.
func readServiceAuthorization(ctx context.Context, service plugins.Service) (serviceAuthorization, error) {
	var found serviceAuthorization
	endpoint, err := url.Parse(service.Endpoint)
	if err != nil {
		return found, err
	}
	client := mcpOAuthHTTPClient(mcpIsLoopback(endpoint.Hostname()))
	defer client.CloseIdleConnections()
	resource, err := oauthex.GetProtectedResourceMetadata(ctx, service.Origin()+"/.well-known/oauth-protected-resource"+endpoint.Path, service.Endpoint, client)
	if err != nil || len(resource.AuthorizationServers) == 0 {
		// Some have it only once for the whole server.
		if resource, err = oauthex.GetProtectedResourceMetadata(ctx, service.Origin()+"/.well-known/oauth-protected-resource", service.Origin(), client); err != nil {
			return found, err
		}
	}
	if len(resource.AuthorizationServers) == 0 {
		return found, errors.New("the service names no authorization server")
	}
	issuer, err := url.Parse(resource.AuthorizationServers[0])
	if err != nil || !mcpSecureURL(issuer) {
		return found, errors.New("the service names an authorization server that is not secure")
	}
	address := issuer.Scheme + "://" + issuer.Host + "/.well-known/oauth-authorization-server" + strings.TrimSuffix(issuer.Path, "/")
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return found, err
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return found, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return found, errors.New(response.Status)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&found); err != nil {
		return found, err
	}
	if strings.TrimSuffix(found.Issuer, "/") != strings.TrimSuffix(issuer.String(), "/") {
		return serviceAuthorization{}, errors.New("the authorization server names another issuer")
	}
	// Tokens and codes go to these.
	for _, address := range []string{found.Token, found.Code, found.Revoke} {
		if parsed, err := url.Parse(address); address != "" && (err != nil || !mcpSecureURL(parsed)) {
			return serviceAuthorization{}, errors.New("the authorization server names an address that is not secure")
		}
	}
	return found, nil
}
