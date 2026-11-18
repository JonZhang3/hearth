package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"reflect"
	"slices"
)

// UpdateConfiguration preserves the active Turn's immutable settings while
// allowing the next Turn to use new model, effort and mode settings.
func (service *ChatService) UpdateConfiguration(input c.ChatThreadConfigurationInput) (*c.ChatThreadSnapshot, error) {
	if input.ThreadID == "" || input.ProviderInstanceID == "" || input.ModelID == "" || service.registry == nil {
		return nil, errors.New("Provider, model and Thread are required")
	}
	view, err := service.registry.Capture()
	if err != nil {
		return nil, err
	}
	err = service.storage.mutateChat(input.ThreadID, func(thread *c.ChatThread, write *chatWrite) error {
		if thread.ArchivedAt != nil {
			return sshPromptError("CHAT_ARCHIVED", "Restore the Chat before changing its configuration.")
		}
		requested := input.ModelOptions
		if requested == nil {
			requested = thread.ModelOptions
		}
		selection := c.ModelSelection{InstanceID: input.ProviderInstanceID, Model: input.ModelID, Options: requested}
		same := thread.ProviderInstanceID != nil && *thread.ProviderInstanceID == input.ProviderInstanceID && thread.ModelID != nil && *thread.ModelID == input.ModelID && reflect.DeepEqual(requested, thread.ModelOptions)
		if !same && !view.KnownSelection(selection, true) {
			return sshPromptError("PROVIDER_MODEL_UNAVAILABLE", "The selected model is unavailable.")
		}
		var provider *c.ProviderSnapshot
		for _, entry := range view {
			if entry.InstanceID == input.ProviderInstanceID {
				provider = entry.Snapshot
			}
		}
		if provider == nil {
			return sshPromptError("PROVIDER_NOT_READY", "The Provider is not ready.")
		}
		if !same {
			for _, model := range provider.Models {
				if model.ID == selection.Model {
					selection = core.NormalizeModelSelection(selection, model)
				}
			}
		}
		account := thread.ProviderAccountID
		if input.ProviderAccountID != nil {
			account = input.ProviderAccountID
		} else if thread.ProviderInstanceID == nil || *thread.ProviderInstanceID != selection.InstanceID {
			account = nil
		}
		accountID := func(raw json.RawMessage) string { var id string; _ = json.Unmarshal(raw, &id); return id }
		if (thread.ConfigurationLocked || thread.MessageCount > 0) && (thread.ProviderInstanceID == nil || *thread.ProviderInstanceID != selection.InstanceID || accountID(thread.ProviderAccountID) != accountID(account)) {
			return sshPromptError("CHAT_THREAD_CONFIGURATION_LOCKED", "Start a new conversation to change Provider instances or accounts.")
		}
		if id := accountID(account); id != "" && id != accountID(thread.ProviderAccountID) {
			var ownsAccount bool
			if err := service.storage.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM provider_accounts WHERE account_id=? AND provider_instance_id=?)`, id, selection.InstanceID).Scan(&ownsAccount); err != nil {
				return err
			}
			if !ownsAccount {
				return sshPromptError("PROVIDER_ACCOUNT_REMOVED", "The selected Provider account is unavailable.")
			}
		}
		mode := thread.RuntimeMode
		if input.RuntimeMode != nil {
			mode = *input.RuntimeMode
		}
		if mode == "provider-default" || provider.RuntimeModes == nil || !slices.Contains(*provider.RuntimeModes, mode) {
			mode = "provider-default"
			if provider.DefaultRuntimeMode != nil {
				mode = *provider.DefaultRuntimeMode
			}
		}
		interaction := thread.InteractionMode
		if input.InteractionMode != nil {
			interaction = *input.InteractionMode
		}
		if interaction != "default" && interaction != "plan" {
			return errors.New("invalid interaction mode")
		}
		if interaction == "plan" && (provider.SupportsPlan == nil || !*provider.SupportsPlan) {
			interaction = "default"
		}
		auto := thread.AutoAcceptPermissions
		if input.AutoAcceptPermissions != nil {
			auto = *input.AutoAcceptPermissions
		}
		auto = auto && provider.SupportsAutoAcceptPermissions != nil && *provider.SupportsAutoAcceptPermissions
		if thread.Status == "running" && (len(thread.TurnConfiguration) == 0 || string(thread.TurnConfiguration) == "null") {
			freezeChatTurnConfiguration(thread)
		}
		thread.ProviderInstanceID = &selection.InstanceID
		thread.ModelID = &selection.Model
		thread.ModelOptions = selection.Options
		thread.ProviderAccountID = account
		thread.RuntimeMode = mode
		thread.InteractionMode = interaction
		thread.AutoAcceptPermissions = auto
		return nil
	})
	if err != nil {
		return nil, err
	}
	return service.publish(input.ThreadID)
}

func freezeChatTurnConfiguration(thread *c.ChatThread) {
	thread.TurnConfiguration, _ = json.Marshal(map[string]any{"providerInstanceId": thread.ProviderInstanceID, "providerAccountId": thread.ProviderAccountID, "modelId": thread.ModelID, "modelOptions": thread.ModelOptions, "runtimeMode": thread.RuntimeMode, "interactionMode": thread.InteractionMode, "autoAcceptPermissions": thread.AutoAcceptPermissions})
}

// ConfigurationCatalog exposes admitted model metadata, never maintenance
// results, environment values or persisted catalogs as live readiness proof.
func (service *ChatService) ConfigurationCatalog() ([]c.ChatConfigurationProvider, error) {
	if service.registry == nil {
		return nil, errors.New("Provider Registry is unavailable")
	}
	return service.registry.ComposerCatalog()
}
