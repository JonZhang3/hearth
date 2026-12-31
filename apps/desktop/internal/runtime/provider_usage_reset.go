package runtime

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

type providerResetCompletion struct {
	offer  string
	result c.CodexResetCreditResult
}

func (s *ProviderUsage) consume(ctx context.Context, input c.CodexResetCreditInput) (any, error) {
	// A reset and changes to the target account share the same ownership queue.
	return s.accounts.queue.Run(input.ProviderInstanceID, func() (any, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return s.consumeOwned(input)
	})
}

func (s *ProviderUsage) consumeOwned(input c.CodexResetCreditInput) (*c.CodexResetCreditResult, error) {
	key := providerQuotaKey(input.ProviderInstanceID, input.AccountID)
	reject := func(reason string, value *c.ProviderAccountUsage) (*c.CodexResetCreditResult, error) {
		return &c.CodexResetCreditResult{Status: "rejected", Reason: reason, Snapshot: value}, nil
	}
	targets, err := s.targets(c.ProviderUsageRefresh{ProviderInstanceID: &input.ProviderInstanceID, AccountID: &input.AccountID})
	if err != nil {
		return nil, err
	}
	if len(targets) != 1 || targets[0].config.Kind != "codex" {
		return reject("accountMissing", nil)
	}
	target := targets[0]
	execution, err := s.accounts.ResolveExecution(target.config, &target.account)
	if err != nil {
		return reject("accountMissing", nil)
	}
	active, err := s.accounts.executions.ActiveAccountID(key.instance)
	if err != nil {
		return nil, err
	}
	if !core.SameValue(active, target.account) {
		return reject("accountChanged", nil)
	}
	env, err := s.executionEnvironment(execution)
	if err != nil {
		return nil, err
	}
	home := s.codexHome(env)
	credentials := readCodexResetCredentials(home)
	identity, _, bound := strings.Cut(input.OfferRevision, ":")
	if !bound || credentials.identity == "" || identity != credentials.identity {
		return reject("accountChanged", nil)
	}
	s.mu.Lock()
	completed := s.completed[key]
	s.mu.Unlock()
	if completed.offer == input.OfferRevision {
		return &completed.result, nil
	}
	ctx, cancel := context.WithTimeout(s.ctx, 80*time.Second)
	defer cancel()
	requestID, revision, err := s.storage.readResetAttempt(ctx, key)
	if err != nil {
		return nil, err
	}
	if requestID != "" && revision != input.OfferRevision {
		requestID = ""
	}
	if requestID == "" {
		value := s.refreshResetTarget(ctx, target)
		if value.ResetCredits == nil || value.ResetCredits.AvailableCount == 0 {
			return reject("offerUnavailable", &value)
		}
		if value.ResetCredits.OfferRevision != input.OfferRevision {
			return reject("offerChanged", &value)
		}
	}
	// Use the same credential snapshot for the ownership check and HTTP request.
	credentials = readCodexResetCredentials(home)
	if credentials.identity != identity {
		return reject("accountChanged", nil)
	}
	if requestID == "" {
		requestID = uuid.NewString()
		if err = s.storage.saveResetAttempt(ctx, key, requestID, input.OfferRevision); err != nil {
			return nil, err
		}
	}
	data, err := s.codexResetRequest(ctx, credentials, requestID)
	if err != nil {
		var status providerQuotaHTTPError
		if errors.As(err, &status) && status < 500 && status != http.StatusRequestTimeout && status != http.StatusConflict && status != http.StatusTooManyRequests {
			// A definitive response permits a later fresh request.
			_ = s.storage.deleteResetAttempt(ctx, key)
		}
		return nil, err
	}
	outcome, _ := data["code"].(string)
	switch outcome {
	case "reset":
	case "nothing_to_reset":
		outcome = "nothingToReset"
	case "no_credit":
		outcome = "noCredit"
	case "already_redeemed":
		outcome = "alreadyRedeemed"
	default:
		return nil, errors.New("Codex returned an unknown reset result.")
	}
	if err = s.storage.deleteResetAttempt(ctx, key); err != nil {
		return nil, err
	}
	if outcome == "reset" || outcome == "alreadyRedeemed" {
		if err := s.accounts.LimitLifted(target.key.instance, target.account); err != nil {
			log.Printf("Provider account limit was not cleared: %v", err)
		}
	}
	value := s.refreshResetTarget(ctx, target)
	result := c.CodexResetCreditResult{Status: "completed", Outcome: outcome, Snapshot: &value}
	s.mu.Lock()
	s.completed[key] = providerResetCompletion{input.OfferRevision, result}
	s.mu.Unlock()
	return &result, nil
}

// A post-reset refresh must start after any query that began before redemption.
func (s *ProviderUsage) refreshResetTarget(ctx context.Context, target providerUsageTarget) c.ProviderAccountUsage {
	s.mu.Lock()
	running := s.running[target.key]
	s.mu.Unlock()
	if running != nil {
		select {
		case <-ctx.Done():
		case <-running.done:
		}
	}
	if done := s.beginFetch(target, 0); done != nil {
		select {
		case <-ctx.Done():
		case <-done:
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if value, ok := s.cache[target.key]; ok {
		return value
	}
	return c.ProviderAccountUsage{ProviderInstanceID: target.key.instance, AccountID: target.account, Provider: "codex", Status: "unavailable", UpdatedAt: time.Now().UTC()}
}

func (s *SQLiteStorage) readResetAttempt(ctx context.Context, key providerUsageKey) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id, revision string
	err := s.conn.QueryRowContext(ctx, `SELECT request_id, offer_revision FROM provider_codex_reset_attempts WHERE provider_instance_id=? AND provider_account_id=?`, key.instance, key.account).Scan(&id, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return id, revision, err
}

func (s *SQLiteStorage) saveResetAttempt(ctx context.Context, key providerUsageKey, id, revision string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(ctx, `INSERT INTO provider_codex_reset_attempts (provider_instance_id, provider_account_id, request_id, offer_revision, created_at)
		VALUES (?, ?, ?, ?, ?) ON CONFLICT(provider_instance_id, provider_account_id) DO UPDATE SET request_id=excluded.request_id, offer_revision=excluded.offer_revision, created_at=excluded.created_at`,
		key.instance, key.account, id, revision, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func (s *SQLiteStorage) deleteResetAttempt(ctx context.Context, key providerUsageKey) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(ctx, `DELETE FROM provider_codex_reset_attempts WHERE provider_instance_id=? AND provider_account_id=?`, key.instance, key.account)
	return err
}
