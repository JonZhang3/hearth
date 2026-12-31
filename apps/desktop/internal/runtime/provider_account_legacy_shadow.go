package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// ImportLegacyShadowHomes moves the sign-in of each Codex shadow home earlier
// releases configured into an account of its instance. Chats and Terminals that
// signed in there go on as that account, and so does new work unless another
// account is the instance's default. The shadow home's directory stays
// where it is. An instance whose shadow home holds no sign-in only loses the
// setting; one whose sign-in cannot be read keeps it.
func (r *ProviderAccountRuntime) ImportLegacyShadowHomes(settings *ProviderSettingsStore) {
	for id, shadow := range settings.LegacyShadowHomes() {
		if err := r.importLegacyShadowHome(id, shadow); err != nil {
			log.Printf("Codex shadow home of %s stays configured: %v", id, err)
			continue
		}
		if err := settings.ForgetLegacyShadowHome(id); err != nil {
			log.Printf("Codex shadow home of %s stays configured: %v", id, err)
		}
	}
}

func (r *ProviderAccountRuntime) importLegacyShadowHome(instance, shadow string) error {
	_, err := r.queue.Run(instance, func() (any, error) {
		config, err := r.accountConfig(instance)
		if errors.Is(err, errUnsupportedAccounts) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if config.Kind != "codex" {
			return nil, nil
		}
		source := filepath.Clean(ExpandProviderHome(shadow, r.executions.home, r.executions.home))
		credential, err := os.ReadFile(filepath.Join(source, "auth.json"))
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		identity := readCodexAccountIdentity(source)
		var name *string
		if identity == nil || identity.Email == nil {
			// An API key signs in without an email: a name stands in for it.
			var auth struct {
				APIKey string `json:"OPENAI_API_KEY"`
			}
			if json.Unmarshal(credential, &auth) != nil || strings.TrimSpace(auth.APIKey) == "" {
				return nil, errors.New("its sign-in cannot be read")
			}
			label, none := "API key", ""
			name, identity = &label, &codexAccountIdentity{Email: &none}
		}
		accounts, err := r.storage.ListProviderAccounts(instance)
		if err != nil {
			return nil, err
		}
		// The same account added since is the one the shadow home signed in as.
		if index := slices.IndexFunc(accounts, func(account StoredProviderAccount) bool {
			summary := account.Summary
			if name != nil {
				own, err := os.ReadFile(filepath.Join(account.AuthPath, "auth.json"))
				return err == nil && bytes.Equal(own, credential)
			}
			if identity.WorkspaceID != nil && *identity.WorkspaceID != "" {
				return core.SameValue(summary.WorkspaceID, identity.WorkspaceID)
			}
			return strings.EqualFold(summary.Email, *identity.Email) && core.SameValue(summary.OrganizationID, identity.OrganizationID)
		}); index >= 0 {
			existing := accounts[index].Summary.AccountID
			return nil, r.storage.adoptSystemSignIn(instance, existing)
		}
		id := uuid.NewString()
		path := filepath.Join(r.executions.root, config.Kind, instance, id, "auth")
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(path, managedProviderAccountMarker), []byte(instance+"\n"+id+"\n"), 0o600); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(path, "auth.json"), credential, 0o600); err != nil {
			return nil, err
		}
		if _, err := r.executions.prepareManagedExecution(config, path); err != nil {
			r.removal.removeManagedPath(config, id, path)
			return nil, err
		}
		now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
		if _, err := r.storage.SaveProviderAccount(StoredProviderAccount{AuthPath: path, Summary: c.ProviderManagedAccountSummary{
			AccountID: id, ProviderInstanceID: instance, Provider: config.Kind, Name: name, Email: *identity.Email, OrganizationID: identity.OrganizationID, OrganizationName: identity.OrganizationName, WorkspaceID: identity.WorkspaceID, WorkspaceName: identity.WorkspaceName, AuthStatus: "authenticated", CreatedAt: now, UpdatedAt: now, LastAuthenticatedAt: now,
		}}); err != nil {
			r.removal.removeManagedPath(config, id, path)
			return nil, err
		}
		return nil, r.storage.adoptSystemSignIn(instance, id)
	})
	return err
}
