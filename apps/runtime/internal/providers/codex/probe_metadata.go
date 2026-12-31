package codex

import (
	"context"
	"errors"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProbeMetadata runs the original independent model/account discovery budgets.
// Nil auth requests the adapter's login-status fallback; an empty model list
// lets Registry preserve its last-known catalog. RPC/model errors still fail.
func (client *Client) ProbeMetadata(ctx context.Context) ([]c.ProviderModel, *c.ProviderAuth, error) {
	return client.probeMetadata(ctx, 6*time.Second, 4*time.Second)
}

func (client *Client) probeMetadata(ctx context.Context, modelBudget, accountBudget time.Duration) ([]c.ProviderModel, *c.ProviderAuth, error) {
	modelCtx, cancelModels := context.WithTimeout(ctx, modelBudget)
	defer cancelModels()
	accountCtx, cancelAccount := context.WithTimeout(ctx, accountBudget)
	defer cancelAccount()
	type modelsResult struct {
		models []c.ProviderModel
		err    error
	}
	modelsDone := make(chan modelsResult, 1)
	accountDone := make(chan *c.ProviderAuth, 1)
	go func() {
		models, err := client.Models(modelCtx)
		if errors.Is(modelCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			models = []c.ProviderModel{}
			err = nil
		}
		modelsDone <- modelsResult{models, err}
	}()
	go func() {
		auth, err := client.Account(accountCtx)
		if err != nil {
			accountDone <- nil
		} else {
			accountDone <- &auth
		}
	}()
	var models []c.ProviderModel
	var auth *c.ProviderAuth
	for modelsDone != nil || accountDone != nil {
		select {
		case result := <-modelsDone:
			if result.err != nil {
				return nil, nil, result.err
			}
			models = result.models
			modelsDone = nil
		case result := <-accountDone:
			auth = result
			accountDone = nil
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	return models, auth, nil
}
