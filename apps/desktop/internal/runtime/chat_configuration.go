package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
	"reflect"
	"slices"
)

// AttachRemoteProviders uses the same SSH connection owner as Worktree operations.
func (service *ChatService) AttachRemoteProviders(router *RemoteProviderRouter) {
	service.remoteProviders = router
}

func (service *ChatService) chatHostProviders(ctx context.Context, host c.ExecutionHost, account json.RawMessage) (ProviderSelectionView, []c.ProviderAccountState, error) {
	if host.Kind == "local" {
		view, err := service.registry.Capture()
		return view, nil, err
	}
	if service.remoteProviders == nil {
		return nil, nil, sshPromptError("REMOTE_EXECUTION_REQUIRED", "The Worktree Provider catalog requires its SSH host.")
	}
	raw, err := json.Marshal(host)
	if err != nil {
		return nil, nil, err
	}
	read := func(method string) (any, error) {
		value, _, err := service.remoteProviders.Route(ctx, c.Request{Kind: "request", ID: uuid.NewString(), Method: method, Host: raw, Params: json.RawMessage(`{}`)})
		return value, err
	}
	value, err := read("provider.list")
	if err != nil {
		return nil, nil, err
	}
	entries := value.([]c.ProviderSettingsEntry)
	view := make(ProviderSelectionView, 0, len(entries))
	for _, entry := range entries {
		view = append(view, ProviderSelectionEntry{InstanceID: entry.Config.InstanceID, Enabled: entry.Config.Enabled, Snapshot: entry.Snapshot})
	}
	if len(account) == 0 || string(account) == "null" {
		return view, nil, nil
	}
	value, err = read("provider.accounts.list")
	if err != nil {
		return nil, nil, err
	}
	return view, value.([]c.ProviderAccountState), nil
}

func hostOwnsChatAccount(accounts []c.ProviderAccountState, instance, id string) bool {
	for _, state := range accounts {
		if state.ProviderInstanceID == instance {
			return slices.ContainsFunc(state.Accounts, func(a c.ProviderManagedAccountSummary) bool { return a.AccountID == id })
		}
	}
	return false
}

// UpdateConfiguration preserves the active Turn's immutable settings while
// allowing the next Turn to use new model, effort and mode settings.
func (service *ChatService) UpdateConfiguration(input c.ChatThreadConfigurationInput) (*c.ChatThreadSnapshot, error) {
	return service.updateConfiguration(context.Background(), input)
}

func (service *ChatService) updateConfiguration(ctx context.Context, input c.ChatThreadConfigurationInput) (*c.ChatThreadSnapshot, error) {
	if input.ThreadID == "" || input.ProviderInstanceID == "" || input.ModelID == "" || service.registry == nil {
		return nil, errors.New("Provider, model and Thread are required")
	}
	worktree, err := service.storage.chatThreadWorktree(ctx, input.ThreadID)
	if err != nil {
		return nil, err
	}
	if worktree == "" {
		return nil, sshPromptError("CHAT_THREAD_NOT_FOUND", "The Chat is unavailable.")
	}
	host, err := ResolveWorktreeHost(service.storage, worktree)
	if err != nil {
		return nil, err
	}
	view, accounts, err := service.chatHostProviders(ctx, host, input.ProviderAccountID)
	if err != nil {
		return nil, err
	}
	err = service.storage.mutateChat(input.ThreadID, func(thread *c.ChatThread, write *chatWrite) error {
		if thread.SideMode == c.ChatSideModeReadOnly {
			return errors.New("This side chat uses its parent’s model and read-only permissions")
		}
		binding, err := service.storage.resolveWorktreeBindingLocked(thread.WorktreeID)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(binding.Host, host) {
			return sshPromptError("REMOTE_EXECUTION_REQUIRED", "This Chat must be configured on its Worktree host.")
		}
		if thread.ArchivedAt != nil {
			return sshPromptError("CHAT_ARCHIVED", "Restore the Chat before changing its configuration.")
		}
		requested := input.ModelOptions
		if requested == nil {
			requested = thread.ModelOptions
		}
		selection := c.ModelSelection{InstanceID: input.ProviderInstanceID, Model: input.ModelID, Options: requested}
		same := thread.ProviderInstanceID != nil && *thread.ProviderInstanceID == input.ProviderInstanceID && thread.ModelID != nil && *thread.ModelID == input.ModelID && reflect.DeepEqual(requested, thread.ModelOptions)
		if (!same || host.Kind == "ssh") && !view.KnownSelection(selection, true) {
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
		if id := accountID(account); id != "" && (id != accountID(thread.ProviderAccountID) || host.Kind == "ssh" && input.ProviderAccountID != nil) {
			var ownsAccount bool
			if host.Kind == "ssh" {
				ownsAccount = hostOwnsChatAccount(accounts, selection.InstanceID, id)
			} else if err := service.storage.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM provider_accounts WHERE account_id=? AND provider_instance_id=?)`, id, selection.InstanceID).Scan(&ownsAccount); err != nil {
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

// Seed older Chats from their frozen configuration before preparing another Turn.
func beginChatTurnConfiguration(thread *c.ChatThread) {
	if thread.LastAcceptedModelID == nil {
		var previous struct{ ModelID string }
		if latest := thread.LatestTurn; latest != nil && (latest.StartedAt != nil || latest.State == "done") {
			_ = json.Unmarshal(thread.TurnConfiguration, &previous)
		}
		thread.LastAcceptedModelID = &previous.ModelID
	}
	freezeChatTurnConfiguration(thread)
}

// Record the switch with the accepted message, using the launch model even if
// the user has already selected a different model for the following Turn.
func recordAcceptedChatModel(thread *c.ChatThread, write *chatWrite, message *c.ChatMessage, model *string) {
	if model == nil || message.AcceptedModelID != "" {
		return
	}
	message.AcceptedModelID = *model
	if previous := thread.LastAcceptedModelID; previous != nil && *previous != "" && *previous != *model {
		now := chatNow()
		write.Activities = append(write.Activities, c.ChatActivity{
			ID: uuid.NewString(), ThreadID: thread.ID, Ordinal: message.Ordinal,
			Kind: "status", EventType: c.ChatModelChanged, Status: "done", Title: "Model changed",
			Payload:   map[string]any{"previous": *previous, "current": *model, "provider": *thread.ProviderInstanceID},
			CreatedAt: now, UpdatedAt: now,
		})
	}
	thread.LastAcceptedModelID = model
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
