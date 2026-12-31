package codex

import (
	"context"
	"encoding/json"
	"strconv"
	"time"
)

// SampleVersion is the first release with thread/sample.
const SampleVersion = "0.164.0"

// Sample asks the model one question about a thread that rests after turn. The
// answer uses the thread's model and what it has cached, and leaves nothing in
// the thread; tools the model calls do not run. Codex refuses it once the
// thread has moved on. An empty answer means the model gave none.
func (c *Client) Sample(ctx context.Context, thread, turn, prompt, effort string) (string, error) {
	params := map[string]any{"threadId": thread, "expectedTurnId": turn, "prompt": prompt, "disableMcp": true}
	if effort != "" {
		params["effort"] = effort
	}
	id := strconv.FormatUint(c.next.Add(1), 10)
	// Every Chat of the account shares this connection, which a write given up
	// halfway would end. Giving up is a request of its own.
	request, abandon := context.WithCancel(context.WithoutCancel(ctx))
	defer abandon()
	stop := context.AfterFunc(ctx, func() {
		defer abandon()
		cancel, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer done()
		_ = c.Request(cancel, "thread/sample/cancel", map[string]any{"requestId": json.RawMessage(id)}, nil)
	})
	defer stop()
	var result struct{ Text *string }
	if err := c.request(request, id, "thread/sample", params, &result); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return "", err
	}
	if result.Text == nil {
		return "", nil
	}
	return *result.Text, nil
}
