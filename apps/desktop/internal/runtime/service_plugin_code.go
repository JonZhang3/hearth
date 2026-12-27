package runtime

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/plugins"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"golang.org/x/oauth2"
)

// signInWithCode asks the service for a code, shows it to the user, and waits
// until they typed it on the service's page.
func (p *ServicePlugins) signInWithCode(ctx context.Context, job *servicePluginJob, service plugins.Service) (*mcpOAuthSession, error) {
	endpoint := oauth2.Endpoint{DeviceAuthURL: service.Code.CodeURL, TokenURL: service.Code.TokenURL, AuthStyle: oauth2.AuthStyleInParams}
	if endpoint.TokenURL == "" {
		authorization, err := readServiceAuthorization(ctx, service)
		if err != nil {
			return nil, err
		}
		endpoint.DeviceAuthURL, endpoint.TokenURL = authorization.Code, authorization.Token
	}
	if endpoint.DeviceAuthURL == "" || endpoint.TokenURL == "" {
		return nil, errors.New("the service offers no sign-in with a code")
	}
	target, err := url.Parse(endpoint.TokenURL)
	if err != nil {
		return nil, err
	}
	client := mcpOAuthHTTPClient(mcpIsLoopback(target.Hostname()))
	defer client.CloseIdleConnections()
	ctx = context.WithValue(ctx, oauth2.HTTPClient, client)
	config := oauth2.Config{ClientID: service.Code.ClientID, Endpoint: endpoint}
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
