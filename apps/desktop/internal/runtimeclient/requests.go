package runtimeclient

import (
	"context"
	"encoding/json"
)

// checkInput encodes a request's input and parses it as the Runtime will, so an
// invalid one fails before it is sent.
func checkInput[In, Checked any](input In, parse func([]byte) (Checked, error)) (Checked, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		var none Checked
		return none, err
	}
	return parse(raw)
}

// requestParsed sends one request and validates its result.
func requestParsed[Result any](ctx context.Context, client *Client, method string, params any, parse func([]byte) (Result, error)) (Result, error) {
	var raw json.RawMessage
	if err := client.Request(ctx, method, params, &raw); err != nil {
		var none Result
		return none, err
	}
	return parse(raw)
}
