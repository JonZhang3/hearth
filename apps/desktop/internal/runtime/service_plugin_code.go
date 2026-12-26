package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/plugins"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"golang.org/x/oauth2"
)

// signInWithCode asks the service for a code, shows it to the user, and waits
// until they typed it on the service's page.
func (p *ServicePlugins) signInWithCode(ctx context.Context, job *servicePluginJob, service plugins.Service) (*mcpOAuthSession, error) {
	target, err := url.Parse(service.Code.TokenURL)
	if err != nil {
		return nil, err
	}
	client := mcpOAuthHTTPClient(mcpIsLoopback(target.Hostname()))
	defer client.CloseIdleConnections()
	ctx = context.WithValue(ctx, oauth2.HTTPClient, client)
	config := oauth2.Config{ClientID: service.Code.ClientID, Endpoint: oauth2.Endpoint{DeviceAuthURL: service.Code.CodeURL, TokenURL: service.Code.TokenURL, AuthStyle: oauth2.AuthStyleInParams}}
	code, err := config.DeviceAuth(ctx)
	if err != nil {
		return nil, err
	}
	page, err := url.Parse(code.VerificationURI)
	if err != nil || !mcpSecureURL(page) || code.DeviceCode == "" || code.UserCode == "" {
		return nil, errors.New("the service gave no code to sign in with")
	}
	show := func(code *c.ServicePluginCode) {
		p.mu.Lock()
		job.code = code
		p.mu.Unlock()
		p.changed()
	}
	show(&c.ServicePluginCode{Code: code.UserCode, URL: page.String()})
	defer show(nil)
	for {
		token, err := config.DeviceAccessToken(ctx, code)
		if err == nil {
			return &mcpOAuthSession{Client: config, Token: token}, nil
		}
		// The connection can be lost for a moment while the user is in the browser.
		// Each attempt starts by waiting as long as the service asked for.
		if !mcpRefreshUnavailable(err) || ctx.Err() != nil || !code.Expiry.IsZero() && time.Now().After(code.Expiry) {
			return nil, err
		}
	}
}

// checkRepositories notes whether the user has chosen repositories for an
// account of a service that asks for that apart from the sign-in.
func (p *ServicePlugins) checkRepositories(ctx context.Context, service plugins.Service, id string) {
	if service.Code == nil || service.Code.InstallationsURL == "" {
		return
	}
	server, _ := p.mcp.connection(ctx, id)
	if server.OAuth == nil {
		return
	}
	count, err := countInstallations(ctx, service.Code.InstallationsURL, server.OAuth.Token)
	if err != nil {
		log.Printf("Read the repositories of %s: %v", service.Name, err)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if delete(p.uninstalled, id); count == 0 {
		p.uninstalled[id] = true
	}
}

// countInstallations is for how many users and organizations the app is
// installed that the signed-in user can reach.
func countInstallations(ctx context.Context, address string, token *oauth2.Token) (int, error) {
	target, err := url.Parse(address)
	if err != nil {
		return 0, err
	}
	client := mcpOAuthHTTPClient(mcpIsLoopback(target.Hostname()))
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0, err
	}
	token.SetAuthHeader(request)
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return 0, errors.New(response.Status)
	}
	var list struct {
		Count int `json:"total_count"`
	}
	err = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&list)
	return list.Count, err
}
