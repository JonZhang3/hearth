package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type historySession struct {
	c.ProviderHistorySession
	id     string
	cursor string
	// own marks the session of a Chat, whose Worktree Hearth knows already. It
	// may have begun in a folder that moved since.
	own bool
}

// readableIn tells whether a session that a Provider kept for folder may be read
// for the Worktree at cwd.
func (s historySession) readableIn(folder, cwd string) bool {
	return s.own || sameHistoryPath(folder, cwd)
}

type historyTranscript struct {
	turnDiffs       map[string][]c.SourceControlDiff
	editedFiles     map[string]map[string]*turnFile
	editedBytes     int // Of the texts that editedFiles was given.
	worktreePath    string
	session         historySession
	messages        []c.ChatMessage
	activities      []c.ChatActivity
	nextOrdinal     int
	lastAssistant   string
	lastUsedModelID string
	files           []historyFile
	images          map[int][]historyImage
	toolCalls       map[[2]string]int
	// codexHome holds generated images whose inline data was not kept.
	codexHome string
}

// Keep per-turn evidence separate from the session's current model. A turn
// with conflicting reply models cannot supply a single baseline for a fork.
type historyTurnModels map[string]string

func (models historyTurnModels) record(turn, model string) {
	if turn == "" || model == "" {
		return
	}
	if previous, exists := models[turn]; exists && previous != model {
		models[turn] = ""
		return
	}
	models[turn] = model
}

func (models historyTurnModels) apply(messages []c.ChatMessage) {
	for i := range messages {
		if messages[i].Role == "user" {
			messages[i].AcceptedModelID = models[messages[i].TurnID]
		}
	}
}

type historyAdapter struct {
	list func(context.Context) ([]historySession, error)
	// find looks up one session with the listing's filters, when the Provider
	// can do so without listing the Worktree.
	find  func(context.Context, string) (historySession, bool, error)
	read  func(context.Context, historySession) (historyTranscript, error)
	close func()
}

type historyKey struct {
	ID      string  `json:"id"`
	Account *string `json:"accountId"`
}

func (key historyKey) encode() string {
	raw, _ := json.Marshal(key)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func parseHistoryKey(value string) (historyKey, error) {
	var key historyKey
	if len(value) == 0 || len(value) > 4096 {
		return key, errors.New("Invalid Provider history selection.")
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || json.Unmarshal(raw, &key) != nil || strings.TrimSpace(key.ID) == "" || strings.ContainsRune(key.ID, 0) {
		return key, errors.New("Invalid Provider history selection.")
	}
	if key.Account != nil {
		if _, err := c.ParseProviderAccountID(*key.Account); err != nil {
			return key, err
		}
	}
	return key, nil
}

func (s *ChatService) historyWorktree(worktreeID string) (*c.Worktree, error) {
	worktree, err := s.storage.GetWorktree(worktreeID)
	if err != nil {
		return nil, err
	}
	if worktree == nil || worktree.Availability != "available" {
		return nil, errors.New("Worktree is unavailable.")
	}
	binding, err := s.storage.ResolveWorktreeBinding(worktreeID)
	if err != nil {
		return nil, err
	}
	if binding == nil || binding.Host.Kind != "local" {
		return nil, errors.New("Provider history requires the owning local Worktree.")
	}
	return worktree, nil
}

func (s *ChatService) historyAdapter(ctx context.Context, config c.ProviderInstanceConfig, account *string, cwd string) (historyAdapter, error) {
	env, home, err := s.historyEnvironment(config, account, cwd)
	if err != nil {
		return historyAdapter{}, err
	}
	switch config.Kind {
	case "codex":
		return openCodexHistory(ctx, config, env, cwd)
	case "opencode":
		return s.openOpenCodeHistory(ctx, config, env, cwd)
	case "antigravity":
		return openAntigravityHistory(config, env, home, cwd), nil
	case "grok":
		return openGrokHistory(config, env, home, cwd), nil
	case "claude", "pi":
		return fileProviderHistory(config, env, home, cwd), nil
	default:
		return historyAdapter{}, errors.New("Provider history is unavailable.")
	}
}

func (s *ChatService) historyEnvironment(config c.ProviderInstanceConfig, account *string, cwd string) (map[string]string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, "", err
	}
	var overrides map[string]*string
	if account != nil {
		path, err := s.managedSessionAccessPath(config, *account)
		if err != nil {
			return nil, "", err
		}
		overrides = s.accounts.accountEnvironment(config, path)
	}
	env, err := BuildProviderEnvironment(config, environmentMap(), overrides, home, cwd)
	return env, home, err
}

// Bound each history read so that a Chat imported within the limit can also be
// synchronized before its first send, which reads the same transcript again.
const historyReadTimeout = 2 * time.Minute

// The Desktop waits 40 seconds for the list. Providers that cannot answer
// within this budget are reported as failures beside the others' sessions.
const (
	historyListTimeout     = 30 * time.Second
	historyProviderTimeout = 15 * time.Second
)

func historyTimeoutError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("Timed out reading Provider history.")
	}
	return err
}

func (s *ChatService) listProviderHistory(ctx context.Context, worktreeID string) (c.ProviderHistoryList, error) {
	result := c.ProviderHistoryList{Sessions: []c.ProviderHistorySession{}, Failures: []c.ProviderHistoryFailure{}}
	worktree, err := s.historyWorktree(worktreeID)
	if err != nil {
		return result, err
	}
	configs, err := s.storage.ListProviders()
	if err != nil {
		return result, err
	}
	var mu sync.Mutex
	var work sync.WaitGroup
	limit := make(chan struct{}, 4)
	budget, cancelBudget := context.WithTimeout(ctx, historyListTimeout)
	defer cancelBudget()
	for _, config := range configs {
		if !config.Enabled {
			continue
		}
		work.Go(func() {
			fail := func(err error) {
				mu.Lock()
				defer mu.Unlock()
				result.Failures = append(result.Failures, c.ProviderHistoryFailure{ProviderInstanceID: config.InstanceID, ProviderName: config.DisplayName, Message: historyTimeoutError(err).Error()})
			}
			select {
			case <-budget.Done():
				fail(budget.Err())
				return
			case limit <- struct{}{}:
			}
			defer func() { <-limit }()
			probe, cancel := context.WithTimeout(budget, historyProviderTimeout)
			defer cancel()
			rows, err := s.listProviderHistoryInstance(probe, config, worktree)
			if err != nil {
				if errors.Is(probe.Err(), context.DeadlineExceeded) {
					// A Provider client closed by the deadline reports a transport error.
					err = probe.Err()
				}
				fail(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			result.Sessions = append(result.Sessions, rows...)
		})
	}
	work.Wait()
	slices.SortFunc(result.Sessions, func(a, b c.ProviderHistorySession) int {
		if order := strings.Compare(b.UpdatedAt, a.UpdatedAt); order != 0 {
			return order
		}
		if order := strings.Compare(a.ProviderInstanceID, b.ProviderInstanceID); order != 0 {
			return order
		}
		return strings.Compare(a.SessionKey, b.SessionKey)
	})
	// Codex instances over one shared home list the same sessions. Each is
	// listed once, under the first of them.
	groups := map[string]string{}
	for _, config := range configs {
		groups[config.InstanceID] = config.InstanceID
		if config.Kind == "codex" {
			if home, err := os.UserHomeDir(); err == nil {
				groups[config.InstanceID] = "codex\x00" + accountPathKey(codexSharedHome(config, environmentMap(), home, home))
			}
		}
	}
	listed := map[string]bool{}
	result.Sessions = slices.DeleteFunc(result.Sessions, func(session c.ProviderHistorySession) bool {
		key, err := parseHistoryKey(session.SessionKey)
		if err != nil {
			return false
		}
		id := groups[session.ProviderInstanceID] + "\x00" + key.ID
		if listed[id] {
			return true
		}
		listed[id] = true
		return false
	})
	slices.SortFunc(result.Failures, func(a, b c.ProviderHistoryFailure) int {
		return strings.Compare(a.ProviderInstanceID, b.ProviderInstanceID)
	})
	return result, ctx.Err()
}

func (s *ChatService) listProviderHistoryInstance(ctx context.Context, config c.ProviderInstanceConfig, worktree *c.Worktree) ([]c.ProviderHistorySession, error) {
	var account *string
	if s.accounts != nil && c.ProviderSupportsAccounts(config.Kind) && !c.ProviderSharesLogin(config.Kind) {
		var err error
		account, err = s.accounts.WorktreeAccount(config.InstanceID, worktree.ID)
		if err != nil {
			return nil, err
		}
	}
	adapter, err := s.historyAdapter(ctx, config, account, worktree.Path)
	if err != nil {
		return nil, err
	}
	defer adapter.close()
	native, err := adapter.list(ctx)
	if err != nil {
		return nil, err
	}
	owners, err := s.storage.historyOwners(config)
	if err != nil {
		return nil, err
	}
	sides, err := s.storage.sideChatThreadIDs()
	if err != nil {
		return nil, err
	}
	rows := make([]c.ProviderHistorySession, 0, len(native))
	for _, row := range native {
		row.SessionKey = historyKey{row.id, account}.encode()
		row.ProviderInstanceID, row.ProviderAccountID = config.InstanceID, account
		row.ProviderKind, row.ProviderName = config.Kind, config.DisplayName
		row.ImportedThreadID = historyOwner(owners, config.Kind, row)
		if row.ImportedThreadID != "" && sides[row.ImportedThreadID] {
			// A side chat's forked session is not a conversation of its own.
			continue
		}
		rows = append(rows, row.ProviderHistorySession)
	}
	return rows, nil
}

func (s *ChatService) readProviderHistory(ctx context.Context, input c.ProviderHistoryRequest) (historyTranscript, *c.ProviderInstanceConfig, historyKey, error) {
	return s.readProviderHistorySelection(ctx, input, nil)
}

func (s *ChatService) readProviderHistorySelection(ctx context.Context, input c.ProviderHistoryRequest, native *chatNativeSession) (historyTranscript, *c.ProviderInstanceConfig, historyKey, error) {
	key, err := parseHistoryKey(input.SessionKey)
	if err != nil {
		return historyTranscript{}, nil, key, err
	}
	worktree, err := s.historyWorktree(input.WorktreeID)
	if err != nil {
		return historyTranscript{}, nil, key, err
	}
	if s.registry == nil {
		return historyTranscript{}, nil, key, errors.New("Provider history is unavailable.")
	}
	config, err := s.registry.Config(input.ProviderInstanceID)
	if err != nil {
		return historyTranscript{}, nil, key, err
	}
	if config == nil || !config.Enabled {
		return historyTranscript{}, nil, key, errors.New("Provider is unavailable.")
	}
	if native != nil {
		account, _ := json.Marshal(key.Account)
		if native.CWD != worktree.Path || native.Provider != config.Kind || native.ProviderInstanceID != config.InstanceID ||
			!equalChatAccounts(native.ProviderAccountID, account) || native.ResumeCursor == nil ||
			native.ResumeCursor.Provider != config.Kind || (config.Kind != "pi" && native.ResumeCursor.ThreadID != key.ID) {
			return historyTranscript{}, nil, key, errors.New("Provider history binding changed.")
		}
	}
	adapter, err := s.historyAdapter(ctx, *config, key.Account, worktree.Path)
	if err != nil {
		return historyTranscript{}, nil, key, err
	}
	defer adapter.close()
	read := func(row historySession) (historyTranscript, *c.ProviderInstanceConfig, historyKey, error) {
		transcript, err := adapter.read(ctx, row)
		transcript.worktreePath = worktree.Path
		transcript.session.ProviderKind = config.Kind
		return transcript, config, key, err
	}
	if native != nil {
		row := historySession{id: key.ID, cursor: native.ResumeCursor.ThreadID, own: true}
		row.CreatedAt, row.UpdatedAt = native.CreatedAt, native.UpdatedAt
		return read(row)
	}
	if config.Kind == "claude" {
		// A Claude transcript is addressed by its session ID, and reading it
		// verifies that the session belongs to this Worktree.
		return read(historySession{id: key.ID})
	}
	if adapter.find != nil {
		row, ok, err := adapter.find(ctx, key.ID)
		if err != nil {
			return historyTranscript{}, nil, key, err
		}
		if !ok {
			return historyTranscript{}, nil, key, errors.New("Provider session is no longer available in this Worktree.")
		}
		return read(row)
	}
	rows, err := adapter.list(ctx)
	if err != nil {
		return historyTranscript{}, nil, key, err
	}
	for _, row := range rows {
		if row.id == key.ID {
			return read(row)
		}
	}
	return historyTranscript{}, nil, key, errors.New("Provider session is no longer available in this Worktree.")
}

func (s *ChatService) previewProviderHistory(ctx context.Context, input c.ProviderHistoryRequest) (c.ProviderHistoryPreview, error) {
	history, _, _, err := s.readProviderHistory(ctx, input)
	if err != nil {
		return c.ProviderHistoryPreview{}, err
	}
	result := c.ProviderHistoryPreview{RecentMessages: []c.ProviderHistoryPreviewMessage{}, MessageCount: len(history.messages), ModelID: history.session.ModelID}
	for _, m := range history.messages {
		if m.Stream == "reasoning" {
			continue
		}
		row := c.ProviderHistoryPreviewMessage{Role: m.Role, Content: limitHistoryText(m.Content, 2000), CreatedAt: m.CreatedAt}
		if m.Role == "user" && result.FirstPrompt == nil {
			result.FirstPrompt = &row
		}
		result.RecentMessages = append(result.RecentMessages, row)
		if len(result.RecentMessages) > 3 {
			result.RecentMessages = result.RecentMessages[1:]
		}
	}
	return result, nil
}

func limitHistoryText(value string, size int) string {
	runes := []rune(strings.TrimSpace(value))
	return string(runes[:min(len(runes), size)])
}

func historyTime(value any, fallback string) string {
	if value == nil {
		return fallback
	}
	stamp := usageTime(value)
	if stamp == nil {
		return fallback
	}
	return stamp.UTC().Format("2006-01-02T15:04:05.000Z")
}
