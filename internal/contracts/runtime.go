// Package contracts defines the transport-independent desktop/runtime boundary.
package contracts

import "encoding/json"

type Request struct {
	Kind         string          `json:"kind"`
	ID           string          `json:"id"`
	Method       string          `json:"method"`
	Params       json.RawMessage `json:"params"`
	Host         json.RawMessage `json:"host,omitempty"`
	PluginPolicy json.RawMessage `json:"pluginPolicy,omitempty"`
}

type RuntimeError struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Retryable bool           `json:"retryable"`
	CauseCode string         `json:"causeCode,omitempty"`
	Provider  *string        `json:"provider,omitempty"`
	Details   map[string]any `json:"details,omitempty"`
}

func (e *RuntimeError) Error() string { return e.Code + ": " + e.Message }

type Response struct {
	Kind   string          `json:"kind"`
	ID     string          `json:"id"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RuntimeError   `json:"error,omitempty"`
}

// MaxRPCFrameBytes admits the source 50 MiB file limit after worst-case JSON escaping.
const MaxRPCFrameBytes = 320 * 1024 * 1024
