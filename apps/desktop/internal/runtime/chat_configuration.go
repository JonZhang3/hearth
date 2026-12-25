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
	// Whether something runs in the Chat must not change until the choice is
	// saved.
	service.mu.Lock()
	switched, moved := false, false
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
		if requested == nil && thread.ProviderInstanceID != nil && *thread.ProviderInstanceID == input.ProviderInstanceID {
			// Another Provider may not know these options, such as an effort.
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
		started := thread.ConfigurationLocked || thread.MessageCount > 0
		moved = started && (thread.ProviderInstanceID == nil || *thread.ProviderInstanceID != selection.InstanceID)
		if moved {
			if host.Kind == "ssh" || thread.IsSideChat() {
				return sshPromptError("CHAT_THREAD_CONFIGURATION_LOCKED", "Start a new conversation to change Provider instances or accounts.")
			}
			if err := service.checkProviderSwitchLocked(thread); err != nil {
				return err
			}
			if account == nil {
				if account, err = service.switchedChatAccountLocked(thread, selection.InstanceID); err != nil {
					return err
				}
			}
		}
		switched = started && !moved && accountID(thread.ProviderAccountID) != accountID(account)
		if switched {
			// Every account of an instance reads the same conversations, so a
			// Chat moves to another one and resumes there. A running Turn or
			// compaction keeps its account; the next Turn takes the new one.
			if !c.ProviderSupportsAccounts(provider.Kind) {
				return sshPromptError("CHAT_THREAD_CONFIGURATION_LOCKED", "Start a new conversation to change Provider instances or accounts.")
			}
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
		if (switched || moved) && account == nil {
			account = json.RawMessage("null")
		}
		thread.ProviderAccountID = account
		thread.RuntimeMode = mode
		thread.InteractionMode = interaction
		thread.AutoAcceptPermissions = auto
		return nil
	})
	var previous *chatNativeSession
	if err == nil && switched && service.live[input.ThreadID] == nil {
		previous = service.settleChatAccountLocked(input.ThreadID)
	}
	service.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if moved {
		// The idle process belongs to the Provider the Chat leaves.
		service.releaseIdleProvider(input.ThreadID)
	}
	if previous != nil {
		// An idle Provider process keeps the account it started with.
		account := rotationKey(previous.account())
		service.providerProcesses.discard(func(p *pooledProcess) bool { return p.threadID == input.ThreadID && p.accountID == account })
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
	if latest := thread.LatestTurn; thread.LastAcceptedAccountID == nil && latest != nil && (latest.StartedAt != nil || latest.State == "done") {
		var previous struct{ ProviderInstanceID, ProviderAccountID *string }
		if json.Unmarshal(thread.TurnConfiguration, &previous) == nil && previous.ProviderInstanceID != nil {
			account := rotationKey(previous.ProviderAccountID)
			thread.LastAcceptedAccountID = &account
		}
	}
	freezeChatTurnConfiguration(thread)
}

// recordAcceptedChatConfigurationLocked notes in the Chat what changed for an
// accepted message: the Provider, model and account its Turn was launched with.
func (s *SQLiteStorage) recordAcceptedChatConfigurationLocked(thread *c.ChatThread, write *chatWrite, message *c.ChatMessage, model *string, account json.RawMessage) {
	recordAcceptedChatProvider(thread, write, message, model, account)
	recordAcceptedChatModel(thread, write, message, model)
	var current *string
	_ = json.Unmarshal(account, &current)
	key := rotationKey(current)
	if last := thread.LastAcceptedAccountID; last != nil && *last != key {
		var previous *string
		if *last != "" {
			previous = last
		}
		now := chatNow()
		write.Activities = append(write.Activities, c.ChatActivity{
			ID: uuid.NewString(), ThreadID: thread.ID, Ordinal: message.Ordinal,
			Kind: "status", EventType: c.ChatAccountChanged, Status: "done", Title: "Account changed",
			Payload:   s.chatAccountChangeLocked(*thread.ProviderInstanceID, previous, current),
			CreatedAt: now, UpdatedAt: now,
		})
	}
	thread.LastAcceptedAccountID = &key
}

// recordAcceptedChatProvider notes that a message was accepted by another
// Provider than the one before it. The note names the models too, so neither
// they nor the accounts get one of their own.
func recordAcceptedChatProvider(thread *c.ChatThread, write *chatWrite, message *c.ChatMessage, model *string, account json.RawMessage) {
	if thread.ProviderInstanceID == nil || model == nil {
		return
	}
	provider := *thread.ProviderInstanceID
	message.AcceptedProviderID = provider
	if last := thread.LastAcceptedProviderID; last != nil && *last != provider {
		payload := map[string]any{"previousProvider": *last, "provider": provider, "current": *model}
		if thread.LastAcceptedModelID != nil {
			payload["previous"] = *thread.LastAcceptedModelID
		}
		now := chatNow()
		write.Activities = append(write.Activities, c.ChatActivity{
			ID: uuid.NewString(), ThreadID: thread.ID, Ordinal: message.Ordinal,
			Kind: "status", EventType: c.ChatProviderChanged, Status: "done", Title: "Provider changed",
			Payload: payload, CreatedAt: now, UpdatedAt: now,
		})
		var current *string
		_ = json.Unmarshal(account, &current)
		key := rotationKey(current)
		thread.LastAcceptedModelID, thread.LastAcceptedAccountID = model, &key
	}
	thread.LastAcceptedProviderID = &provider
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
