package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type providerAccountIdentity struct {
	Email                                                        string
	OrganizationID, OrganizationName, WorkspaceID, WorkspaceName *string
	// Backends are the model providers a Pi account signed in to.
	Backends []string
}

func (a *accountAuthentication) add(instance string, request accountLoginRequest) func() (*c.ProviderAccountState, error) {
	return a.owner.logins.begin("add\x00"+instance, instance, func(ctx context.Context) (*c.ProviderAccountState, error) {
		config, err := a.supportedConfig(instance)
		if err != nil {
			return nil, err
		}
		id := uuid.NewString()
		executions := a.owner.executions
		path := filepath.Join(executions.root, config.Kind, instance, id, "auth")
		if err := os.MkdirAll(path, 0700); err != nil {
			return nil, err
		}
		if err := os.Chmod(path, 0700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(path, managedProviderAccountMarker), []byte(instance+"\n"+id+"\n"), 0600); err != nil {
			return nil, err
		}
		if _, err := executions.prepareManagedExecution(*config, path); err != nil {
			return nil, err
		}
		if _, err := AssertOwnedProviderAccountPath(executions.root, *config, id, path); err != nil {
			return nil, err
		}
		result, err := func() (*c.ProviderAccountState, error) {
			identity, err := a.login(ctx, *config, path, request)
			if err != nil {
				return nil, err
			}
			if err := a.assertNoDuplicate(*config, identity, ""); err != nil {
				return nil, err
			}
			now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
			_, err = a.storage.SaveProviderAccount(StoredProviderAccount{AuthPath: path, Summary: c.ProviderManagedAccountSummary{
				AccountID: id, ProviderInstanceID: instance, Provider: config.Kind, Email: identity.Email, Backends: identity.Backends, OrganizationID: identity.OrganizationID, OrganizationName: identity.OrganizationName, WorkspaceID: identity.WorkspaceID, WorkspaceName: identity.WorkspaceName, AuthStatus: "authenticated", CreatedAt: now, UpdatedAt: now, LastAuthenticatedAt: now,
			}})
			if err != nil {
				return nil, err
			}
			return a.owner.snapshots.Snapshot(*config)
		}()
		if err != nil {
			a.owner.removal.removeManagedPath(*config, id, path)
		}
		return result, err
	})
}

// accountAuthentication owns credential replacement and rollback; the command
// runner must return an identity only after the original login/status sequence.
type accountAuthentication struct {
	storage *SQLiteStorage
	owner   *ProviderAccountRuntime
	login   func(context.Context, c.ProviderInstanceConfig, string, accountLoginRequest) (providerAccountIdentity, error)
}

func (a *accountAuthentication) supportedConfig(instance string) (*c.ProviderInstanceConfig, error) {
	configs, err := a.storage.ListProviders()
	if err != nil {
		return nil, err
	}
	for _, config := range configs {
		if config.InstanceID != instance {
			continue
		}
		if _, ok := providerAccountLayoutOf(config.Kind); !ok {
			return nil, unsupportedAccounts()
		}
		return &config, nil
	}
	return nil, errors.New("Provider instance does not exist.")
}

func (a *accountAuthentication) assertNoDuplicate(config c.ProviderInstanceConfig, identity providerAccountIdentity, except string) error {
	accounts, err := a.storage.ListProviderAccounts(config.InstanceID)
	if err != nil {
		return err
	}
	if config.Kind == "pi" {
		// A Pi account is a set of credentials with no identity to compare:
		// two API keys of one model provider are two accounts.
		return nil
	}
	canonicalEmail := strings.ToLower(identity.Email)
	for _, account := range accounts {
		if account.Summary.AccountID == except {
			continue
		}
		duplicate := false
		if config.Kind == "codex" && identity.WorkspaceID != nil && *identity.WorkspaceID != "" {
			duplicate = sameAccountString(account.Summary.WorkspaceID, identity.WorkspaceID)
		} else {
			duplicate = strings.ToLower(account.Summary.Email) == canonicalEmail && sameAccountString(account.Summary.OrganizationID, identity.OrganizationID)
		}
		if duplicate {
			return errors.New("This Provider account is already added.")
		}
	}
	return nil
}

func sameAccountString(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func (a *accountAuthentication) reauthenticate(instance, id string) func() (*c.ProviderAccountState, error) {
	return a.owner.logins.begin("reauthenticate\x00"+instance+"\x00"+id, instance, func(ctx context.Context) (*c.ProviderAccountState, error) {
		config, err := a.supportedConfig(instance)
		if err != nil {
			return nil, err
		}
		executions := a.owner.executions
		executions.mu.Lock()
		account, err := a.storage.GetProviderAccount(id)
		removing := executions.removing[id]
		executions.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if account == nil || removing || account.Summary.ProviderInstanceID != instance {
			return nil, errors.New("Provider account does not exist.")
		}
		if _, err := AssertOwnedProviderAccountPath(executions.root, *config, id, account.AuthPath); err != nil {
			return nil, err
		}
		keychain := a.owner.removal.keychain
		previous := readManagedAuthSnapshot(config.Kind, account.AuthPath, keychain)
		result, err := func() (*c.ProviderAccountState, error) {
			identity, err := a.login(ctx, *config, account.AuthPath, piReauthentication(account.AuthPath, account.Summary.Backends))
			if err != nil {
				return nil, err
			}
			if err := a.assertNoDuplicate(*config, identity, id); err != nil {
				return nil, err
			}
			now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
			account.Summary.Email = identity.Email
			account.Summary.OrganizationID = identity.OrganizationID
			account.Summary.OrganizationName = identity.OrganizationName
			account.Summary.WorkspaceID = identity.WorkspaceID
			account.Summary.WorkspaceName = identity.WorkspaceName
			account.Summary.Backends = identity.Backends
			account.Summary.AuthStatus = "authenticated"
			account.Summary.UpdatedAt = now
			account.Summary.LastAuthenticatedAt = now
			if _, err := a.storage.SaveProviderAccount(*account); err != nil {
				return nil, err
			}
			return a.owner.snapshots.Snapshot(*config)
		}()
		if err != nil {
			// The original catch also covers snapshot failure after persistence:
			// credentials roll back, but the durable identity is not reverted.
			if rollbackErr := restoreManagedAuthSnapshot(config.Kind, account.AuthPath, previous, keychain); rollbackErr != nil {
				return nil, rollbackErr
			}
		}
		return result, err
	})
}

// piReauthentication signs a Pi account in again to the first model provider
// it holds, the way it signed in before: with an API key or in the browser.
func piReauthentication(path string, backends []string) accountLoginRequest {
	if len(backends) == 0 {
		return accountLoginRequest{}
	}
	request := accountLoginRequest{Backend: backends[0]}
	raw, err := os.ReadFile(filepath.Join(path, "auth.json"))
	if err != nil {
		return request
	}
	var entries map[string]struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &entries) == nil {
		request.APIKey = entries[request.Backend].Type == "api_key"
	}
	return request
}
